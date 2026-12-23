package serverconfig

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

type Config struct {
	Listen   string `json:"listen"`
	Database string `json:"database"`
	Origin   string `json:"origin,omitempty"`
	DevHTTP  bool   `json:"devHTTP"`
	TLSCert  string `json:"tlsCert,omitempty"`
	TLSKey   string `json:"tlsKey,omitempty"`
}

func (c Config) BrowserOrigin() (string, error) {
	host, port, err := net.SplitHostPort(c.Listen)
	if err != nil {
		return "", errors.New("监听地址须包含主机和端口")
	}
	number, err := strconv.Atoi(port)
	if err != nil || number < 1 || number > 65535 || port != strconv.Itoa(number) {
		return "", errors.New("端口须为 1–65535 的整数")
	}
	loopback := net.ParseIP(host).IsLoopback()
	origin := c.Origin
	if c.DevHTTP {
		if !loopback || c.TLSCert != "" || c.TLSKey != "" {
			return "", errors.New("开发 HTTP 仅支持环回 IP，且不能同时使用内置 TLS")
		}
		if origin == "" {
			origin = "http://" + net.JoinHostPort(host, port)
		}
	} else if (c.TLSCert == "") != (c.TLSKey == "") || (c.TLSCert == "" && !loopback) {
		return "", errors.New("请提供成对的 TLS 证书与私钥，或使用环回监听和 HTTPS 反向代理")
	}
	public, err := url.Parse(origin)
	scheme := "https"
	if c.DevHTTP {
		scheme = "http"
	}
	if err != nil || public.Scheme != scheme || public.Hostname() == "" || public.User != nil ||
		public.Path != "" || public.RawQuery != "" || public.ForceQuery || strings.Contains(origin, "#") ||
		(c.DevHTTP && strings.ToLower(public.Hostname()) != "localhost" && public.Hostname() != host) {
		return "", fmt.Errorf("来源须为 %s 协议、主机和可选端口", scheme)
	}
	publicHost := strings.ToLower(public.Hostname())
	if strings.Contains(publicHost, ":") {
		publicHost = "[" + publicHost + "]"
	}
	if publicPort := public.Port(); publicPort != "" {
		port, err := strconv.Atoi(publicPort)
		if err != nil || port < 1 || port > 65535 {
			return "", errors.New("访问地址的端口须为 1–65535 的整数")
		}
		if !(scheme == "https" && port == 443) && !(scheme == "http" && port == 80) {
			publicHost = net.JoinHostPort(public.Hostname(), strconv.Itoa(port))
		}
	}
	public.Host = strings.ToLower(publicHost)
	return public.String(), nil
}

type Input struct {
	Port         int    `json:"port"`
	Origin       string `json:"origin"`
	DatabasePath string `json:"databasePath"`
	ConfigPath   string `json:"configPath"`
}

type Settings struct {
	Current         Input  `json:"current"`
	Saved           Input  `json:"saved"`
	Origin          string `json:"origin"`
	RPID            string `json:"rpId"`
	Managed         bool   `json:"managed"`
	RestartRequired bool   `json:"restartRequired"`
	Version         string `json:"version"`
}

var ErrVersion = errors.New("配置已更新，请重新读取后再保存")

type Invalid string

func (e Invalid) Error() string { return string(e) }

type Store struct {
	anchor, path string
	mu           sync.Mutex
	saved        Config
	running      Config
	runningPath  string
	managed      bool
}

func Open(anchor string) (*Store, error) {
	path := anchor
	var location struct {
		Path string `json:"path"`
	}
	if err := readJSON(anchor+".location", &location); err == nil {
		if !filepath.IsAbs(location.Path) {
			return nil, errors.New("配置位置记录无效")
		}
		path = location.Path
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("读取配置位置: %w", err)
	}
	saved := Config{Listen: "127.0.0.1:8080", DevHTTP: true, Database: filepath.Join(filepath.Dir(anchor), "swifterp.sqlite3")}
	if err := readJSON(path, &saved); err != nil {
		if !errors.Is(err, os.ErrNotExist) || path != anchor {
			return nil, fmt.Errorf("读取配置 %s: %w", path, err)
		}
	}
	if saved.Database == "" {
		return nil, errors.New("数据库路径不能为空")
	}
	saved.Database = relativeTo(filepath.Dir(path), saved.Database)
	for _, item := range []*string{&saved.TLSCert, &saved.TLSKey} {
		if *item != "" {
			*item = relativeTo(filepath.Dir(path), *item)
		}
	}
	return &Store{anchor: anchor, path: path, saved: saved}, nil
}

func (s *Store) Config() Config { return s.saved }

func (s *Store) Path() string { return s.path }

func (s *Store) UseManagedDatabase(path string) {
	s.saved.Database = path
	s.managed = true
}

func (s *Store) Start(config Config) error {
	if err := s.validatePaths(s.path, config); err != nil {
		return err
	}
	s.running, s.runningPath = config, s.path
	if _, err := os.Stat(s.path); errors.Is(err, os.ErrNotExist) {
		if err := writeJSON(s.path, config, false); err != nil {
			return err
		}
		s.saved = config
	} else if err != nil {
		return err
	}
	return nil
}

func (s *Store) View() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.view()
}

func (s *Store) view() Settings {
	current := describe(s.running, s.runningPath)
	saved := describe(s.saved, s.path)
	origin, _ := s.running.BrowserOrigin()
	return Settings{Current: current, Saved: saved, Origin: origin,
		Managed: s.managed, RestartRequired: current != saved, Version: s.version()}
}

func (s *Store) version() string {
	data, _ := json.Marshal(s.saved)
	return fmt.Sprintf("%x", sha256.Sum256(append(data, s.path...)))
}

func describe(c Config, path string) Input {
	_, value, _ := net.SplitHostPort(c.Listen)
	port, _ := strconv.Atoi(value)
	return Input{Port: port, Origin: c.Origin, DatabasePath: c.Database, ConfigPath: path}
}

func (s *Store) Save(input Input, version string, checkDB func(string) error) (Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if version != s.version() {
		return Settings{}, ErrVersion
	}
	if input.Port < 1 || input.Port > 65535 {
		return Settings{}, Invalid("端口须为 1–65535 的整数")
	}
	if strings.TrimSpace(input.DatabasePath) == "" || strings.TrimSpace(input.ConfigPath) == "" {
		return Settings{}, Invalid("请输入数据库路径和配置文件路径")
	}
	base := filepath.Dir(s.anchor)
	configPath := relativeTo(base, strings.TrimSpace(input.ConfigPath))
	if filepath.Ext(configPath) != ".json" {
		return Settings{}, Invalid("配置文件须使用 .json 扩展名")
	}
	next := s.running
	next.Database = relativeTo(base, strings.TrimSpace(input.DatabasePath))
	if s.managed && next.Database != s.running.Database {
		return Settings{}, Invalid("数据库位置由启动器管理")
	}
	next.Origin = strings.TrimSuffix(strings.TrimSpace(input.Origin), "/")
	next.DevHTTP = next.Origin == "" || strings.HasPrefix(next.Origin, "http://")
	host, _, _ := net.SplitHostPort(next.Listen)
	_, oldPort, _ := net.SplitHostPort(s.saved.Listen)
	port := strconv.Itoa(input.Port)
	next.Listen = net.JoinHostPort(host, port)
	if next.Origin == s.saved.Origin && next.Origin != "" && (next.DevHTTP || next.TLSCert != "") && port != oldPort {
		// Keep an address served directly by SwiftERP in sync with its listener.
		if public, err := url.Parse(next.Origin); err == nil {
			connectPort := public.Port()
			if connectPort == "" {
				connectPort = map[string]string{"http": "80", "https": "443"}[public.Scheme]
			}
			if connectPort == oldPort {
				public.Host = net.JoinHostPort(public.Hostname(), port)
				next.Origin = public.String()
			}
		}
	}
	derivedOrigin, err := next.BrowserOrigin()
	if err != nil {
		return Settings{}, Invalid(err.Error())
	}
	if next.Origin != "" {
		next.Origin = derivedOrigin
	}
	if err := s.validatePaths(configPath, next); err != nil {
		return Settings{}, Invalid(err.Error())
	}
	if next.Listen != s.running.Listen {
		listener, err := net.Listen("tcp", next.Listen)
		if err != nil {
			return Settings{}, Invalid("端口不可用，请选择其他端口")
		}
		listener.Close()
	}
	if next.Database != s.running.Database {
		if err := checkDB(next.Database); err != nil {
			return Settings{}, Invalid("目标数据库须为有效的 SwiftERP SQLite 库，或使用尚不存在的文件路径")
		}
		if err := writableDirectory(filepath.Dir(next.Database)); err != nil {
			return Settings{}, Invalid("目标数据库目录不可写")
		}
	}
	if s.path == configPath && next == s.saved {
		return s.view(), nil
	}
	relocating := s.path != configPath
	if err := writeJSON(configPath, next, !relocating); err != nil {
		if errors.Is(err, os.ErrExist) {
			return Settings{}, Invalid("目标配置文件已存在，请选择新路径")
		}
		return Settings{}, err
	}
	if relocating {
		if err := writeJSON(s.anchor+".location", struct {
			Path string `json:"path"`
		}{configPath}, true); err != nil {
			return Settings{}, errors.Join(err, os.Remove(configPath))
		}
	}
	s.saved, s.path = next, configPath
	return s.view(), nil
}

func relativeTo(base, value string) string {
	if filepath.IsAbs(value) {
		return filepath.Clean(value)
	}
	return filepath.Join(base, value)
}

func (s *Store) validatePaths(configPath string, config Config) error {
	if err := regularFile(configPath); err != nil {
		return err
	}
	if err := regularFile(config.Database); err != nil {
		return err
	}
	database, err := canonical(config.Database)
	if err != nil {
		return err
	}
	for _, file := range []string{configPath, s.anchor, s.anchor + ".location"} {
		resolved, err := canonical(file)
		if err != nil {
			return err
		}
		if database == resolved || database+".account-key" == resolved || database+".setup-key" == resolved ||
			database+"-wal" == resolved || database+"-shm" == resolved {
			return errors.New("数据库路径和配置文件路径须使用不同的文件")
		}
	}
	if configPath == s.anchor+".location" || configPath == SetupPath(config.Database) {
		return errors.New("配置文件路径已被运行状态占用")
	}
	return nil
}

func canonical(path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	switch {
	case err == nil:
		return resolved, nil
	case !errors.Is(err, os.ErrNotExist):
		return "", err
	}
	parent, err := canonical(filepath.Dir(path))
	if err != nil {
		return "", err
	}
	return filepath.Join(parent, filepath.Base(path)), nil
}

func regularFile(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s 须为普通文件", path)
	}
	return nil
}

func writableDirectory(path string) error {
	if err := os.MkdirAll(path, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(path, ".swifterp-check-*")
	if err != nil {
		return err
	}
	return errors.Join(file.Close(), os.Remove(file.Name()))
}

func readJSON(path string, into any) error {
	if err := regularFile(path); err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(into); err != nil {
		return err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return errors.New("配置文件须包含一个 JSON 对象")
	}
	return nil
}

func writeJSON(path string, value any, replace bool) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(path, append(data, '\n'), replace)
}

// Publish a fully written private file in the same directory as its destination.
func writeFile(path string, data []byte, replace bool) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".swifterp-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if err := MakePrivate(file.Name(), false); err != nil {
		file.Close()
		return err
	}
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	if err := errors.Join(err, file.Close()); err != nil {
		return err
	}
	if !replace {
		return os.Link(file.Name(), path)
	}
	return os.Rename(file.Name(), path)
}
