package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"

	"swifterp/internal/dbupgrade"
	"swifterp/internal/release"
)

func main() {
	if len(os.Args) != 4 {
		log.Fatal("release-manifest <tag> <sources.json> <asset-directory>")
	}
	if err := sign(os.Args[1], os.Args[2], os.Args[3]); err != nil {
		log.Fatal(err)
	}
}

func sign(tag, rules, directory string) error {
	key, err := release.ParseKey(os.Getenv("SWIFTERP_SERVER_UPDATE_PUBLIC_KEY"))
	if err != nil {
		return err
	}
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(os.Getenv("SWIFTERP_SERVER_UPDATE_SEED")))
	if err != nil || len(seed) != ed25519.SeedSize {
		return fmt.Errorf("发行签名种子配置无效")
	}
	private := ed25519.NewKeyFromSeed(seed)
	if !bytes.Equal(key, private.Public().(ed25519.PublicKey)) {
		return fmt.Errorf("发行签名密钥与启动器使用的公钥不匹配")
	}
	m := release.Manifest{
		Identity: release.Identity{Version: tag, Schema: dbupgrade.Schema},
		Format:   1, MinLauncher: release.LauncherProtocol, Assets: make(map[string]release.Asset),
	}
	input, err := os.ReadFile(rules)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(input, &m.Sources); err != nil {
		return err
	}
	floor, err := dbupgrade.DirectFloor()
	if err != nil {
		return err
	}
	direct := false
	for _, s := range m.Sources {
		if s.Via == "" {
			direct = true
			if s.MinSchema < floor {
				return fmt.Errorf("结构 %d 须指定必经版本，当前更新包的直升起点为 %d", s.MinSchema, floor)
			}
		}
	}
	if !direct {
		return fmt.Errorf("更新清单至少需要一条直升规则")
	}
	for _, platform := range []string{"linux-amd64", "linux-arm64", "darwin-amd64", "darwin-arm64", "windows-amd64", "windows-arm64"} {
		file, err := os.Open(filepath.Join(directory, release.ArchiveName(platform)))
		if err != nil {
			return err
		}
		hash := sha256.New()
		size, err := io.Copy(hash, file)
		file.Close()
		if err != nil {
			return err
		}
		m.Assets[platform] = release.Asset{SHA256: hex.EncodeToString(hash.Sum(nil)), Bytes: size}
	}
	payload, err := json.Marshal(m)
	if err != nil {
		return err
	}
	signed, err := json.Marshal(release.Envelope{Manifest: payload, Signature: ed25519.Sign(private, payload)})
	if err != nil {
		return err
	}
	if _, err := release.Verify(signed, key, tag); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(directory, "server-update.json"), signed, 0644)
}
