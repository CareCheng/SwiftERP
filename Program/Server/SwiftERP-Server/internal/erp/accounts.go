package erp

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"
)

const sessionLife = 12 * time.Hour
const verificationLife = 5 * time.Minute

var expiredVerification = problem{410, "verification_expired", "验证已过期，请重新发起"}
var invalidVerification = problem{422, "invalid_verification", "验证未通过，请核对后重试"}
var recentVerification = problem{403, "verification_required", "请重新验证身份后继续"}

func (auth authentication) client() string {
	if auth.browser {
		return "web"
	}
	return "app"
}

func (a *app) checkClient(r *http.Request, client string) error {
	switch client {
	case "web":
		if !a.browserRequest(r) {
			return forbidden
		}
	case "app":
		if r.Header.Get("Origin") != "" {
			return forbidden
		}
	default:
		return badRequest
	}
	return nil
}

func sessionResponse(w http.ResponseWriter, a *app, p principal, token, client string) {
	if client == "web" {
		a.setCookie(w, token, int(sessionLife.Seconds()))
		send(w, 200, p)
		return
	}
	send(w, 200, struct {
		principal
		Token string `json:"token"`
	}{p, token})
}

func (a *app) finishLogin(w http.ResponseWriter, r *http.Request, tx *sql.Tx, userID, client, action string) error {
	if client == "app" && r.Header.Get(deviceSessionHeader) == "1" {
		return a.startDeviceSession(w, r, tx, userID, action)
	}
	ctx := r.Context()
	token := randomToken()
	auth := authentication{token: tokenDigest(token), browser: client == "web"}
	now := time.Now()
	if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE expires_at<=?", now.Unix()); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO sessions(token_hash,user_id,expires_at,client,verified_at)
		VALUES(?,?,?,?,?)`, auth.token, userID, now.Add(sessionLife).Unix(), client, now.Unix()); err != nil {
		return err
	}
	p, err := actor(ctx, tx, auth)
	if err != nil {
		return err
	}
	if err := audit(ctx, tx, p.OrgID, userID, action, userID, requestID(r), "success"); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	sessionResponse(w, a, p, token, client)
	return nil
}

type authRequest struct {
	purpose, userID, client, session string
	epoch                            int
	data                             json.RawMessage
}

func saveAuthRequest(ctx context.Context, tx *sql.Tx, request authRequest, data any) (string, error) {
	encoded, err := json.Marshal(data)
	if err != nil {
		return "", err
	}
	now := time.Now()
	if _, err := tx.ExecContext(ctx, "DELETE FROM auth_requests WHERE expires_at<=?", now.Unix()); err != nil {
		return "", err
	}
	token := randomToken()
	_, err = tx.ExecContext(ctx, `INSERT INTO auth_requests VALUES(?,?,NULLIF(?,''),?,?,?,?,?)`,
		tokenDigest(token), request.purpose, request.userID, request.epoch, request.client, request.session,
		now.Add(verificationLife).Unix(), string(encoded))
	return token, err
}

func readAuthRequest(ctx context.Context, tx *sql.Tx, token, purpose string) (authRequest, error) {
	var request authRequest
	var data string
	if len(token) != 64 {
		return request, expiredVerification
	}
	err := tx.QueryRowContext(ctx, `SELECT purpose,COALESCE(user_id,''),security_version,client,session_hash,data FROM auth_requests
		WHERE token_hash=? AND purpose=? AND expires_at>? AND (user_id IS NULL OR EXISTS
		(SELECT 1 FROM users WHERE users.id=auth_requests.user_id AND active=1 AND users.security_version=auth_requests.security_version))`,
		tokenDigest(token), purpose, time.Now().Unix()).Scan(&request.purpose, &request.userID, &request.epoch, &request.client, &request.session, &data)
	request.data = json.RawMessage(data)
	if errors.Is(err, sql.ErrNoRows) {
		return request, expiredVerification
	}
	return request, err
}

func consumeAuthRequest(ctx context.Context, tx *sql.Tx, token string) error {
	_, err := tx.ExecContext(ctx, "DELETE FROM auth_requests WHERE token_hash=?", tokenDigest(token))
	return err
}

type accountState struct {
	MFA               bool         `json:"mfa"`
	TOTP              bool         `json:"totp"`
	RecoveryRemaining int          `json:"recoveryRemaining"`
	PasskeyAvailable  bool         `json:"passkeyAvailable"`
	RPID              string       `json:"rpId"`
	Passkeys          []passkeyRow `json:"passkeys"`
	User              user         `json:"user"`
}

type passkeyRow struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	CreatedAt int64  `json:"createdAt"`
	UsedAt    int64  `json:"usedAt"`
	Usable    bool   `json:"usable"`
}

func (a *app) account(ctx context.Context, db interface {
	database
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, p principal) (accountState, error) {
	state := accountState{User: p.User, Passkeys: []passkeyRow{}, PasskeyAvailable: a.security.passkey != nil, RPID: a.security.rp}
	err := db.QueryRowContext(ctx, `SELECT mfa_required,
		EXISTS(SELECT 1 FROM account_totp WHERE user_id=users.id),
		(SELECT count(*) FROM account_recovery_codes WHERE user_id=users.id)
		FROM users WHERE id=?`, p.User.ID).Scan(&state.MFA, &state.TOTP, &state.RecoveryRemaining)
	if err != nil {
		return state, err
	}
	rows, err := db.QueryContext(ctx, "SELECT credential_id,label,created_at,used_at,credential FROM account_passkeys WHERE user_id=? ORDER BY created_at,credential_id", p.User.ID)
	if err != nil {
		return state, err
	}
	defer rows.Close()
	for rows.Next() {
		var item passkeyRow
		var raw string
		if err := rows.Scan(&item.ID, &item.Label, &item.CreatedAt, &item.UsedAt, &raw); err != nil {
			return state, err
		}
		var credential webauthn.Credential
		if err := json.Unmarshal([]byte(raw), &credential); err != nil {
			return state, err
		}
		item.Usable = a.security.acceptsPasskey(credential)
		state.Passkeys = append(state.Passkeys, item)
	}
	return state, rows.Err()
}

func (a *app) getAccount(w http.ResponseWriter, r *http.Request, p principal, _ authentication) error {
	state, err := a.account(r.Context(), a.db, p)
	if err == nil {
		send(w, 200, state)
	}
	return err
}

func (a *app) secondMethods(ctx context.Context, tx *sql.Tx, userID string) ([]string, error) {
	var otp, passkey, recovery bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM account_totp WHERE user_id=?),
		EXISTS(SELECT 1 FROM account_passkeys WHERE user_id=?), EXISTS(SELECT 1 FROM account_recovery_codes WHERE user_id=?)`,
		userID, userID, userID).Scan(&otp, &passkey, &recovery)
	if err != nil {
		return nil, err
	}
	methods := []string{}
	if otp {
		methods = append(methods, "totp")
	}
	if passkey && a.security.passkey != nil {
		account, err := a.loadPasskeyUser(ctx, tx, userID)
		if err != nil {
			return nil, err
		}
		if len(account.credentials) > 0 {
			methods = append(methods, "passkey")
		}
	}
	if recovery {
		methods = append(methods, "recovery")
	}
	return methods, nil
}

func (a *app) verifyCode(ctx context.Context, tx *sql.Tx, userID, method, input string) error {
	value := strings.TrimSpace(input)
	if method == "recovery" {
		value = strings.ToLower(strings.ReplaceAll(value, "-", ""))
		if len(value) != 32 {
			return invalidVerification
		}
		return verifiedRow(tx.ExecContext(ctx, "DELETE FROM account_recovery_codes WHERE user_id=? AND code_hash=?", userID, tokenDigest(value)))
	}
	if method != "totp" || len(value) != 6 {
		return invalidVerification
	}
	var encrypted []byte
	var last int64
	err := tx.QueryRowContext(ctx, "SELECT secret,last_step FROM account_totp WHERE user_id=?", userID).Scan(&encrypted, &last)
	if errors.Is(err, sql.ErrNoRows) {
		return invalidVerification
	}
	if err != nil {
		return err
	}
	secret, err := a.security.decrypt(userID, encrypted)
	if err != nil {
		return err
	}
	step := totpStep(value, secret, last)
	if step == 0 {
		return invalidVerification
	}
	return verifiedRow(tx.ExecContext(ctx, "UPDATE account_totp SET last_step=? WHERE user_id=? AND last_step<?", step, userID, step))
}

func totpStep(code, secret string, last int64) int64 {
	step := time.Now().Unix() / 30
	for _, t := range []int64{step, step - 1, step + 1} {
		if t <= last {
			continue
		}
		ok, err := totp.ValidateCustom(code, secret, time.Unix(t*30, 0), totp.ValidateOpts{Period: 30, Digits: otp.DigitsSix})
		if err == nil && ok {
			return t
		}
	}
	return 0
}

func verifiedRow(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return invalidVerification
	}
	return nil
}

func (a *app) acquirePasswordSlot(w http.ResponseWriter) error {
	select {
	case a.loginSlots <- struct{}{}:
		return nil
	default:
		w.Header().Set("Retry-After", "2")
		return problem{429, "login_busy", "验证请求过多，请稍后再试"}
	}
}

func (a *app) authRate(w http.ResponseWriter, r *http.Request, alias string) error {
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	if wait := a.limitLogin(ip, "verify:"+alias); wait > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(wait))
		return problem{429, "verification_limited", "验证尝试次数过多，请稍后再试"}
	}
	return nil
}

func (a *app) secondStep(w http.ResponseWriter, r *http.Request) error {
	var input struct{ Attempt, Method, Code, Client string }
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
	attempt, err := readAuthRequest(ctx, tx, input.Attempt, "second")
	if err != nil {
		return err
	}
	if attempt.client != input.Client {
		return forbidden
	}
	if err := a.authRate(w, r, attempt.userID); err != nil {
		return err
	}
	if err := a.verifyCode(ctx, tx, attempt.userID, input.Method, input.Code); err != nil {
		return err
	}
	if err := consumeAuthRequest(ctx, tx, input.Attempt); err != nil {
		return err
	}
	return a.finishLogin(w, r, tx, attempt.userID, attempt.client, "session.login."+input.Method)
}

func recent(ctx context.Context, tx *sql.Tx, auth authentication, userID string) error {
	var verified int64
	err := tx.QueryRowContext(ctx, "SELECT verified_at FROM sessions WHERE token_hash=? AND user_id=? AND client=? AND expires_at>?",
		auth.token, userID, auth.client(), time.Now().Unix()).Scan(&verified)
	if errors.Is(err, sql.ErrNoRows) {
		return unauthorized
	}
	if err != nil {
		return err
	}
	if verified < time.Now().Add(-verificationLife).Unix() {
		return recentVerification
	}
	return nil
}

func (a *app) verifyAccount(w http.ResponseWriter, r *http.Request, p principal, auth authentication) error {
	var input struct{ Password, Method, Code string }
	if err := read(w, r, &input); err != nil {
		return err
	}
	if len(input.Password) > 128 || input.Password == "" {
		return invalidVerification
	}
	if err := a.authRate(w, r, p.User.ID); err != nil {
		return err
	}
	ctx := r.Context()
	var encoded string
	if err := a.db.QueryRowContext(ctx, "SELECT password FROM users WHERE id=?", p.User.ID).Scan(&encoded); err != nil {
		return err
	}
	if err := a.acquirePasswordSlot(w); err != nil {
		return err
	}
	validPassword := checkPassword(input.Password, encoded)
	<-a.loginSlots
	if !validPassword {
		return invalidVerification
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := actor(ctx, tx, auth); err != nil {
		return err
	}
	var required bool
	if err := tx.QueryRowContext(ctx, "SELECT mfa_required FROM users WHERE id=? AND password=?", p.User.ID, encoded).Scan(&required); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return invalidVerification
		}
		return err
	}
	if required {
		if err := a.verifyCode(ctx, tx, p.User.ID, input.Method, input.Code); err != nil {
			return err
		}
	}
	return markVerified(w, r, tx, p, auth)
}

func markVerified(w http.ResponseWriter, r *http.Request, tx *sql.Tx, p principal, auth authentication) error {
	ctx := r.Context()
	if _, err := tx.ExecContext(ctx, "UPDATE sessions SET verified_at=? WHERE token_hash=?", time.Now().Unix(), auth.token); err != nil {
		return err
	}
	if err := audit(ctx, tx, p.OrgID, p.User.ID, "account.verify", p.User.ID, requestID(r), "success"); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}

func (a *app) updateAccount(w http.ResponseWriter, r *http.Request, p principal, auth authentication) error {
	var input struct{ Name, Username, Password string }
	if err := read(w, r, &input); err != nil {
		return err
	}
	input.Name = strings.TrimSpace(input.Name)
	input.Username = strings.ToLower(strings.TrimSpace(input.Username))
	if !textValid(input.Name, 240) || !usernamePattern.MatchString(input.Username) {
		return invalid("请输入有效的用户和显示名称")
	}
	encoded := ""
	if input.Password != "" {
		if !accountPasswordValid(input.Password) {
			return invalid("密码长度须为 12–128 字节")
		}
		if err := a.authRate(w, r, p.User.ID); err != nil {
			return err
		}
		if err := a.acquirePasswordSlot(w); err != nil {
			return err
		}
		encoded = encodePassword(input.Password)
		<-a.loginSlots
	}
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	p, err = actor(ctx, tx, auth)
	if err != nil {
		return err
	}
	if r.Header.Get("If-Match") != versionTag(p.User.Version) {
		return problem{412, "version_conflict", "账户资料已修改，请重新加载"}
	}
	sensitive := input.Username != p.User.Username || encoded != ""
	if sensitive {
		if err := recent(ctx, tx, auth, p.User.ID); err != nil {
			return err
		}
		var taken bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM users WHERE username=? AND id<>?)", input.Username, p.User.ID).Scan(&taken); err != nil {
			return err
		}
		if taken {
			return conflict("username_taken", "用户已存在")
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE users SET name=?,username=?,password=COALESCE(NULLIF(?,''),password),
		version=version+1,security_version=security_version+? WHERE id=?`, input.Name, input.Username, encoded, sensitive, p.User.ID); err != nil {
		return err
	}
	if sensitive {
		if err := revokeOtherSessions(ctx, tx, p.User.ID, auth); err != nil {
			return err
		}
	}
	if err := audit(ctx, tx, p.OrgID, p.User.ID, "account.update", p.User.ID, requestID(r), "success"); err != nil {
		return err
	}
	next, err := actor(ctx, tx, auth)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	send(w, 200, next)
	return nil
}

func revokeOtherSessions(ctx context.Context, tx *sql.Tx, userID string, auth authentication) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM device_sessions WHERE user_id=? AND
		id IS NOT (SELECT device_id FROM sessions WHERE token_hash=?)`, userID, auth.token); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE device_sessions SET security_version=(SELECT security_version FROM users WHERE id=?)
		WHERE id=(SELECT device_id FROM sessions WHERE token_hash=?)`, userID, auth.token); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE user_id=? AND token_hash<>?", userID, auth.token)
	return err
}

func (a *app) totpSetup(w http.ResponseWriter, r *http.Request, p principal, auth authentication) error {
	var input struct{ Attempt, Code string }
	if err := read(w, r, &input); err != nil {
		return err
	}
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := recent(ctx, tx, auth, p.User.ID); err != nil {
		return err
	}
	if input.Attempt == "" {
		var epoch int
		if err := tx.QueryRowContext(ctx, "SELECT security_version FROM users WHERE id=?", p.User.ID).Scan(&epoch); err != nil {
			return err
		}
		key, err := totp.Generate(totp.GenerateOpts{Issuer: "SwiftERP " + p.OrgName, AccountName: p.User.Username, SecretSize: 20})
		if err != nil {
			return err
		}
		encrypted := a.security.encrypt(p.User.ID, key.Secret())
		token, err := saveAuthRequest(ctx, tx, authRequest{purpose: "totp", userID: p.User.ID, epoch: epoch, client: auth.client(), session: auth.token}, encrypted)
		if err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		send(w, 200, map[string]string{"attempt": token, "secret": key.Secret(), "uri": key.URL()})
		return nil
	}
	attempt, err := readAuthRequest(ctx, tx, input.Attempt, "totp")
	if err != nil {
		return err
	}
	if attempt.session != auth.token {
		return forbidden
	}
	if err := a.authRate(w, r, p.User.ID); err != nil {
		return err
	}
	var encrypted []byte
	if err := json.Unmarshal(attempt.data, &encrypted); err != nil {
		return err
	}
	secret, err := a.security.decrypt(p.User.ID, encrypted)
	if err != nil {
		return err
	}
	step := totpStep(input.Code, secret, 0)
	if step == 0 {
		return invalidVerification
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO account_totp VALUES(?,?,?) ON CONFLICT(user_id)
		DO UPDATE SET secret=excluded.secret,last_step=excluded.last_step`, p.User.ID, encrypted, step); err != nil {
		return err
	}
	if err := consumeAuthRequest(ctx, tx, input.Attempt); err != nil {
		return err
	}
	if err := invalidateAccountSecurity(ctx, tx, p.User.ID, auth); err != nil {
		return err
	}
	if err := audit(ctx, tx, p.OrgID, p.User.ID, "account.totp.bind", p.User.ID, requestID(r), "success"); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}

func invalidateAccountSecurity(ctx context.Context, tx *sql.Tx, userID string, auth authentication) error {
	if _, err := tx.ExecContext(ctx, "UPDATE users SET security_version=security_version+1 WHERE id=?", userID); err != nil {
		return err
	}
	return revokeOtherSessions(ctx, tx, userID, auth)
}

func (a *app) updateSecurity(w http.ResponseWriter, r *http.Request, p principal, auth authentication) error {
	var input struct {
		Action, ID, Label string
		Enabled           bool
	}
	if err := read(w, r, &input); err != nil {
		return err
	}
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := recent(ctx, tx, auth, p.User.ID); err != nil {
		return err
	}
	state, err := a.account(ctx, tx, p)
	if err != nil {
		return err
	}
	var recovery []string
	switch input.Action {
	case "mfa":
		if input.Enabled != state.MFA {
			if _, err := tx.ExecContext(ctx, "UPDATE users SET mfa_required=? WHERE id=?", input.Enabled, p.User.ID); err != nil {
				return err
			}
			if input.Enabled {
				recovery, err = newRecoveryCodes(ctx, tx, p.User.ID)
				if err != nil {
					return err
				}
			} else if _, err := tx.ExecContext(ctx, "DELETE FROM account_recovery_codes WHERE user_id=?", p.User.ID); err != nil {
				return err
			}
		}
	case "recovery":
		if !state.MFA {
			return invalid("请先开启两步验证")
		}
		recovery, err = newRecoveryCodes(ctx, tx, p.User.ID)
		if err != nil {
			return err
		}
	case "totp.remove":
		if _, err := tx.ExecContext(ctx, "DELETE FROM account_totp WHERE user_id=?", p.User.ID); err != nil {
			return err
		}
	case "passkey.remove":
		if err := verifiedRow(tx.ExecContext(ctx, "DELETE FROM account_passkeys WHERE user_id=? AND credential_id=?", p.User.ID, input.ID)); err != nil {
			return err
		}
	case "passkey.rename":
		input.Label = strings.TrimSpace(input.Label)
		if !textValid(input.Label, 120) {
			return invalid("请输入 Passkey 名称")
		}
		if err := verifiedRow(tx.ExecContext(ctx, "UPDATE account_passkeys SET label=? WHERE user_id=? AND credential_id=?", input.Label, p.User.ID, input.ID)); err != nil {
			return err
		}
	default:
		return badRequest
	}
	if (state.MFA && input.Action != "mfa") || (input.Action == "mfa" && input.Enabled) {
		methods, err := a.secondMethods(ctx, tx, p.User.ID)
		if err != nil {
			return err
		}
		hasFactor := false
		for _, method := range methods {
			hasFactor = hasFactor || method == "totp" || method == "passkey"
		}
		if !hasFactor {
			return conflict("factor_required", "请保留至少一种可用的验证方式")
		}
	}
	if input.Action != "passkey.rename" {
		if err := invalidateAccountSecurity(ctx, tx, p.User.ID, auth); err != nil {
			return err
		}
	}
	if err := audit(ctx, tx, p.OrgID, p.User.ID, "account."+input.Action, p.User.ID, requestID(r), "success"); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	send(w, 200, map[string]any{"recoveryCodes": recovery})
	return nil
}

func newRecoveryCodes(ctx context.Context, tx *sql.Tx, userID string) ([]string, error) {
	if _, err := tx.ExecContext(ctx, "DELETE FROM account_recovery_codes WHERE user_id=?", userID); err != nil {
		return nil, err
	}
	codes := make([]string, 8)
	for i := range codes {
		raw := id()
		if _, err := tx.ExecContext(ctx, "INSERT INTO account_recovery_codes VALUES(?,?)", userID, tokenDigest(raw)); err != nil {
			return nil, err
		}
		codes[i] = raw[:8] + "-" + raw[8:16] + "-" + raw[16:24] + "-" + raw[24:]
	}
	return codes, nil
}

func accountCipher(key []byte) cipher.AEAD {
	if len(key) == 0 {
		key = make([]byte, 32)
		rand.Read(key)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		panic(err)
	}
	value, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		panic(err)
	}
	return value
}

func (s accountSecurity) encrypt(user, secret string) []byte {
	return s.cipher.Seal(nil, nil, []byte(secret), []byte(user))
}

func (s accountSecurity) decrypt(user string, encrypted []byte) (string, error) {
	result, err := s.cipher.Open(nil, nil, encrypted, []byte(user))
	return string(result), err
}
