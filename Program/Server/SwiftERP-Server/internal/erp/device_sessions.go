package erp

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"net/http"
	"regexp"
	"time"
)

const deviceSessionHeader = "X-SwiftERP-Device-Session"

var tokenPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

type sessionPolicy struct {
	AccessMinutes int `json:"accessMinutes"`
	IdleDays      int `json:"idleDays"`
	OfflineHours  int `json:"offlineHours"`
	Version       int `json:"version"`
}

func readSessionPolicy(ctx context.Context, db database) (sessionPolicy, error) {
	var policy sessionPolicy
	err := db.QueryRowContext(ctx, "SELECT access_minutes,idle_days,offline_hours,version FROM session_policy WHERE singleton=1").
		Scan(&policy.AccessMinutes, &policy.IdleDays, &policy.OfflineHours, &policy.Version)
	return policy, err
}

func (policy sessionPolicy) idle() time.Duration {
	return time.Duration(policy.IdleDays) * 24 * time.Hour
}

type deviceReply struct {
	principal
	Token        string `json:"token"`
	RefreshToken string `json:"refreshToken,omitempty"`
	DeviceID     string `json:"deviceId"`
	InstanceID   string `json:"instanceId"`
	AccessUntil  int64  `json:"accessUntil"`
	OfflineUntil int64  `json:"offlineUntil"`
	ServerTime   int64  `json:"serverTime"`
}

func issueDeviceAccess(ctx context.Context, tx *sql.Tx, policy sessionPolicy, device, user string, verified int64, now time.Time) (deviceReply, error) {
	reply := deviceReply{
		Token: randomToken(), DeviceID: device, ServerTime: now.Unix(),
		AccessUntil:  now.Add(time.Duration(policy.AccessMinutes) * time.Minute).Unix(),
		OfflineUntil: now.Add(min(policy.idle(), time.Duration(policy.OfflineHours)*time.Hour)).Unix(),
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE device_id=?", device); err != nil {
		return deviceReply{}, err
	}
	auth := authentication{token: tokenDigest(reply.Token)}
	if _, err := tx.ExecContext(ctx, `INSERT INTO sessions(token_hash,user_id,expires_at,client,verified_at,device_id,issued_at)
		VALUES(?,?,?,'app',?,?,?)`, auth.token, user, reply.AccessUntil, verified, device, now.Unix()); err != nil {
		return deviceReply{}, err
	}
	var err error
	reply.InstanceID, _, err = syncIdentity(ctx, tx)
	if err == nil {
		reply.principal, err = actor(ctx, tx, auth)
	}
	return reply, err
}

func (a *app) startDeviceSession(w http.ResponseWriter, r *http.Request, tx *sql.Tx, userID, action string) error {
	ctx, now := r.Context(), time.Now()
	policy, err := readSessionPolicy(ctx, tx)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM device_sessions WHERE renewed_at<=? OR EXISTS(
		SELECT 1 FROM users u WHERE u.id=device_sessions.user_id AND u.security_version<>device_sessions.security_version)`,
		now.Add(-policy.idle()).Unix()); err != nil {
		return err
	}
	device, refresh := id(), randomToken()
	if _, err := tx.ExecContext(ctx, `INSERT INTO device_sessions(id,user_id,security_version,verified_at,renewed_at,refresh_hash)
		SELECT ?,id,security_version,?,?,? FROM users WHERE id=?`, device, now.Unix(), now.Unix(), tokenDigest(refresh), userID); err != nil {
		return err
	}
	reply, err := issueDeviceAccess(ctx, tx, policy, device, userID, now.Unix(), now)
	if err != nil {
		return err
	}
	reply.RefreshToken = refresh
	if err := audit(ctx, tx, reply.OrgID, userID, action, device, requestID(r), "success"); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	send(w, http.StatusOK, reply)
	return nil
}

func (a *app) renewDeviceSession(w http.ResponseWriter, r *http.Request) error {
	if err := a.checkClient(r, "app"); err != nil {
		return err
	}
	var input struct {
		DeviceID, RefreshToken, NextRefreshToken string
	}
	if err := read(w, r, &input); err != nil {
		return err
	}
	if !validID(input.DeviceID) || !tokenPattern.MatchString(input.RefreshToken) ||
		!tokenPattern.MatchString(input.NextRefreshToken) || input.RefreshToken == input.NextRefreshToken {
		return unauthorized
	}
	ctx, now := r.Context(), time.Now()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	policy, err := readSessionPolicy(ctx, tx)
	if err != nil {
		return err
	}
	var user, current, previous string
	var verified, renewed int64
	err = tx.QueryRowContext(ctx, `SELECT d.user_id,d.refresh_hash,d.previous_hash,d.verified_at,d.renewed_at
		FROM device_sessions d JOIN users u ON u.id=d.user_id
		WHERE d.id=? AND u.active=1 AND u.security_version=d.security_version`, input.DeviceID).
		Scan(&user, &current, &previous, &verified, &renewed)
	if errors.Is(err, sql.ErrNoRows) {
		return unauthorized
	}
	if err != nil {
		return err
	}
	proof, next := tokenDigest(input.RefreshToken), tokenDigest(input.NextRefreshToken)
	switch {
	case renewed <= now.Add(-policy.idle()).Unix():
		return unauthorized
	case subtle.ConstantTimeCompare([]byte(proof), []byte(current)) == 1:
		if subtle.ConstantTimeCompare([]byte(next), []byte(previous)) == 1 {
			return unauthorized
		}
		if _, err := tx.ExecContext(ctx, `UPDATE device_sessions SET refresh_hash=?,previous_hash=?,renewed_at=? WHERE id=?`,
			next, current, now.Unix(), input.DeviceID); err != nil {
			return err
		}
	case subtle.ConstantTimeCompare([]byte(proof), []byte(previous)) == 1:
		// A client persists both secrets before sending and can replay this exact rotation after a lost response.
		if subtle.ConstantTimeCompare([]byte(next), []byte(current)) != 1 {
			if _, err := tx.ExecContext(ctx, "DELETE FROM device_sessions WHERE id=?", input.DeviceID); err != nil {
				return err
			}
			if err := tx.Commit(); err != nil {
				return err
			}
			return unauthorized
		}
	default:
		return unauthorized
	}
	reply, err := issueDeviceAccess(ctx, tx, policy, input.DeviceID, user, verified, now)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	send(w, http.StatusOK, reply)
	return nil
}

func (a *app) deviceRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/session/refresh", a.handle(a.renewDeviceSession))
	mux.HandleFunc("GET /api/v1/server/session-policy", a.require("web-admin", func(w http.ResponseWriter, r *http.Request, _ principal, _ authentication) error {
		policy, err := readSessionPolicy(r.Context(), a.db)
		if err == nil {
			sendSessionPolicy(w, policy)
		}
		return err
	}))
	mux.HandleFunc("PUT /api/v1/server/session-policy", a.require("web-admin", a.saveSessionPolicy))
}

func sendSessionPolicy(w http.ResponseWriter, policy sessionPolicy) {
	w.Header().Set("ETag", versionTag(policy.Version))
	send(w, http.StatusOK, policy)
}

func (a *app) saveSessionPolicy(w http.ResponseWriter, r *http.Request, _ principal, auth authentication) error {
	var policy sessionPolicy
	if err := read(w, r, &policy); err != nil {
		return err
	}
	if policy.AccessMinutes < 1 || policy.AccessMinutes > 720 || policy.IdleDays < 1 || policy.IdleDays > 365 ||
		policy.OfflineHours < 1 || policy.OfflineHours > policy.IdleDays*24 {
		return invalid("访问凭据须为 1 至 720 分钟，闲置期为 1 至 365 天，离线期限须在闲置期内")
	}
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	actor, err := actor(ctx, tx, auth)
	if err != nil {
		return err
	}
	if actor.User.Role != "admin" {
		return forbidden
	}
	current, err := readSessionPolicy(ctx, tx)
	if err != nil {
		return err
	}
	if r.Header.Get("If-Match") != versionTag(current.Version) {
		return problem{412, "version_mismatch", "配置已更新，请重新读取后再保存"}
	}
	policy.Version = current.Version + 1
	if _, err := tx.ExecContext(ctx, `UPDATE session_policy SET access_minutes=?,idle_days=?,offline_hours=?,version=? WHERE singleton=1`,
		policy.AccessMinutes, policy.IdleDays, policy.OfflineHours, policy.Version); err != nil {
		return err
	}
	if err := audit(ctx, tx, actor.OrgID, actor.User.ID, "system.session_policy.update", "", requestID(r), "success"); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	sendSessionPolicy(w, policy)
	return nil
}
