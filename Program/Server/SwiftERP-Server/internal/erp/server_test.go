package erp

import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"swifterp/internal/serverconfig"
)

func TestSetupAndServerSettings(t *testing.T) {
	dir := t.TempDir()
	anchor := filepath.Join(dir, "data", "server.json")
	store, err := serverconfig.Open(anchor)
	if err != nil {
		t.Fatal(err)
	}
	cfg := store.Config()
	if err := store.Start(cfg, ""); err != nil {
		t.Fatal(err)
	}
	db, err := Open(cfg.Database)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	keyPath := serverconfig.SetupPath(cfg.Database)
	key, err := serverconfig.SetupKey(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	if reread, err := serverconfig.SetupKey(keyPath); err != nil || reread != key {
		t.Fatalf("stored setup key did not round trip: %v", err)
	}
	const origin = "https://erp.example.test"
	handler := NewHandler(db, origin, true, ServerOptions{
		Settings: store, SetupKey: key, FinishSetup: func() error { return serverconfig.RemoveSetupKey(keyPath) },
		Web: fstest.MapFS{"index.html": {Data: []byte("<html>SwiftERP</html>")}, "assets/erp.js": {Data: []byte("void 0")}},
	})
	c := client{handler: handler}
	var state struct{ Required bool }
	check(t, c.call("GET", "/setup", nil, nil), 200, &state)
	if !state.Required {
		t.Fatal("fresh database does not require setup")
	}
	for _, target := range []struct {
		path   string
		status int
	}{{"/", 200}, {"/settings", 200}, {"/assets/erp.js", 200}, {"/assets/missing.js", 404}, {"/api/v1/missing", 404}} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, origin+target.path, nil))
		check(t, response, target.status, nil)
	}
	input := map[string]string{"key": "wrong", "organization": "SwiftERP", "username": "admin", "password": testPassword}
	headers := map[string]string{"Origin": origin}
	check(t, c.call("POST", "/setup", input, headers), 403, nil)
	input["key"] = key
	check(t, c.call("POST", "/setup", input, nil), 403, nil)
	check(t, c.call("POST", "/setup", input, headers), 204, nil)
	if _, err := os.Stat(keyPath); !os.IsNotExist(err) {
		t.Fatalf("setup key still exists: %v", err)
	}
	check(t, c.call("GET", "/setup", nil, nil), 200, &state)
	if state.Required {
		t.Fatal("initialized database still requires setup")
	}
	check(t, c.call("POST", "/setup", input, headers), 409, nil)
	check(t, c.call("GET", "/server/settings", nil, nil), 401, nil)
	app := loginForTest(t, c, "admin")
	check(t, app.call("GET", "/server/settings", nil, nil), 403, nil)
	check(t, app.call("GET", "/users", nil, nil), 403, nil)
	mutation(t, webLoginForTest(t, c, "admin"), "/users", "settings-test-viewer", map[string]string{
		"username": "reader", "name": "只读", "role": "viewer", "password": testPassword,
	}, 201)
	login := func(username string) string {
		response := c.call("POST", "/session", map[string]string{"username": username, "password": testPassword, "client": "web"}, headers)
		check(t, response, 200, nil)
		cookie := response.Result().Cookies()[0]
		return cookie.Name + "=" + cookie.Value
	}
	check(t, c.call("GET", "/server/settings", nil, map[string]string{"Cookie": login("reader")}), 403, nil)
	headers["Cookie"] = login("admin")
	var settings serverconfig.Settings
	response := c.call("GET", "/server/settings", nil, headers)
	check(t, response, 200, &settings)
	if settings.RestartRequired || settings.Current.Port != 8080 || settings.Current != settings.Saved {
		t.Fatalf("invalid default settings: %#v", settings)
	}
	etag := response.Header().Get("ETag")
	headers["If-Match"] = etag
	if etag != `"`+settings.Version+`"` {
		t.Fatal("missing settings version")
	}
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(occupied.Addr().String())
	draft := settings.Saved
	draft.Port, _ = strconv.Atoi(port)
	check(t, c.call("PUT", "/server/settings", draft, headers), 422, nil)
	occupied.Close()
	draft.DatabasePath = filepath.Join(dir, "invalid.sqlite3")
	if err := os.WriteFile(draft.DatabasePath, []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	check(t, c.call("PUT", "/server/settings", draft, headers), 422, nil)
	draft.DatabasePath = filepath.Join(dir, "db", "new.sqlite3")
	draft.ConfigPath = filepath.Join(dir, "settings", "custom.json")
	draft.Origin = "https://warehouse.example.test/path"
	check(t, c.call("PUT", "/server/settings", draft, headers), 422, nil)
	draft.Origin = "http://warehouse.example.test"
	check(t, c.call("PUT", "/server/settings", draft, headers), 422, nil)
	draft.Origin = "https://warehouse.example.test"
	check(t, c.call("PUT", "/server/settings", draft, map[string]string{"Cookie": headers["Cookie"], "If-Match": etag}), 403, nil)
	check(t, c.call("PUT", "/server/settings", draft, headers), 200, &settings)
	if !settings.RestartRequired || settings.Current.DatabasePath == draft.DatabasePath || settings.Current.Origin != "" || settings.Saved != draft {
		t.Fatalf("settings did not stage changes: %#v", settings)
	}
	check(t, c.call("PUT", "/server/settings", draft, headers), 412, nil)
	reopened, err := serverconfig.Open(anchor)
	if err != nil {
		t.Fatal(err)
	}
	config := reopened.Config()
	publicAddress, err := config.BrowserOrigin()
	if err != nil || config.Database != draft.DatabasePath || !strings.HasSuffix(config.Listen, ":"+port) || config.DevHTTP || publicAddress != draft.Origin {
		t.Fatalf("saved settings not loaded on restart: %#v, %v", config, err)
	}
	var passkey struct {
		Available bool
		RPID      string
	}
	restarted := client{handler: NewHandler(db, publicAddress, !config.DevHTTP, ServerOptions{})}
	check(t, restarted.call("GET", "/passkeys", nil, nil), 200, &passkey)
	if !passkey.Available || passkey.RPID != "warehouse.example.test" {
		t.Fatalf("unexpected Passkey settings after restart: %#v", passkey)
	}
	var actions int
	if err := db.QueryRow("SELECT count(*) FROM audit_events WHERE action = 'system.server_settings.update'").Scan(&actions); err != nil || actions != 1 {
		t.Fatalf("settings audit: %d, %v", actions, err)
	}
}
