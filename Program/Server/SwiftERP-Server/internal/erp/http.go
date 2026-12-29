package erp

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime"
	"net"
	"net/http"
	"path"
	"regexp"
	"strconv"
	"strings"
	"swifterp/internal/release"
	"sync"
	"time"
)

type problem struct {
	status        int
	code, message string
}

func (p problem) Error() string { return p.message }

var (
	badRequest   = problem{400, "invalid_request", "请求格式无效"}
	unauthorized = problem{401, "unauthenticated", "请登录后继续"}
	forbidden    = problem{403, "forbidden", "当前账号没有此操作权限"}
	notFound     = problem{404, "not_found", "未找到对应记录"}
)

func invalid(message string) problem        { return problem{422, "validation_failed", message} }
func conflict(code, message string) problem { return problem{409, code, message} }

type app struct {
	db            *sql.DB
	origin        string
	secure        bool
	dummyPassword string
	loginLimit    sync.Mutex
	attempts      map[string]attempt
	loginSlots    chan struct{}
	security      accountSecurity
}

type attempt struct {
	count int
	until time.Time
}

type requestIDKey struct{}

func requestID(r *http.Request) string { return r.Context().Value(requestIDKey{}).(string) }

func NewHandler(db *sql.DB, origin string, secure bool, options ServerOptions) http.Handler {
	a := &app{db: db, origin: origin, secure: secure, dummyPassword: encodePassword(randomToken()),
		attempts: make(map[string]attempt), loginSlots: make(chan struct{}, 4)}
	a.security = newAccountSecurity(origin, secure, options)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/health", a.handle(func(w http.ResponseWriter, r *http.Request) error {
		instance, _, err := syncIdentity(r.Context(), db)
		if err != nil {
			return err
		}
		send(w, 200, map[string]any{"service": "SwiftERP", "apiVersion": 1, "version": release.Version, "schema": schemaVersion, "instanceId": instance, "syncVersion": syncVersion})
		return nil
	}))
	mux.HandleFunc("POST /api/v1/session", a.handle(a.login))
	mux.HandleFunc("GET /api/v1/session", a.require("", a.currentSession))
	mux.HandleFunc("DELETE /api/v1/session", a.require("", a.logout))
	a.accountRoutes(mux, options)
	a.deviceRoutes(mux)
	mux.HandleFunc("GET /api/v1/sync", a.require("", a.syncFeed))
	mux.HandleFunc("GET /api/v1/warehouses", a.require("", a.warehouses))
	mux.HandleFunc("POST /api/v1/warehouses", a.require("admin", a.saveWarehouse))
	mux.HandleFunc("PUT /api/v1/warehouses/{id}", a.require("admin", a.saveWarehouse))
	mux.HandleFunc("GET /api/v1/products/{id}", a.require("", a.productDetails))
	mux.HandleFunc("GET /api/v1/products", a.require("", a.products))
	mux.HandleFunc("POST /api/v1/products", a.require("admin", a.saveProduct))
	mux.HandleFunc("PUT /api/v1/products/{id}", a.require("admin", a.saveProduct))
	mux.HandleFunc("GET /api/v1/suppliers", a.require("", a.suppliers))
	mux.HandleFunc("POST /api/v1/suppliers", a.require("admin", a.saveSupplier))
	mux.HandleFunc("PUT /api/v1/suppliers/{id}", a.require("admin", a.saveSupplier))
	mux.HandleFunc("GET /api/v1/suppliers/{id}/receiving-accounts", a.require("admin", a.receivingAccounts))
	mux.HandleFunc("POST /api/v1/finance/settlements", a.require("admin", a.postSettlement))
	mux.HandleFunc("GET /api/v1/finance", a.require("", a.finance))
	mux.HandleFunc("GET /api/v1/finance/movements", a.require("", a.financialMovements))
	mux.HandleFunc("GET /api/v1/finance/payments", a.require("", a.financialPayments))
	mux.HandleFunc("GET /api/v1/finance/receipt-statement", a.require("", a.receiptStatement))
	mux.HandleFunc("GET /api/v1/documents/{id}/print", a.require("", a.printDocument))
	mux.HandleFunc("GET /api/v1/documents/{id}/payments", a.require("", a.payments))
	mux.HandleFunc("POST /api/v1/documents/{id}/payments", a.require("admin", a.postPayment))
	mux.HandleFunc("POST /api/v1/documents/{id}/payments/{payment}/reverse", a.require("admin", a.reversePayment))
	mux.HandleFunc("GET /api/v1/clock", a.require("", a.clock))
	mux.HandleFunc("GET /api/v1/summary", a.require("", a.summary))
	mux.HandleFunc("GET /api/v1/inventory", a.require("", a.inventory))
	mux.HandleFunc("GET /api/v1/documents", a.require("", a.documents))
	mux.HandleFunc("GET /api/v1/documents/{id}", a.require("", a.document))
	mux.HandleFunc("PUT /api/v1/documents/{id}", a.require("write", a.amendDocument))
	mux.HandleFunc("POST /api/v1/documents", a.require("write", a.postDocument))
	mux.HandleFunc("POST /api/v1/documents/{id}/reverse", a.require("write", a.reverseDocument))
	mux.HandleFunc("GET /api/v1/users", a.require("web-admin", a.users))
	mux.HandleFunc("POST /api/v1/users", a.require("web-admin", a.createUser))
	mux.HandleFunc("PUT /api/v1/users/{id}", a.require("web-admin", a.updateUser))
	mux.HandleFunc("GET /api/v1/audit", a.require("web-admin", a.audits))
	a.serverRoutes(mux, options)
	mux.HandleFunc("/api", a.handle(missing))
	mux.HandleFunc("/api/", a.handle(missing))
	mux.HandleFunc("/", staticWeb(options.Web))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rid := id()
		w.Header().Set("X-Request-Id", rid)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
		if secure {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000")
		}
		mux.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), requestIDKey{}, rid)))
	})
}

func missing(http.ResponseWriter, *http.Request) error { return notFound }

func (a *app) handle(next func(http.ResponseWriter, *http.Request) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		err := next(w, r)
		if err == nil {
			return
		}
		var p problem
		if !errors.As(err, &p) {
			log.Printf("request %s %s: %v", requestID(r), r.Method, err)
			p = problem{500, "internal_error", "服务暂时无法完成请求"}
		}
		send(w, p.status, map[string]string{"code": p.code, "message": p.message, "requestId": requestID(r)})
	}
}

func send(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(body)
}

func read(w http.ResponseWriter, r *http.Request, value any) error {
	kind, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || kind != "application/json" {
		return problem{415, "unsupported_content_type", "请求须使用 JSON"}
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024*1024))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		return badRequest
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return badRequest
	}
	return nil
}

func staticWeb(root fs.FS) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "Method Not Allowed", 405)
			return
		}
		if root == nil {
			http.NotFound(w, r)
			return
		}
		requested := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if requested == "assets" || strings.HasPrefix(requested, "assets/") || path.Ext(requested) != "" {
			if info, err := fs.Stat(root, requested); err != nil || !info.Mode().IsRegular() {
				http.NotFound(w, r)
				return
			}
			if strings.HasPrefix(requested, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
		} else {
			requested = "index.html"
		}
		if requested == "index.html" {
			w.Header().Set("Cache-Control", "no-cache")
		}
		http.ServeFileFS(w, r, root, requested)
	}
}

type user struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	Name        string `json:"name"`
	Role        string `json:"role"`
	WarehouseID string `json:"warehouseId"`
	Active      bool   `json:"active"`
	Version     int    `json:"version"`
}

type principal struct {
	User     user   `json:"user"`
	OrgID    string `json:"organizationId"`
	OrgName  string `json:"organizationName"`
	Timezone string `json:"timezone"`
}

type authentication struct {
	token   string
	browser bool
}

func randomToken() string { return id() + id() }

func (a *app) browserRequest(r *http.Request) bool {
	return r.Header.Get("Origin") == a.origin && r.Header.Get("Sec-Fetch-Site") != "cross-site"
}

func (a *app) credential(r *http.Request) (authentication, error) {
	if value := r.Header.Get("Authorization"); value != "" {
		token, ok := strings.CutPrefix(value, "Bearer ")
		if !ok || len(token) != 64 {
			return authentication{}, unauthorized
		}
		return authentication{token: tokenDigest(token)}, nil
	}
	name := "swifterp_session"
	if a.secure {
		name = "__Host-" + name
	}
	cookie, err := r.Cookie(name)
	if err != nil || len(cookie.Value) != 64 {
		return authentication{}, unauthorized
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead && !a.browserRequest(r) {
		return authentication{}, forbidden
	}
	return authentication{token: tokenDigest(cookie.Value), browser: true}, nil
}

func actor(ctx context.Context, db database, auth authentication) (principal, error) {
	var p principal
	err := db.QueryRowContext(ctx, `SELECT u.id,u.username,u.name,u.role,COALESCE(u.warehouse_id,''),u.active,u.version,
		o.id,o.name,o.timezone FROM sessions s JOIN users u ON u.id=s.user_id JOIN organizations o ON o.id=u.org_id
		LEFT JOIN device_sessions d ON d.id=s.device_id
		CROSS JOIN session_policy policy
		WHERE s.token_hash=? AND s.client=? AND s.expires_at>? AND u.active=1
		AND (s.device_id IS NULL OR (d.security_version=u.security_version
		  AND s.issued_at+policy.access_minutes*60>unixepoch()
		  AND d.renewed_at+policy.idle_days*86400>unixepoch()))`, auth.token, auth.client(), time.Now().Unix()).Scan(
		&p.User.ID, &p.User.Username, &p.User.Name, &p.User.Role, &p.User.WarehouseID, &p.User.Active, &p.User.Version,
		&p.OrgID, &p.OrgName, &p.Timezone)
	if errors.Is(err, sql.ErrNoRows) {
		return p, unauthorized
	}
	return p, err
}

func permits(p principal, permission string) bool {
	return permission == "" || p.User.Role == "admin" || (permission == "write" && p.User.Role == "operator")
}

type authorizedHandler func(http.ResponseWriter, *http.Request, principal, authentication) error

func (a *app) require(permission string, handler authorizedHandler) http.HandlerFunc {
	return a.handle(func(w http.ResponseWriter, r *http.Request) error {
		auth, err := a.credential(r)
		if err != nil {
			return err
		}
		p, err := actor(r.Context(), a.db, auth)
		if err != nil {
			return err
		}
		if !permits(p, permission) || (permission == "web-admin" && !auth.browser) {
			return forbidden
		}
		return handler(w, r, p, auth)
	})
}

func (a *app) currentSession(w http.ResponseWriter, _ *http.Request, p principal, _ authentication) error {
	send(w, 200, p)
	return nil
}

func (a *app) setCookie(w http.ResponseWriter, value string, maxAge int) {
	name := "swifterp_session"
	if a.secure {
		name = "__Host-" + name
	}
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, HttpOnly: true, Secure: a.secure,
		Path: "/", SameSite: http.SameSiteStrictMode, MaxAge: maxAge})
}

func (a *app) limitLogin(ip, username string) int {
	a.loginLimit.Lock()
	defer a.loginLimit.Unlock()
	now := time.Now()
	if len(a.attempts) > 1024 {
		for key, entry := range a.attempts {
			if !entry.until.After(now) {
				delete(a.attempts, key)
			}
		}
		if len(a.attempts) > 8192 {
			return 60
		}
	}
	for _, rule := range []struct {
		key   string
		limit int
	}{{"ip:" + ip, 30}, {"account:" + username, 12}} {
		entry := a.attempts[rule.key]
		if !entry.until.After(now) {
			entry = attempt{until: now.Add(time.Minute)}
		}
		if entry.count >= rule.limit {
			return int(entry.until.Sub(now).Seconds()) + 1
		}
		entry.count++
		a.attempts[rule.key] = entry
	}
	return 0
}

func (a *app) login(w http.ResponseWriter, r *http.Request) error {
	var input struct{ Username, Password, Client string }
	if err := read(w, r, &input); err != nil {
		return err
	}
	if err := a.checkClient(r, input.Client); err != nil {
		return err
	}
	input.Username = strings.ToLower(strings.TrimSpace(input.Username))
	if !usernamePattern.MatchString(input.Username) || len(input.Password) > 128 || input.Password == "" {
		return invalid("请输入有效的用户和密码")
	}
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	if wait := a.limitLogin(ip, input.Username); wait > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(wait))
		return problem{429, "login_limited", "尝试次数过多，请稍后再试"}
	}
	if err := a.acquirePasswordSlot(w); err != nil {
		return err
	}
	defer func() { <-a.loginSlots }()
	var userID, org string
	encoded := a.dummyPassword
	active := false
	ctx := r.Context()
	err := a.db.QueryRowContext(ctx, "SELECT id,org_id,password,active FROM users WHERE username=?", input.Username).
		Scan(&userID, &org, &encoded, &active)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if !checkPassword(input.Password, encoded) || !active {
		if active || userID != "" {
			if err := audit(ctx, a.db, org, userID, "session.login", userID, requestID(r), "denied"); err != nil {
				return err
			}
		}
		return problem{401, "invalid_credentials", "用户或密码错误"}
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var required bool
	var epoch int
	err = tx.QueryRowContext(ctx, "SELECT mfa_required,security_version FROM users WHERE id=? AND active=1 AND password=?", userID, encoded).Scan(&required, &epoch)
	if errors.Is(err, sql.ErrNoRows) {
		return unauthorized
	}
	if err != nil {
		return err
	}
	if !required {
		return a.finishLogin(w, r, tx, userID, input.Client, "session.login")
	}
	token, err := saveAuthRequest(ctx, tx, authRequest{purpose: "second", userID: userID, epoch: epoch, client: input.Client}, nil)
	if err != nil {
		return err
	}
	methods, err := a.secondMethods(ctx, tx, userID)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	send(w, 202, map[string]any{"attempt": token, "methods": methods})
	return nil
}

func (a *app) logout(w http.ResponseWriter, r *http.Request, p principal, auth authentication) error {
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM device_sessions WHERE id=(SELECT device_id FROM sessions WHERE token_hash=?)", auth.token); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE token_hash=?", auth.token); err != nil {
		return err
	}
	if err := audit(ctx, tx, p.OrgID, p.User.ID, "session.logout", p.User.ID, requestID(r), "success"); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if auth.browser {
		a.setCookie(w, "", -1)
	}
	w.WriteHeader(204)
	return nil
}

var keyPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{12,100}$`)

type writeResult struct {
	ID      string `json:"id"`
	Number  string `json:"number,omitempty"`
	Version int    `json:"version,omitempty"`
}

type mutate func(context.Context, *sql.Tx, principal) (writeResult, error)

func (a *app) write(w http.ResponseWriter, r *http.Request, auth authentication, permission, operation string,
	value any, status int, apply mutate) error {
	key := r.Header.Get("Idempotency-Key")
	if !keyPattern.MatchString(key) {
		return problem{400, "idempotency_key_required", "缺少有效的 Idempotency-Key"}
	}
	payload, err := json.Marshal(value)
	if err != nil {
		return err
	}
	digest := tokenDigest(string(payload))
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	p, err := actor(ctx, tx, auth)
	if err != nil {
		return err
	}
	if !permits(p, permission) {
		return forbidden
	}
	var savedDigest, savedResult string
	err = tx.QueryRowContext(ctx, `SELECT digest,result FROM idempotency_keys WHERE org_id=? AND actor_id=? AND operation=? AND key=?`,
		p.OrgID, p.User.ID, operation, key).Scan(&savedDigest, &savedResult)
	switch {
	case err == nil:
		if savedDigest != digest {
			return conflict("idempotency_conflict", "此请求编号已用于不同的操作内容")
		}
		var result writeResult
		if err := json.Unmarshal([]byte(savedResult), &result); err != nil {
			return err
		}
		if strings.HasPrefix(operation, "inventory.") {
			if _, err := documentByID(ctx, tx, p, result.ID); err != nil {
				return err
			}
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		sendWrite(w, status, result)
		return nil
	case !errors.Is(err, sql.ErrNoRows):
		return err
	}
	result, err := apply(ctx, tx, p)
	if err != nil {
		return err
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO idempotency_keys VALUES(?,?,?,?,?,?)",
		p.OrgID, p.User.ID, operation, key, digest, string(encoded)); err != nil {
		return err
	}
	if err := recordSyncCommit(ctx, tx, p.OrgID); err != nil {
		return err
	}
	if err := audit(ctx, tx, p.OrgID, p.User.ID, strings.SplitN(operation, "/", 2)[0], result.ID, requestID(r), "success"); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	sendWrite(w, status, result)
	return nil
}

func versionTag(version int) string { return fmt.Sprintf(`"%d"`, version) }

func sendWrite(w http.ResponseWriter, status int, result writeResult) {
	if result.Version > 0 {
		w.Header().Set("ETag", versionTag(result.Version))
	}
	send(w, status, result)
}
