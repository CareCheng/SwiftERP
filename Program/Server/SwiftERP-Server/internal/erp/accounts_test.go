package erp

import (
	"strings"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
)

func TestAccountMFA(t *testing.T) {
	db, _ := testDatabase(t)
	anonymous := client{handler: NewHandler(db, "https://erp.example.test", true, ServerOptions{})}
	app := loginForTest(t, anonymous, "owner")
	web := webLoginForTest(t, anonymous, "owner")
	check(t, app.call("GET", "/users", nil, nil), 403, nil)
	check(t, app.call("GET", "/audit", nil, nil), 403, nil)
	check(t, web.call("GET", "/users", nil, nil), 200, nil)
	check(t, anonymous.call("GET", "/users", nil, map[string]string{"Cookie": "__Host-swifterp_session=" + app.token}), 401, nil)
	check(t, app.call("POST", "/account/security", map[string]any{"action": "mfa", "enabled": true}, nil), 409, nil)

	var setup map[string]string
	check(t, app.call("POST", "/account/totp", map[string]string{}, nil), 200, &setup)
	code, err := totp.GenerateCode(setup["secret"], time.Now().Add(-30*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	check(t, app.call("POST", "/account/totp", map[string]string{"attempt": setup["attempt"], "code": code}, nil), 204, nil)
	var stored []byte
	if err := db.QueryRow("SELECT secret FROM account_totp").Scan(&stored); err != nil || strings.Contains(string(stored), setup["secret"]) {
		t.Fatalf("verifier seed was not encrypted: %v", err)
	}
	check(t, web.call("GET", "/session", nil, nil), 401, nil)
	var recovery struct{ RecoveryCodes []string }
	check(t, app.call("POST", "/account/security", map[string]any{"action": "mfa", "enabled": true}, nil), 200, &recovery)
	if len(recovery.RecoveryCodes) != 8 {
		t.Fatal("missing recovery codes")
	}
	check(t, app.call("POST", "/account/security", map[string]any{"action": "totp.remove"}, nil), 409, nil)

	credentials := map[string]string{"username": "owner", "password": testPassword, "client": "app"}
	start := func() string {
		t.Helper()
		var pending struct {
			Attempt string
			Methods []string
		}
		response := anonymous.call("POST", "/session", credentials, nil)
		check(t, response, 202, &pending)
		if strings.Contains(response.Body.String(), `"token"`) || len(response.Result().Cookies()) != 0 || len(pending.Methods) != 2 {
			t.Fatal("first step granted a full session or lost a method")
		}
		return pending.Attempt
	}
	attempt := start()
	partial := client{handler: anonymous.handler, token: attempt}
	check(t, partial.call("GET", "/account", nil, nil), 401, nil)
	var signed struct{ Token string }
	code, err = totp.GenerateCode(setup["secret"], time.Now())
	if err != nil {
		t.Fatal(err)
	}
	verify := map[string]string{"attempt": attempt, "client": "app", "method": "totp", "code": code}
	check(t, anonymous.call("POST", "/session/verify", verify, nil), 200, &signed)
	check(t, anonymous.call("POST", "/session/verify", verify, nil), 410, nil)
	verify["attempt"] = start()
	check(t, anonymous.call("POST", "/session/verify", verify, nil), 422, nil)
	verify["method"], verify["code"] = "recovery", recovery.RecoveryCodes[0]
	check(t, anonymous.call("POST", "/session/verify", verify, nil), 200, nil)
	verify["attempt"] = start()
	check(t, anonymous.call("POST", "/session/verify", verify, nil), 422, nil)
	app.token = signed.Token
	var profile accountState
	check(t, app.call("GET", "/account", nil, nil), 200, &profile)
	if profile.RecoveryRemaining != 7 || !profile.TOTP || !profile.MFA {
		t.Fatalf("unexpected account state: %+v", profile)
	}
	check(t, app.call("PUT", "/account", map[string]string{"name": "李明", "username": "new-owner"}, map[string]string{"If-Match": versionTag(profile.User.Version)}), 200, nil)
	check(t, anonymous.call("POST", "/session", credentials, nil), 401, nil)
	credentials["username"] = "new-owner"
	verify["attempt"] = start()
	// An account security change invalidates pending login attempts on every client.
	check(t, app.call("POST", "/account/security", map[string]any{"action": "mfa", "enabled": false}, nil), 200, nil)
	verify["code"] = recovery.RecoveryCodes[1]
	check(t, anonymous.call("POST", "/session/verify", verify, nil), 410, nil)
	check(t, anonymous.call("POST", "/session", credentials, nil), 200, nil)
}
