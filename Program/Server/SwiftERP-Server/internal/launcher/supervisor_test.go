//go:build linux

package launcher

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"swifterp/internal/dbupgrade"
	"swifterp/internal/release"
)

type fixtureFeed struct {
	packages map[string]string
	releases map[string]release.Manifest
}

func (f fixtureFeed) Latest(context.Context, string) (release.Info, error) {
	return release.Info{Tag: "v0.1.4", Notes: "integration fixture"}, nil
}

func (f fixtureFeed) Manifest(_ context.Context, version string) (release.Manifest, error) {
	m, ok := f.releases[version]
	if !ok {
		return m, errors.New("fixture release unavailable")
	}
	return m, nil
}

func (f fixtureFeed) Download(_ context.Context, m release.Manifest, _, destination string) error {
	return copyFile(f.packages[m.Version], destination, true)
}

func TestManagedUpdateAndBridgeRecovery(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and starts the real service")
	}
	directory := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	build := func(version string) string {
		t.Helper()
		binary := filepath.Join(directory, version)
		command := exec.CommandContext(ctx, "go", "build", "-ldflags", "-X swifterp/internal/release.Version="+version, "-o", binary, "../../cmd/swifterp")
		if data, err := command.CombinedOutput(); err != nil {
			t.Fatalf("build %s: %v\n%s", version, err, data)
		}
		return binary
	}
	seed := build("v0.1.2")
	bridge := build("v0.1.3")
	target := build("v0.1.4")
	marker := filepath.Join(directory, "fail-migration")
	if err := os.WriteFile(marker, nil, 0600); err != nil {
		t.Fatal(err)
	}
	wrapper := filepath.Join(directory, "candidate")
	script := fmt.Sprintf("#!/bin/sh\nif [ \"$1\" = migrate ] && [ -e %q ]; then exit 1; fi\nexec %q \"$@\"\n", marker, target)
	if err := os.WriteFile(wrapper, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}

	asset := release.Asset{SHA256: strings.Repeat("1", 64), Bytes: 1}
	source := release.Source{MinSchema: dbupgrade.Schema, MaxSchema: dbupgrade.Schema}
	feed := fixtureFeed{
		packages: map[string]string{"v0.1.3": bridge, "v0.1.4": wrapper},
		releases: map[string]release.Manifest{},
	}
	for _, version := range []string{"v0.1.3", "v0.1.4"} {
		m := release.Manifest{Identity: release.Identity{Version: version, Schema: dbupgrade.Schema}, Format: 1, MinLauncher: 1,
			Sources: []release.Source{source}, Assets: map[string]release.Asset{runtime.GOOS + "-" + runtime.GOARCH: asset}}
		if version == "v0.1.4" {
			m.Sources[0].Via = "v0.1.3"
		}
		feed.releases[version] = m
	}

	legacy := filepath.Join(directory, "legacy.sqlite")
	init := exec.CommandContext(ctx, seed, "init", "-db", legacy, "-org", "Release Fixture", "-user", "release-admin")
	const password = "fixture-admin-123"
	init.Stdin = strings.NewReader(password + "\n")
	if data, err := init.CombinedOutput(); err != nil {
		t.Fatalf("init: %v %s", err, data)
	}
	if err := os.WriteFile(legacy+".account-key", []byte(strings.Repeat("a", 32)), 0600); err != nil {
		t.Fatal(err)
	}
	options := Options{State: filepath.Join(directory, "instance"), Seed: seed, ImportDB: legacy}
	socket, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	origin := "http://" + socket.Addr().String()
	options.ServeArgs = []string{"-listen", socket.Addr().String(), "-origin", origin, "-dev-http"}
	socket.Close()

	start := func() func() {
		t.Helper()
		instance, stop := context.WithCancel(ctx)
		result := make(chan error, 1)
		go func() { result <- run(instance, options, feed) }()
		return func() {
			stop()
			if err := <-result; err != nil && !errors.Is(err, context.Canceled) {
				t.Errorf("launcher: %v", err)
			}
		}
	}
	stop := start()
	defer func() { stop() }()
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 500 * time.Millisecond}
	call := func(method, path, payload, requestOrigin string, output any) (int, error) {
		req, err := http.NewRequestWithContext(ctx, method, origin+"/api/v1"+path, strings.NewReader(payload))
		if err != nil {
			return 0, err
		}
		req.Header.Set("Origin", requestOrigin)
		req.Header.Set("Content-Type", "application/json")
		response, err := client.Do(req)
		if err != nil {
			return 0, err
		}
		defer response.Body.Close()
		if output != nil && response.StatusCode < 300 {
			err = json.NewDecoder(response.Body).Decode(output)
		} else {
			io.Copy(io.Discard, response.Body)
		}
		return response.StatusCode, err
	}
	waitFor := func(path, key, expected string) {
		t.Helper()
		until := time.Now().Add(20 * time.Second)
		for time.Now().Before(until) && ctx.Err() == nil {
			var value map[string]any
			code, err := call("GET", path, "", origin, &value)
			if code == 200 && err == nil && value[key] == expected {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("timeout waiting for %s %s=%s", path, key, expected)
	}
	request := func(method, path, body, requestOrigin string, expected int, output any) {
		t.Helper()
		code, err := call(method, path, body, requestOrigin, output)
		if code != expected || err != nil {
			t.Fatalf("%s %s = %d, %v (wanted %d)", method, path, code, err, expected)
		}
	}

	waitFor("/health", "version", "v0.1.2")
	request("GET", "/server/update", "", origin, 401, nil)
	request("POST", "/session", `{"username":"release-admin","password":"fixture-admin-123","client":"web"}`, origin, 200, nil)
	request("POST", "/server/update/check", `{"channel":"stable"}`, "http://wrong.example", 403, nil)
	var plan proposal
	request("POST", "/server/update/check", `{"channel":"stable"}`, origin, 200, &plan)
	if len(plan.Route) != 2 || plan.Route[0].Version != "v0.1.3" || plan.ID == "" {
		t.Fatalf("wrong route: %+v", plan)
	}
	request("POST", "/server/update", fmt.Sprintf(`{"id":%q}`, plan.ID), origin, 202, nil)
	waitFor("/server/update", "state", "failed")
	waitFor("/health", "version", "v0.1.3")
	waitFor("/session", "organizationName", "Release Fixture")
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	request("POST", "/server/update/check", `{"channel":"stable"}`, origin, 200, &plan)
	if len(plan.Route) != 1 {
		t.Fatalf("retry did not start from the verified bridge: %+v", plan)
	}
	request("POST", "/server/update", fmt.Sprintf(`{"id":%q}`, plan.ID), origin, 202, nil)
	waitFor("/server/update", "state", "complete")
	waitFor("/health", "version", "v0.1.4")
	waitFor("/session", "organizationName", "Release Fixture")

	stop()
	options.Seed = filepath.Join(directory, "missing-seed")
	stop = start()
	waitFor("/health", "version", "v0.1.4")
	waitFor("/session", "organizationName", "Release Fixture")
	control, err := dbupgrade.Open(filepath.Join(options.State, "updates.sqlite"), "ro")
	if err != nil {
		t.Fatal(err)
	}
	defer control.Close()
	saved, err := loadState(ctx, control)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Active.Version != "v0.1.4" || saved.Previous.Version != "v0.1.3" {
		t.Fatalf("unexpected checkpoints: %+v", saved)
	}
	key, err := os.ReadFile(filepath.Join(options.State, saved.Active.Directory, "swifterp.sqlite3.account-key"))
	if err != nil || string(key) != strings.Repeat("a", 32) {
		t.Fatalf("account key was not preserved: %v", err)
	}
}

func TestMissingUpdateStatePreservesGenerations(t *testing.T) {
	root := t.TempDir()
	generation := filepath.Join(root, "generation-existing")
	if err := os.Mkdir(generation, 0700); err != nil {
		t.Fatal(err)
	}
	previous := filepath.Join(generation, "swifterp.sqlite3")
	if err := os.WriteFile(previous, []byte("original data"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := run(t.Context(), Options{State: root}, nil); err == nil ||
		!strings.Contains(err.Error(), "更新状态记录缺失") {
		t.Fatalf("unexpected recovery result: %v", err)
	}
	if data, err := os.ReadFile(previous); err != nil || string(data) != "original data" {
		t.Fatalf("the prior data was modified: %q %v", data, err)
	}
}
