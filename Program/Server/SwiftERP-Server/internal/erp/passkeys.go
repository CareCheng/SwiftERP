package erp

import (
	"bytes"
	"context"
	"crypto/cipher"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/protocol/webauthncbor"
	"github.com/go-webauthn/webauthn/webauthn"
)

type accountSecurity struct {
	cipher  cipher.AEAD
	passkey *webauthn.WebAuthn
	rp      string
}

func newAccountSecurity(origin string, secure bool, options ServerOptions) accountSecurity {
	state := accountSecurity{cipher: accountCipher(options.AccountKey)}
	parsed, err := url.Parse(origin)
	if err != nil {
		return state
	}
	rp := strings.ToLower(parsed.Hostname())
	if (rp != "localhost" && (!secure || !strings.Contains(rp, ".") || net.ParseIP(rp) != nil)) || rp == "" {
		return state
	}
	provider, err := webauthn.New(&webauthn.Config{
		RPID: rp, RPDisplayName: "SwiftERP", RPOrigins: append([]string{origin}, options.AndroidOrigins...),
		AuthenticatorSelection: protocol.AuthenticatorSelection{ResidentKey: protocol.ResidentKeyRequirementRequired, UserVerification: protocol.VerificationRequired},
	})
	if err == nil {
		state.passkey, state.rp = provider, rp
	}
	return state
}

func (a *app) accountRoutes(mux *http.ServeMux, options ServerOptions) {
	mux.HandleFunc("POST /api/v1/session/verify", a.handle(a.secondStep))
	mux.HandleFunc("GET /api/v1/account", a.require("", a.getAccount))
	mux.HandleFunc("PUT /api/v1/account", a.require("", a.updateAccount))
	mux.HandleFunc("POST /api/v1/account/verify", a.require("", a.verifyAccount))
	mux.HandleFunc("POST /api/v1/account/totp", a.require("", a.totpSetup))
	mux.HandleFunc("POST /api/v1/account/security", a.require("", a.updateSecurity))
	mux.HandleFunc("GET /api/v1/passkeys", a.handle(func(w http.ResponseWriter, _ *http.Request) error {
		send(w, 200, map[string]any{"available": a.security.passkey != nil, "rpId": a.security.rp})
		return nil
	}))
	mux.HandleFunc("POST /api/v1/passkeys/start", a.handle(a.passkeyStart))
	mux.HandleFunc("POST /api/v1/passkeys/finish", a.handle(a.passkeyFinish))
	mux.HandleFunc("POST /api/v1/passkeys/bridge", a.handle(a.bridgeStart))
	mux.HandleFunc("POST /api/v1/passkeys/bridge/result", a.handle(a.bridgeResult))
	if len(options.AssetLinks) != 0 {
		mux.HandleFunc("GET /.well-known/assetlinks.json", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Write(options.AssetLinks)
		})
	}
	if len(options.AppleAssociation) != 0 {
		mux.HandleFunc("GET /.well-known/apple-app-site-association", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Write(options.AppleAssociation)
		})
	}
}

type passkeyUser struct {
	id, username, name string
	credentials        []webauthn.Credential
	registered         int
}

func (u passkeyUser) WebAuthnID() []byte                         { return []byte(u.id) }
func (u passkeyUser) WebAuthnName() string                       { return u.username }
func (u passkeyUser) WebAuthnDisplayName() string                { return u.name }
func (u passkeyUser) WebAuthnCredentials() []webauthn.Credential { return u.credentials }

func (a *app) loadPasskeyUser(ctx context.Context, tx *sql.Tx, id string) (passkeyUser, error) {
	var u passkeyUser
	u.id = id
	err := tx.QueryRowContext(ctx, "SELECT username,name FROM users WHERE id=? AND active=1", id).Scan(&u.username, &u.name)
	if err != nil {
		return u, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT credential FROM account_passkeys WHERE user_id=?", id)
	if err != nil {
		return u, err
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		var item webauthn.Credential
		if err := rows.Scan(&raw); err != nil {
			return u, err
		}
		if err := json.Unmarshal([]byte(raw), &item); err != nil {
			return u, err
		}
		u.registered++
		if a.security.acceptsPasskey(item) {
			u.credentials = append(u.credentials, item)
		}
	}
	return u, rows.Err()
}

func (s accountSecurity) acceptsPasskey(credential webauthn.Credential) bool {
	if s.passkey == nil {
		return false
	}
	// Read the RP ID hash from the stored registration attestation verified by WebAuthn.
	var object protocol.AttestationObject
	var data protocol.AuthenticatorData
	if webauthncbor.Unmarshal(credential.Attestation.Object, &object) != nil || data.Unmarshal(object.RawAuthData) != nil {
		return false
	}
	hash := sha256.Sum256([]byte(s.rp))
	return bytes.Equal(data.RPIDHash, hash[:])
}

type passkeyInput struct{ Mode, Client, Attempt, Label, Bridge string }

type passkeyIntent struct {
	Mode, Attempt, Label, Bridge string
	WebAuthn                     *webauthn.SessionData
}

type bridgeIntent struct {
	Mode, Attempt, Label, Proof string
	Completed                   bool
	UserID                      string
	Epoch                       int
}

func (a *app) identifyPasskey(ctx context.Context, tx *sql.Tx, r *http.Request, input passkeyInput) (authRequest, error) {
	request := authRequest{client: input.Client}
	switch input.Mode {
	case "login":
		return request, nil
	case "second":
		attempt, err := readAuthRequest(ctx, tx, input.Attempt, "second")
		if err != nil {
			return request, err
		}
		if attempt.client != input.Client {
			return request, forbidden
		}
		request.userID, request.epoch = attempt.userID, attempt.epoch
	case "register", "reauth":
		auth, err := a.credential(r)
		if err != nil {
			return request, err
		}
		if auth.client() != input.Client {
			return request, forbidden
		}
		p, err := actor(ctx, tx, auth)
		if err != nil {
			return request, err
		}
		if input.Mode == "register" {
			if err := recent(ctx, tx, auth, p.User.ID); err != nil {
				return request, err
			}
			if !textValid(strings.TrimSpace(input.Label), 120) {
				return request, invalid("请输入 Passkey 名称")
			}
		}
		request.userID, request.session = p.User.ID, auth.token
		if err := tx.QueryRowContext(ctx, "SELECT security_version FROM users WHERE id=?", p.User.ID).Scan(&request.epoch); err != nil {
			return request, err
		}
	default:
		return request, badRequest
	}
	return request, nil
}

func (a *app) passkeyStart(w http.ResponseWriter, r *http.Request) error {
	if a.security.passkey == nil {
		return problem{422, "passkey_unavailable", "当前服务器需要配置 HTTPS 登录域名"}
	}
	var input passkeyInput
	if err := read(w, r, &input); err != nil {
		return err
	}
	if err := a.checkClient(r, input.Client); err != nil {
		return err
	}
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var request authRequest
	ceremony := passkeyIntent{Mode: input.Mode, Attempt: input.Attempt, Label: strings.TrimSpace(input.Label), Bridge: input.Bridge}
	if input.Bridge != "" {
		if input.Client != "web" {
			return forbidden
		}
		var bridge bridgeIntent
		request, bridge, err = getBridge(ctx, tx, input.Bridge)
		if err != nil {
			return err
		}
		if bridge.Completed {
			return expiredVerification
		}
		ceremony.Mode, ceremony.Attempt, ceremony.Label = bridge.Mode, bridge.Attempt, bridge.Label
	} else {
		request, err = a.identifyPasskey(ctx, tx, r, input)
		if err != nil {
			return err
		}
	}
	if err := a.authRate(w, r, request.userID); err != nil {
		return err
	}
	var options any
	switch ceremony.Mode {
	case "login":
		assertion, session, err := a.security.passkey.BeginDiscoverableLogin(webauthn.WithUserVerification(protocol.VerificationRequired))
		if err != nil {
			return err
		}
		options, ceremony.WebAuthn = assertion.Response, session
	case "second", "reauth", "register":
		u, err := a.loadPasskeyUser(ctx, tx, request.userID)
		if err != nil {
			return err
		}
		if ceremony.Mode == "register" {
			if u.registered >= 20 {
				return conflict("passkey_limit", "账户最多可绑定 20 个 Passkey")
			}
			creation, session, err := a.security.passkey.BeginRegistration(u,
				webauthn.WithExclusions(webauthn.Credentials(u.credentials).CredentialDescriptors()))
			if err != nil {
				return err
			}
			options, ceremony.WebAuthn = creation.Response, session
		} else {
			if len(u.credentials) == 0 {
				return invalid("此账户尚未添加 Passkey")
			}
			assertion, session, err := a.security.passkey.BeginLogin(u, webauthn.WithUserVerification(protocol.VerificationRequired))
			if err != nil {
				return err
			}
			options, ceremony.WebAuthn = assertion.Response, session
		}
	}
	request.purpose = "passkey"
	token, err := saveAuthRequest(ctx, tx, request, ceremony)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	send(w, 200, map[string]any{"attempt": token, "mode": ceremony.Mode, "publicKey": options})
	return nil
}

func (a *app) passkeyFinish(w http.ResponseWriter, r *http.Request) error {
	if a.security.passkey == nil {
		return notFound
	}
	var input struct {
		Attempt, Client string
		Credential      json.RawMessage
	}
	if err := read(w, r, &input); err != nil {
		return err
	}
	if err := a.checkClient(r, input.Client); err != nil {
		return err
	}
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	request, err := readAuthRequest(ctx, tx, input.Attempt, "passkey")
	if err != nil {
		return err
	}
	var ceremony passkeyIntent
	if err := json.Unmarshal(request.data, &ceremony); err != nil {
		return err
	}
	if (ceremony.Bridge == "" && request.client != input.Client) || (ceremony.Bridge != "" && input.Client != "web") {
		return forbidden
	}
	if err := a.authRate(w, r, request.userID); err != nil {
		return err
	}
	if err := consumeAuthRequest(ctx, tx, input.Attempt); err != nil {
		return err
	}
	id, cred, err := a.validatePasskey(ctx, tx, request, ceremony, input.Credential)
	if err != nil {
		if err == invalidVerification {
			if failure := tx.Commit(); failure != nil {
				return failure
			}
		}
		return err
	}
	auth := authentication{token: request.session, browser: request.client == "web"}
	var p principal
	if request.session != "" {
		p, err = actor(ctx, tx, auth)
		if err != nil {
			return err
		}
		if ceremony.Bridge == "" {
			fromRequest, err := a.credential(r)
			if err != nil || fromRequest != auth {
				return forbidden
			}
		}
	}
	if ceremony.Mode == "second" {
		attempt, err := readAuthRequest(ctx, tx, ceremony.Attempt, "second")
		if err != nil {
			return err
		}
		if attempt.userID != id || attempt.client != request.client {
			return forbidden
		}
		if err := consumeAuthRequest(ctx, tx, ceremony.Attempt); err != nil {
			return err
		}
	}
	if ceremony.Mode == "register" {
		if err := recent(ctx, tx, auth, id); err != nil {
			return err
		}
	} else if err := updatePasskeyUsage(ctx, tx, cred); err != nil {
		return err
	}
	if ceremony.Bridge != "" {
		base, bridge, err := getBridge(ctx, tx, ceremony.Bridge)
		if err != nil {
			return err
		}
		if bridge.Completed || base.client != request.client || base.session != request.session {
			return expiredVerification
		}
		if err := tx.QueryRowContext(ctx, "SELECT security_version FROM users WHERE id=? AND active=1", id).Scan(&bridge.Epoch); err != nil {
			return err
		}
		bridge.Completed, bridge.UserID = true, id
		if ceremony.Mode == "register" {
			// Delay the write until the initiating app proves possession of the verifier.
			return a.completeBridge(w, r, tx, ceremony.Bridge, bridge, cred)
		}
		return a.completeBridge(w, r, tx, ceremony.Bridge, bridge, nil)
	}
	switch ceremony.Mode {
	case "register":
		if err := storePasskey(ctx, tx, p, ceremony.Label, cred, requestID(r)); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		w.WriteHeader(204)
		return nil
	case "reauth":
		return markVerified(w, r, tx, p, auth)
	}
	return a.finishLogin(w, r, tx, id, request.client, "session.login.passkey")
}

func (a *app) validatePasskey(ctx context.Context, tx *sql.Tx, request authRequest, ceremony passkeyIntent, response []byte) (string, *webauthn.Credential, error) {
	if ceremony.Mode == "register" {
		u, err := a.loadPasskeyUser(ctx, tx, request.userID)
		if err != nil {
			return "", nil, err
		}
		parsed, err := protocol.ParseCredentialCreationResponseBytes(response)
		if err != nil {
			return "", nil, invalidVerification
		}
		credential, err := a.security.passkey.CreateCredential(u, *ceremony.WebAuthn, parsed)
		if err != nil || !credential.Flags.UserVerified {
			return "", nil, invalidVerification
		}
		return u.id, credential, nil
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(response)
	if err != nil {
		return "", nil, invalidVerification
	}
	if request.userID != "" {
		u, err := a.loadPasskeyUser(ctx, tx, request.userID)
		if err != nil {
			return "", nil, err
		}
		if len(parsed.Response.UserHandle) != 0 && string(parsed.Response.UserHandle) != u.id {
			return "", nil, invalidVerification
		}
		credential, err := a.security.passkey.ValidateLogin(u, *ceremony.WebAuthn, parsed)
		if err != nil {
			return "", nil, invalidVerification
		}
		return u.id, credential, nil
	}
	u, credential, err := a.security.passkey.ValidatePasskeyLogin(func(rawID, userHandle []byte) (webauthn.User, error) {
		var owner string
		if err := tx.QueryRowContext(ctx, "SELECT user_id FROM account_passkeys WHERE credential_id=?", base64.RawURLEncoding.EncodeToString(rawID)).Scan(&owner); err != nil {
			return nil, err
		}
		if owner != string(userHandle) {
			return nil, invalidVerification
		}
		return a.loadPasskeyUser(ctx, tx, owner)
	}, *ceremony.WebAuthn, parsed)
	if err != nil {
		return "", nil, invalidVerification
	}
	return string(u.WebAuthnID()), credential, nil
}

func updatePasskeyUsage(ctx context.Context, tx *sql.Tx, credential *webauthn.Credential) error {
	raw, err := json.Marshal(credential)
	if err != nil {
		return err
	}
	return verifiedRow(tx.ExecContext(ctx, "UPDATE account_passkeys SET credential=?,used_at=? WHERE credential_id=?",
		string(raw), time.Now().Unix(), base64.RawURLEncoding.EncodeToString(credential.ID)))
}

func storePasskey(ctx context.Context, tx *sql.Tx, p principal, label string, credential *webauthn.Credential, rid string) error {
	raw, err := json.Marshal(credential)
	if err != nil {
		return err
	}
	id := base64.RawURLEncoding.EncodeToString(credential.ID)
	result, err := tx.ExecContext(ctx, `INSERT INTO account_passkeys(credential_id,user_id,label,credential,created_at)
		SELECT ?,?,?,?,? WHERE (SELECT count(*) FROM account_passkeys WHERE user_id=?)<20 ON CONFLICT(credential_id) DO NOTHING`,
		id, p.User.ID, label, string(raw), time.Now().Unix(), p.User.ID)
	if err != nil {
		return err
	}
	if count, err := result.RowsAffected(); err != nil || count != 1 {
		if err != nil {
			return err
		}
		return conflict("passkey_exists", "此 Passkey 已绑定或账户已达到绑定上限")
	}
	return audit(ctx, tx, p.OrgID, p.User.ID, "account.passkey.bind", p.User.ID, rid, "success")
}

func getBridge(ctx context.Context, tx *sql.Tx, token string) (authRequest, bridgeIntent, error) {
	var bridge bridgeIntent
	request, err := readAuthRequest(ctx, tx, token, "bridge")
	if err != nil {
		return request, bridge, err
	}
	err = json.Unmarshal(request.data, &bridge)
	return request, bridge, err
}

func (a *app) bridgeStart(w http.ResponseWriter, r *http.Request) error {
	if a.security.passkey == nil {
		return problem{422, "passkey_unavailable", "当前服务器需要配置 HTTPS 登录域名"}
	}
	var input struct{ Mode, Attempt, Label, Proof string }
	if err := read(w, r, &input); err != nil {
		return err
	}
	if err := a.checkClient(r, "app"); err != nil {
		return err
	}
	if raw, err := hex.DecodeString(input.Proof); err != nil || len(raw) != 32 {
		return badRequest
	}
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	request, err := a.identifyPasskey(ctx, tx, r, passkeyInput{Mode: input.Mode, Attempt: input.Attempt, Label: input.Label, Client: "app"})
	if err != nil {
		return err
	}
	if err := a.authRate(w, r, request.userID); err != nil {
		return err
	}
	request.purpose = "bridge"
	token, err := saveAuthRequest(ctx, tx, request, bridgeIntent{Mode: input.Mode, Attempt: input.Attempt, Label: strings.TrimSpace(input.Label), Proof: input.Proof})
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	send(w, 200, map[string]string{"ticket": token})
	return nil
}

type bridgeData struct {
	bridgeIntent
	Credential *webauthn.Credential
}

func (a *app) completeBridge(w http.ResponseWriter, r *http.Request, tx *sql.Tx, token string, bridge bridgeIntent, credential *webauthn.Credential) error {
	raw, err := json.Marshal(bridgeData{bridge, credential})
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(r.Context(), "UPDATE auth_requests SET data=? WHERE token_hash=?", string(raw), tokenDigest(token)); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}

func (a *app) bridgeResult(w http.ResponseWriter, r *http.Request) error {
	var input struct{ Ticket, Verifier string }
	if err := read(w, r, &input); err != nil {
		return err
	}
	if err := a.checkClient(r, "app"); err != nil {
		return err
	}
	if len(input.Verifier) != 64 {
		return badRequest
	}
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	request, bridge, err := getBridge(ctx, tx, input.Ticket)
	if err != nil {
		return err
	}
	if subtle.ConstantTimeCompare([]byte(bridge.Proof), []byte(tokenDigest(input.Verifier))) != 1 {
		return forbidden
	}
	if !bridge.Completed {
		send(w, 202, map[string]bool{"pending": true})
		return nil
	}
	var valid bool
	err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM users WHERE id=? AND active=1 AND security_version=?)", bridge.UserID, bridge.Epoch).Scan(&valid)
	if err != nil {
		return err
	}
	if !valid {
		return expiredVerification
	}
	if err := consumeAuthRequest(ctx, tx, input.Ticket); err != nil {
		return err
	}
	if bridge.Mode == "register" || bridge.Mode == "reauth" {
		auth, err := a.credential(r)
		if err != nil {
			return err
		}
		if auth.token != request.session || auth.browser {
			return forbidden
		}
		p, err := actor(ctx, tx, auth)
		if err != nil {
			return err
		}
		if bridge.Mode == "reauth" {
			return markVerified(w, r, tx, p, auth)
		}
		if err := recent(ctx, tx, auth, p.User.ID); err != nil {
			return err
		}
		var content bridgeData
		if err := json.Unmarshal(request.data, &content); err != nil {
			return err
		}
		if content.Credential == nil {
			return errors.New("passkey bridge missing registration")
		}
		if err := storePasskey(ctx, tx, p, bridge.Label, content.Credential, requestID(r)); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		w.WriteHeader(204)
		return nil
	}
	return a.finishLogin(w, r, tx, bridge.UserID, "app", "session.login.passkey")
}
