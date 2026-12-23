package erp

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type page[T any] struct {
	Items      []T    `json:"items"`
	NextCursor string `json:"nextCursor,omitempty"`
}

type rowScanner interface{ Scan(...any) error }

type listQuery struct {
	cursor    string
	pattern   string
	warehouse string
	limit     int
}

func listInput(r *http.Request, p principal) (listQuery, error) {
	input := listQuery{cursor: r.URL.Query().Get("after"), limit: 50, warehouse: r.URL.Query().Get("warehouseId")}
	if input.cursor == "" {
		input.cursor = "~"
	}
	if len(input.cursor) > 64 || len(input.warehouse) > 32 {
		return input, badRequest
	}
	if requested := r.URL.Query().Get("limit"); requested != "" {
		limit, err := strconv.Atoi(requested)
		if err != nil || limit < 1 || limit > 100 {
			return input, badRequest
		}
		input.limit = limit
	}
	search := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(search) > 240 {
		return input, badRequest
	}
	input.pattern = "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(search) + "%"
	if p.User.WarehouseID != "" {
		if input.warehouse != "" && input.warehouse != p.User.WarehouseID {
			return input, forbidden
		}
		input.warehouse = p.User.WarehouseID
	}
	return input, nil
}

func list[T any](ctx context.Context, tx *sql.Tx, input listQuery, query string,
	scan func(rowScanner) (T, string, error), args ...any) (page[T], error) {
	result := page[T]{Items: make([]T, 0)}
	rows, err := tx.QueryContext(ctx, query, append(args, input.cursor, input.pattern, input.limit+1)...)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	var last string
	for rows.Next() {
		row, id, err := scan(rows)
		if err != nil {
			return result, err
		}
		if len(result.Items) == input.limit {
			result.NextCursor = last
			break
		}
		result.Items = append(result.Items, row)
		last = id
	}
	return result, rows.Err()
}

func readPage[T any](a *app, w http.ResponseWriter, r *http.Request, auth authentication, permission string,
	query string, scan func(rowScanner) (T, string, error), args func(principal, listQuery) []any) error {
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
	input, err := listInput(r, p)
	if err != nil {
		return err
	}
	result, err := list(ctx, tx, input, query, scan, args(p, input)...)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	send(w, 200, result)
	return nil
}

func orgScope(p principal, _ listQuery) []any { return []any{p.OrgID} }
func warehouseScope(p principal, input listQuery) []any {
	return []any{p.OrgID, input.warehouse, input.warehouse}
}

func orderedID() string { return fmt.Sprintf("%019d%s", time.Now().UnixNano(), id()) }

type warehouse struct {
	ID      string `json:"id"`
	Code    string `json:"code"`
	Name    string `json:"name"`
	Address string `json:"address"`
	Version int    `json:"version"`
}

func (a *app) warehouses(w http.ResponseWriter, r *http.Request, _ principal, auth authentication) error {
	return readPage(a, w, r, auth, "", `SELECT id,code,name,address,version FROM warehouses
		WHERE org_id=? AND (?='' OR id=?) AND id<? AND (code||' '||name||' '||address) LIKE ? ESCAPE '\'
		ORDER BY id DESC LIMIT ?`, func(s rowScanner) (warehouse, string, error) {
		var row warehouse
		err := s.Scan(&row.ID, &row.Code, &row.Name, &row.Address, &row.Version)
		return row, row.ID, err
	}, warehouseScope)
}

func (a *app) saveWarehouse(w http.ResponseWriter, r *http.Request, _ principal, auth authentication) error {
	var input struct{ Name, Address string }
	if err := read(w, r, &input); err != nil {
		return err
	}
	input.Name, input.Address = strings.TrimSpace(input.Name), strings.TrimSpace(input.Address)
	if !textValid(input.Name, 240) || (input.Address != "" && !textValid(input.Address, 600)) {
		return invalid("请输入仓库名称或有效地址")
	}
	target, tag := r.PathValue("id"), r.Header.Get("If-Match")
	if r.Method == "POST" {
		return a.write(w, r, auth, "admin", "warehouse.create", input, 201, func(ctx context.Context, tx *sql.Tx, p principal) (writeResult, error) {
			result := writeResult{ID: id(), Version: 1}
			code, err := nextCatalogCode(ctx, tx, p, "warehouse")
			if err != nil {
				return result, err
			}
			result.Number = code
			_, err = tx.ExecContext(ctx, "INSERT INTO warehouses(id,org_id,code,name,address) VALUES(?,?,?,?,?)",
				result.ID, p.OrgID, code, input.Name, input.Address)
			if err != nil {
				return result, err
			}
			_, err = tx.ExecContext(ctx, "INSERT INTO locations VALUES(?,?,?,'DEFAULT')", id(), p.OrgID, result.ID)
			return result, err
		})
	}
	if !validID(target) {
		return notFound
	}
	if tag == "" {
		return problem{428, "version_required", "缺少仓库版本，请重新加载"}
	}
	return a.write(w, r, auth, "admin", "warehouse.update/"+target, struct {
		Fields any
		Tag    string
	}{input, tag}, 200, func(ctx context.Context, tx *sql.Tx, p principal) (writeResult, error) {
		var code string
		var version int
		err := tx.QueryRowContext(ctx, "SELECT code,version FROM warehouses WHERE id=? AND org_id=?", target, p.OrgID).Scan(&code, &version)
		if errors.Is(err, sql.ErrNoRows) {
			return writeResult{}, notFound
		}
		if err != nil {
			return writeResult{}, err
		}
		if tag != versionTag(version) {
			return writeResult{}, problem{412, "version_conflict", "仓库已被修改，请重新加载"}
		}
		_, err = tx.ExecContext(ctx, "UPDATE warehouses SET name=?,address=?,version=version+1 WHERE id=?", input.Name, input.Address, target)
		return writeResult{ID: target, Number: code, Version: version + 1}, err
	})
}

func textValid(value string, max int) bool {
	return value != "" && len(value) <= max && !strings.ContainsAny(value, "\x00\r\n")
}

func created(result sql.Result, err error, message string) error {
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return conflict("duplicate", message)
	}
	return nil
}

const userFields = "id,username,name,role,COALESCE(warehouse_id,''),active,version"

func scanUser(s rowScanner) (user, string, error) {
	var row user
	err := s.Scan(&row.ID, &row.Username, &row.Name, &row.Role, &row.WarehouseID, &row.Active, &row.Version)
	return row, row.ID, err
}

func (a *app) users(w http.ResponseWriter, r *http.Request, _ principal, auth authentication) error {
	return readPage(a, w, r, auth, "admin", "SELECT "+userFields+` FROM users WHERE org_id=? AND id<?
		AND (username||' '||name) LIKE ? ESCAPE '\' ORDER BY id DESC LIMIT ?`, scanUser, orgScope)
}

type userInput struct {
	Name        string
	Role        string
	WarehouseID string
	Password    string
	Active      *bool
}

func (i *userInput) validate() error {
	i.Name = strings.TrimSpace(i.Name)
	if !textValid(i.Name, 240) || (i.Role != "admin" && i.Role != "operator" && i.Role != "viewer") {
		return invalid("请输入显示名称并选择有效角色")
	}
	if (i.Role == "admin" && i.WarehouseID != "") || (i.WarehouseID != "" && !validID(i.WarehouseID)) {
		return invalid("仓库范围无效")
	}
	if i.Password != "" && !accountPasswordValid(i.Password) {
		return invalid("密码长度须为 12–128 字节")
	}
	return nil
}

func (i userInput) credentialFields(key string) (userInput, string) {
	if i.Password == "" {
		return i, ""
	}
	encoded := encodePassword(i.Password)
	salt := sha256.Sum256([]byte(key))
	i.Password = hex.EncodeToString(passwordHash(i.Password, salt[:16]))
	return i, encoded
}

func checkUserWarehouse(ctx context.Context, tx *sql.Tx, p principal, warehouseID string) error {
	if warehouseID == "" {
		return nil
	}
	var found bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM warehouses WHERE org_id=? AND id=?)",
		p.OrgID, warehouseID).Scan(&found); err != nil {
		return err
	}
	if !found {
		return invalid("所选仓库不存在")
	}
	return nil
}

func (a *app) createUser(w http.ResponseWriter, r *http.Request, _ principal, auth authentication) error {
	var input struct {
		userInput
		Username string
	}
	if err := read(w, r, &input); err != nil {
		return err
	}
	input.Username = strings.ToLower(strings.TrimSpace(input.Username))
	if !usernamePattern.MatchString(input.Username) || input.Password == "" {
		return invalid("请输入有效的账号及初始密码")
	}
	if err := input.userInput.validate(); err != nil {
		return err
	}
	if !keyPattern.MatchString(r.Header.Get("Idempotency-Key")) {
		return badRequest
	}
	active := input.Active == nil || *input.Active
	fields, encoded := input.credentialFields(r.Header.Get("Idempotency-Key"))
	input.userInput = fields
	return a.write(w, r, auth, "admin", "system.user.create", input, 201, func(ctx context.Context, tx *sql.Tx, p principal) (writeResult, error) {
		result := writeResult{ID: id(), Version: 1}
		if err := checkUserWarehouse(ctx, tx, p, input.WarehouseID); err != nil {
			return result, err
		}
		insert, err := tx.ExecContext(ctx, `INSERT INTO users(id,org_id,username,name,password,role,warehouse_id,active)
			VALUES(?,?,?,?,?,?,NULLIF(?,''),?) ON CONFLICT(username) DO NOTHING`, result.ID, p.OrgID,
			input.Username, input.Name, encoded, input.Role, input.WarehouseID, active)
		return result, created(insert, err, "账号已存在")
	})
}

func (a *app) updateUser(w http.ResponseWriter, r *http.Request, _ principal, auth authentication) error {
	target := r.PathValue("id")
	if !validID(target) {
		return notFound
	}
	tag := r.Header.Get("If-Match")
	if tag == "" {
		return problem{428, "version_required", "缺少账户版本，请重新加载"}
	}
	var input userInput
	if err := read(w, r, &input); err != nil {
		return err
	}
	if err := input.validate(); err != nil {
		return err
	}
	if input.Active == nil || !keyPattern.MatchString(r.Header.Get("Idempotency-Key")) {
		return badRequest
	}
	fields, encoded := input.credentialFields(r.Header.Get("Idempotency-Key"))
	return a.write(w, r, auth, "admin", "system.user.update/"+target, struct {
		Fields userInput
		Tag    string
	}{fields, tag}, 200,
		func(ctx context.Context, tx *sql.Tx, p principal) (writeResult, error) {
			result := writeResult{ID: target}
			old, _, err := scanUser(tx.QueryRowContext(ctx, "SELECT "+userFields+" FROM users WHERE org_id=? AND id=?", p.OrgID, target))
			if errors.Is(err, sql.ErrNoRows) {
				return result, notFound
			}
			if err != nil {
				return result, err
			}
			if tag != versionTag(old.Version) {
				return result, problem{412, "version_conflict", "账户已被其他人修改，请重新加载"}
			}
			if err := checkUserWarehouse(ctx, tx, p, input.WarehouseID); err != nil {
				return result, err
			}
			if old.Role == "admin" && old.Active && (input.Role != "admin" || !*input.Active) {
				var others bool
				if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM users WHERE role='admin' AND active=1 AND id<>?)", target).Scan(&others); err != nil {
					return result, err
				}
				if !others {
					return result, conflict("last_admin", "至少保留一个启用的系统管理员")
				}
			}
			_, err = tx.ExecContext(ctx, `UPDATE users SET name=?,role=?,warehouse_id=NULLIF(?,''),active=?,
				password=COALESCE(NULLIF(?,''),password),version=version+1,
				security_version=security_version+CASE WHEN ?<>'' OR active<>? THEN 1 ELSE 0 END WHERE id=?`,
				input.Name, input.Role, input.WarehouseID, *input.Active, encoded, encoded, *input.Active, target)
			if err != nil {
				return result, err
			}
			if !*input.Active || encoded != "" {
				if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE user_id=?", target); err != nil {
					return result, err
				}
			}
			result.Version = old.Version + 1
			return result, nil
		})
}

type auditRow struct {
	ID         string `json:"id"`
	Action     string `json:"action"`
	TargetID   string `json:"targetId"`
	Actor      string `json:"actor"`
	RequestID  string `json:"requestId"`
	Outcome    string `json:"outcome"`
	OccurredAt string `json:"occurredAt"`
}

func (a *app) audits(w http.ResponseWriter, r *http.Request, _ principal, auth authentication) error {
	return readPage(a, w, r, auth, "admin", `SELECT e.id,e.action,e.target_id,COALESCE(u.username,''),e.request_id,e.outcome,e.occurred_at
		FROM audit_events e LEFT JOIN users u ON u.id=e.actor_id WHERE (e.org_id=? OR e.org_id IS NULL) AND e.id<?
		AND (e.action||' '||e.target_id||' '||COALESCE(u.username,'')) LIKE ? ESCAPE '\' ORDER BY e.id DESC LIMIT ?`,
		func(s rowScanner) (auditRow, string, error) {
			var row auditRow
			err := s.Scan(&row.ID, &row.Action, &row.TargetID, &row.Actor, &row.RequestID, &row.Outcome, &row.OccurredAt)
			return row, row.ID, err
		}, orgScope)
}

func validID(value string) bool {
	_, err := hex.DecodeString(value)
	return len(value) == 32 && err == nil
}
