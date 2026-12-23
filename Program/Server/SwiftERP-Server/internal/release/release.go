// Package release defines the signed server update contract shared by CI and the launcher.
package release

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"golang.org/x/mod/semver"
)

const Repository = "https://github.com/CareCheng/SwiftERP"
const LauncherProtocol = 1
const maxPackage = 256 << 20

// Set during GitHub builds. Local builds may explicitly provision a public key.
var Version = "dev"
var PublicKey string

var tagPattern = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-rc\.[1-9][0-9]*)?$`)

func ValidTag(tag string) bool { return tagPattern.MatchString(tag) && semver.IsValid(tag) }

type Identity struct {
	Version string `json:"version"`
	Schema  int    `json:"schema"`
}

type Source struct {
	MinSchema  int    `json:"minSchema"`
	MaxSchema  int    `json:"maxSchema"`
	MinVersion string `json:"minVersion,omitempty"`
	MaxVersion string `json:"maxVersion,omitempty"`
	Via        string `json:"via,omitempty"`
}

type Asset struct {
	SHA256 string `json:"sha256"`
	Bytes  int64  `json:"bytes"`
}

type Manifest struct {
	Identity
	Format      int              `json:"format"`
	MinLauncher int              `json:"minLauncher"`
	Sources     []Source         `json:"sources"`
	Assets      map[string]Asset `json:"assets"`
}

type Envelope struct {
	Manifest  []byte `json:"manifest"`
	Signature []byte `json:"signature"`
}

func ParseKey(key string) (ed25519.PublicKey, error) {
	data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(key))
	if err != nil || len(data) != ed25519.PublicKeySize {
		return nil, errors.New("更新签名公钥无效")
	}
	return ed25519.PublicKey(data), nil
}

func ArchiveName(platform string) string {
	if arch, ok := strings.CutPrefix(platform, "darwin-"); ok {
		platform = "macos-" + arch
	}
	return "SwiftERP-server-" + platform + ".tar.gz"
}

func Executable(name, platform string) string {
	if strings.HasPrefix(platform, "windows-") {
		return name + ".exe"
	}
	return name
}

func Verify(data []byte, key ed25519.PublicKey, tag string) (Manifest, error) {
	var envelope Envelope
	var m Manifest
	if err := json.Unmarshal(data, &envelope); err != nil {
		return m, err
	}
	if !ed25519.Verify(key, envelope.Manifest, envelope.Signature) {
		return m, errors.New("更新清单签名校验失败")
	}
	if err := json.Unmarshal(envelope.Manifest, &m); err != nil {
		return m, err
	}
	if m.Format != 1 || !ValidTag(tag) || m.Version != tag || m.Schema < 1 || m.MinLauncher < 1 {
		return m, errors.New("更新清单与发行标签或协议不匹配")
	}
	for _, s := range m.Sources {
		switch {
		case s.MinSchema < 1 || s.MinSchema > s.MaxSchema || s.MaxSchema > m.Schema:
			return m, errors.New("更新清单的来源数据库范围无效")
		case s.MinVersion != "" && !ValidTag(s.MinVersion), s.MaxVersion != "" && !ValidTag(s.MaxVersion):
			return m, errors.New("更新清单的来源版本范围无效")
		case s.MinVersion != "" && s.MaxVersion != "" && semver.Compare(s.MinVersion, s.MaxVersion) > 0:
			return m, errors.New("更新清单的来源版本范围倒置")
		case s.Via != "" && (!ValidTag(s.Via) || semver.Compare(s.Via, tag) >= 0):
			return m, errors.New("必经版本须低于目标版本")
		case semver.Prerelease(tag) == "" && semver.Prerelease(s.Via) != "":
			return m, errors.New("正式版的必经版本须为正式版")
		}
	}
	return m, nil
}

// Route resolves the full chain before any work on the running instance.
func Route(ctx context.Context, current Identity, target, platform string, load func(context.Context, string) (Manifest, error)) ([]Manifest, error) {
	return route(ctx, current, target, platform, load, 32)
}

func route(ctx context.Context, current Identity, target, platform string, load func(context.Context, string) (Manifest, error), remaining int) ([]Manifest, error) {
	if remaining == 0 || !ValidTag(current.Version) || semver.Compare(target, current.Version) <= 0 {
		return nil, errors.New("升级路线无效或超出最大段数")
	}
	m, err := load(ctx, target)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", target, err)
	}
	if m.MinLauncher > LauncherProtocol {
		return nil, fmt.Errorf("%s 需要先升级启动器", target)
	}
	asset := m.Assets[platform]
	digest, err := hex.DecodeString(asset.SHA256)
	if err != nil || len(digest) != sha256.Size || asset.Bytes < 1 || asset.Bytes > maxPackage {
		return nil, fmt.Errorf("%s 缺少当前平台的有效附件", target)
	}
	source, err := m.source(current)
	if err != nil {
		return nil, err
	}
	if source.Via == "" || source.Via == current.Version {
		return []Manifest{m}, nil
	}
	stops, err := route(ctx, current, source.Via, platform, load, remaining-1)
	if err != nil {
		return nil, err
	}
	bridge := stops[len(stops)-1].Identity
	next, err := m.source(bridge)
	if err != nil || (next.Via != "" && next.Via != bridge.Version) {
		return nil, fmt.Errorf("%s 无法满足 %s 的升级前置条件", bridge.Version, target)
	}
	return append(stops, m), nil
}

func (m Manifest) source(current Identity) (*Source, error) {
	var matched *Source
	for i := range m.Sources {
		s := &m.Sources[i]
		if current.Schema < s.MinSchema || current.Schema > s.MaxSchema ||
			(s.MinVersion != "" && semver.Compare(current.Version, s.MinVersion) < 0) ||
			(s.MaxVersion != "" && semver.Compare(current.Version, s.MaxVersion) > 0) {
			continue
		}
		if matched != nil {
			return nil, fmt.Errorf("%s 的来源规则重复匹配", m.Version)
		}
		matched = s
	}
	if matched == nil {
		return nil, fmt.Errorf("%s 不支持从 %s（数据库 %d）升级", m.Version, current.Version, current.Schema)
	}
	return matched, nil
}

type Info struct {
	Tag   string `json:"tag_name"`
	Notes string `json:"body"`
	Draft bool   `json:"draft"`
	RC    bool   `json:"prerelease"`
}

type Feed struct {
	key      ed25519.PublicKey
	client   *http.Client
	api, web string
}

func NewFeed(key ed25519.PublicKey) *Feed {
	return &Feed{key: key, client: &http.Client{Timeout: 4 * time.Minute, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		host := r.URL.Hostname()
		if len(via) > 4 || r.URL.Scheme != "https" || r.URL.User != nil ||
			(host != "github.com" && host != "api.github.com" && !strings.HasSuffix(host, ".githubusercontent.com")) {
			return errors.New("更新下载重定向无效")
		}
		return nil
	}}, api: "https://api.github.com/repos/CareCheng/SwiftERP/releases", web: Repository + "/releases/download"}
}

func (f *Feed) Latest(ctx context.Context, channel string) (Info, error) {
	var stable Info
	if channel == "stable" {
		err := f.json(ctx, f.api+"/latest", &stable)
		return stable, err
	}
	var releases []Info
	if err := f.json(ctx, f.api+"?per_page=30", &releases); err != nil {
		return stable, err
	}
	for _, entry := range releases {
		if !entry.Draft && ValidTag(entry.Tag) && semver.Compare(entry.Tag, stable.Tag) > 0 {
			stable = entry
		}
	}
	if stable.Tag == "" {
		return stable, errors.New("渠道暂无 SwiftERP 发行版")
	}
	return stable, nil
}

func (f *Feed) Manifest(ctx context.Context, tag string) (Manifest, error) {
	if !ValidTag(tag) {
		return Manifest{}, errors.New("发行标签无效")
	}
	response, err := f.get(ctx, f.asset(tag, "server-update.json"))
	if err != nil {
		return Manifest{}, err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return Manifest{}, err
	}
	return Verify(data, f.key, tag)
}

func (f *Feed) Download(ctx context.Context, m Manifest, platform, destination string) error {
	asset := m.Assets[platform]
	response, err := f.get(ctx, f.asset(m.Version, ArchiveName(platform)))
	if err != nil {
		return err
	}
	defer response.Body.Close()

	file, err := os.CreateTemp(filepath.Dir(destination), "swifterp-package-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(file, hash), io.LimitReader(response.Body, asset.Bytes+1))
	if err != nil {
		return err
	}
	if n != asset.Bytes || !strings.EqualFold(hex.EncodeToString(hash.Sum(nil)), asset.SHA256) {
		return errors.New("更新包长度或摘要校验失败")
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	return ExtractServer(file, platform, destination)
}

func ExtractServer(file io.Reader, platform, destination string) error {
	compressed, err := gzip.NewReader(file)
	if err != nil {
		return err
	}
	defer compressed.Close()
	reader := tar.NewReader(io.LimitReader(compressed, maxPackage))
	name := Executable("swifterp", platform)
	for {
		entry, err := reader.Next()
		if err != nil {
			return fmt.Errorf("更新包缺少服务端程序: %w", err)
		}
		if strings.TrimPrefix(entry.Name, "./") != name {
			continue
		}
		if entry.Typeflag != tar.TypeReg || entry.Size < 1 || entry.Size > maxPackage {
			return errors.New("更新包的服务端程序无效")
		}
		output, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0700)
		if err != nil {
			return err
		}
		_, err = io.Copy(output, reader)
		return errors.Join(err, output.Sync(), output.Close())
	}
}

func (f *Feed) asset(tag, name string) string { return f.web + "/" + url.PathEscape(tag) + "/" + name }

func (f *Feed) json(ctx context.Context, address string, output any) error {
	response, err := f.get(ctx, address)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, 2<<20))
	if err != nil {
		return err
	}
	return json.Unmarshal(bytes.TrimSpace(data), output)
}

func (f *Feed) get(ctx context.Context, address string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "SwiftERP-Updater")
	response, err := f.client.Do(req)
	if err != nil {
		return nil, err
	}
	if response.StatusCode != http.StatusOK {
		response.Body.Close()
		return nil, fmt.Errorf("GitHub 更新源返回 HTTP %d", response.StatusCode)
	}
	return response, nil
}
