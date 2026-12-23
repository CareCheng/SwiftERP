package erp

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	_ "time/tzdata"

	"golang.org/x/crypto/argon2"
	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schema string

func Open(path string) (*sql.DB, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return nil, err
	}
	if err := file.Close(); err != nil {
		return nil, err
	}
	dsn := url.URL{Scheme: "file", Path: filepath.ToSlash(path)}
	dsn.RawQuery = "_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=synchronous(FULL)&_txlock=immediate"
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := initializeSchema(db); err != nil {
		db.Close()
		return nil, err
	}
	if _, err := db.Exec("PRAGMA journal_mode=WAL"); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

const schemaVersion = 6

func initializeSchema(db *sql.DB) error {
	ctx := context.Background()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var version int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version == schemaVersion {
		return tx.Commit()
	}
	var objects int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema WHERE name NOT LIKE 'sqlite_%'").Scan(&objects); err != nil {
		return err
	}
	if version != 0 || objects != 0 {
		return fmt.Errorf("数据库结构版本 %d 与当前版本 %d 不符，请使用新的开发数据库路径", version, schemaVersion)
	}
	if _, err := tx.ExecContext(ctx, schema); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version=%d", schemaVersion)); err != nil {
		return err
	}
	return tx.Commit()
}

var usernamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,63}$`)

const accountHashPrefix = "argon2id-v19-m65536-t3-p1"

func passwordHash(password string, salt []byte) []byte {
	return argon2.IDKey([]byte(password), salt, 3, 64*1024, 1, 32)
}

func encodePassword(password string) string {
	salt := make([]byte, 16)
	rand.Read(salt)
	return accountHashPrefix + "$" + hex.EncodeToString(salt) + "$" + hex.EncodeToString(passwordHash(password, salt))
}

func checkPassword(password, encoded string) bool {
	fields := strings.Split(encoded, "$")
	if len(fields) != 3 || fields[0] != accountHashPrefix {
		return false
	}
	salt, saltErr := hex.DecodeString(fields[1])
	expected, hashErr := hex.DecodeString(fields[2])
	if saltErr != nil || hashErr != nil || len(salt) != 16 || len(expected) != 32 {
		return false
	}
	return subtle.ConstantTimeCompare(passwordHash(password, salt), expected) == 1
}

func accountPasswordValid(password string) bool { return len(password) >= 12 && len(password) <= 128 }

func id() string {
	var value [16]byte
	rand.Read(value[:])
	return hex.EncodeToString(value[:])
}

func tokenDigest(value string) string {
	hash := sha256.Sum256([]byte(value))
	return hex.EncodeToString(hash[:])
}

func timestamp(now time.Time) string { return now.UTC().Format(time.RFC3339) }

var (
	errInitialized    = errors.New("数据库已经完成初始化")
	errBootstrapInput = errors.New("组织名称、账号格式或密码长度无效（密码 12–128 字节）")
)

func Initialized(ctx context.Context, db database) (bool, error) {
	var initialized bool
	err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM organizations)").Scan(&initialized)
	return initialized, err
}

func checkDatabase(ctx context.Context, path string) error {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	dsn := url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: "mode=ro"}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return err
	}
	defer db.Close()
	var version int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version != schemaVersion {
		return fmt.Errorf("数据库结构版本 %d 与当前版本 %d 不符", version, schemaVersion)
	}
	var tables int
	err = db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_schema WHERE type='table' AND name IN
		('organizations','users','stock_documents','stock_lines','inventory_lots','suppliers','supplier_payments','document_amendments','sku_daily_sequences')`).Scan(&tables)
	if err != nil {
		return err
	}
	if tables != 9 {
		return errors.New("SwiftERP 数据库表不完整")
	}
	return nil
}

func Bootstrap(ctx context.Context, db *sql.DB, company, timezone, username, password string) error {
	company = strings.TrimSpace(company)
	username = strings.ToLower(strings.TrimSpace(username))
	if company == "" || len(company) > 240 || !usernamePattern.MatchString(username) || !accountPasswordValid(password) {
		return errBootstrapInput
	}
	if _, err := time.LoadLocation(timezone); err != nil || timezone == "Local" {
		return errors.New("组织时区须为 IANA 时区")
	}
	password = encodePassword(password)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	initialized, err := Initialized(ctx, tx)
	if err != nil {
		return err
	}
	if initialized {
		return errInitialized
	}
	org, user := id(), id()
	if _, err := tx.ExecContext(ctx, "INSERT INTO organizations VALUES(?,?,?)", org, company, timezone); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO users(id,org_id,username,name,password,role) VALUES(?,?,?,?,?,'admin')",
		user, org, username, "系统管理员", password); err != nil {
		return err
	}
	if err := audit(ctx, tx, org, user, "system.bootstrap", user, id(), "success"); err != nil {
		return err
	}
	return tx.Commit()
}

type database interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func audit(ctx context.Context, db database, org, actor any, action, target, requestID, outcome string) error {
	_, err := db.ExecContext(ctx, "INSERT INTO audit_events VALUES(?,?,?,?,?,?,?,?)",
		orderedID(), org, actor, action, target, requestID, outcome, timestamp(time.Now()))
	return err
}

func RecoverAdministrator(ctx context.Context, db *sql.DB, username, password string) error {
	if !accountPasswordValid(password) {
		return errors.New("密码须为 12–128 字节")
	}
	username = strings.ToLower(strings.TrimSpace(username))
	encoded := encodePassword(password)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var user, org string
	if err := tx.QueryRowContext(ctx, "SELECT id,org_id FROM users WHERE username=? AND role='admin' AND active=1", username).Scan(&user, &org); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE users SET password=?,version=version+1 WHERE id=?", encoded, user); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE user_id=?", user); err != nil {
		return err
	}
	if err := audit(ctx, tx, org, user, "system.recover", user, id(), "success"); err != nil {
		return err
	}
	return tx.Commit()
}
