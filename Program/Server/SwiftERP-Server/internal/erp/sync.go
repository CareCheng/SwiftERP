package erp

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type syncRecord struct {
	Kind        string          `json:"kind"`
	ID          string          `json:"id"`
	WarehouseID string          `json:"warehouseId,omitempty"`
	Data        json.RawMessage `json:"data"`
}

type syncPage struct {
	InstanceID string       `json:"instanceId"`
	Scope      string       `json:"scope"`
	Cursor     string       `json:"cursor"`
	ServerTime string       `json:"serverTime"`
	Snapshot   bool         `json:"snapshot"`
	More       bool         `json:"more"`
	Records    []syncRecord `json:"records"`
}

const syncVersion = 2

var syncHistoryChanged = conflict("sync_history_changed", "服务端历史已变更，请核对待同步单据后重新同步")
var syncScopeChanged = conflict("sync_scope_changed", "账号的数据范围已变更，请重新下载工作区")

func syncIdentity(ctx context.Context, db database) (instance, generation string, err error) {
	err = db.QueryRowContext(ctx, "SELECT instance_id,generation FROM sync_identity WHERE singleton=1").Scan(&instance, &generation)
	return
}

// ResetSyncHistory is used on a restored database before serving clients.
func ResetSyncHistory(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "UPDATE sync_identity SET generation=? WHERE singleton=1", id()); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM device_sessions"); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM sessions"); err != nil {
		return err
	}
	return tx.Commit()
}

func cursorAt(generation string, seq int64, marker string) string {
	return fmt.Sprintf("%s.%d.%s", generation, seq, marker)
}

func readSyncCursor(ctx context.Context, tx *sql.Tx, org, generation, cursor string) (int64, error) {
	parts := strings.Split(cursor, ".")
	if len(parts) != 3 || parts[0] != generation {
		return 0, syncHistoryChanged
	}
	seq, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || seq < 0 {
		return 0, badRequest
	}
	if seq == 0 && parts[2] == "0" {
		return seq, nil
	}
	var marker string
	err = tx.QueryRowContext(ctx, "SELECT marker FROM sync_commits WHERE org_id=? AND seq=?", org, seq).Scan(&marker)
	if errors.Is(err, sql.ErrNoRows) || err == nil && marker != parts[2] {
		return 0, syncHistoryChanged
	}
	return seq, err
}

func validateSyncHistory(ctx context.Context, tx *sql.Tx, org, cursor string) error {
	_, generation, err := syncIdentity(ctx, tx)
	if err != nil {
		return err
	}
	_, err = readSyncCursor(ctx, tx, org, generation, cursor)
	return err
}

func syncResourceIDs(ctx context.Context, tx *sql.Tx, query string, args ...any) ([]syncRecord, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	records := make([]syncRecord, 0)
	for rows.Next() {
		var record syncRecord
		if err := rows.Scan(&record.Kind, &record.ID, &record.WarehouseID); err != nil {
			return nil, err
		}
		records = append(records, record)
	}
	return records, rows.Err()
}

func syncResource(ctx context.Context, tx *sql.Tx, org string, record syncRecord) (json.RawMessage, error) {
	var value any
	var err error
	switch record.Kind {
	case "warehouses":
		var item warehouse
		err = tx.QueryRowContext(ctx, `SELECT id,code,name,address,version FROM warehouses WHERE org_id=? AND id=?`,
			org, record.ID).Scan(&item.ID, &item.Code, &item.Name, &item.Address, &item.Version)
		value = item
	case "products":
		value, _, err = scanProduct(tx.QueryRowContext(ctx, productSelect+" WHERE s.org_id=? AND s.id=?", org, record.ID))
	case "suppliers":
		var item supplier
		var fields string
		err = tx.QueryRowContext(ctx, `SELECT id,code,name,contact,phone,note,version,custom_fields FROM suppliers WHERE org_id=? AND id=?`,
			org, record.ID).Scan(&item.ID, &item.Code, &item.Name, &item.Contact, &item.Phone, &item.Note, &item.Version, &fields)
		if err == nil {
			err = json.Unmarshal([]byte(fields), &item.CustomFields)
		}
		value = item
	case "inventory":
		value, _, err = scanBalance(tx.QueryRowContext(ctx, inventorySelect+" WHERE d.org_id=? AND l.id=? AND b.quantity>0", org, record.ID))
	case "documents":
		var item stockDocument
		item, err = documentByID(ctx, tx, principal{OrgID: org}, record.ID)
		if err == nil {
			err = documentExtras(ctx, tx, &item)
		}
		value = item
	}
	if errors.Is(err, sql.ErrNoRows) || errors.Is(err, notFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return json.Marshal(value)
}

func fillSyncRecords(ctx context.Context, tx *sql.Tx, org string, records []syncRecord) error {
	for i := range records {
		data, err := syncResource(ctx, tx, org, records[i])
		if err != nil {
			return err
		}
		records[i].Data = data
	}
	return nil
}

func recordSyncCommit(ctx context.Context, tx *sql.Tx, org string) error {
	records, err := syncResourceIDs(ctx, tx, `SELECT kind,resource_id,warehouse_id FROM sync_touches
		WHERE org_id=? ORDER BY kind,resource_id`, org)
	if err != nil || len(records) == 0 {
		return err
	}
	if err := fillSyncRecords(ctx, tx, org, records); err != nil {
		return err
	}
	data, err := json.Marshal(records)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO sync_commits(marker,org_id,records) VALUES(?,?,?)", id(), org, string(data)); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "DELETE FROM sync_touches WHERE org_id=?", org)
	return err
}

func snapshotRecords(ctx context.Context, tx *sql.Tx, p principal) ([]syncRecord, error) {
	records, err := syncResourceIDs(ctx, tx, `WITH scope(org,wh) AS (VALUES(?,?))
		SELECT 'warehouses',w.id,w.id FROM warehouses w,scope WHERE w.org_id=scope.org AND (scope.wh='' OR w.id=scope.wh)
		UNION ALL SELECT 'products',s.id,'' FROM skus s,scope WHERE s.org_id=scope.org
		UNION ALL SELECT 'suppliers',s.id,'' FROM suppliers s,scope WHERE s.org_id=scope.org
		UNION ALL SELECT 'inventory',l.id,d.warehouse_id FROM inventory_lots b JOIN stock_lines l ON l.id=b.receipt_line_id
		  JOIN stock_documents d ON d.id=l.document_id,scope WHERE b.quantity>0 AND d.org_id=scope.org AND (scope.wh='' OR d.warehouse_id=scope.wh)
		UNION ALL SELECT 'documents',id,warehouse_id FROM (
		  SELECT d.id,d.warehouse_id FROM stock_documents d,scope WHERE d.org_id=scope.org AND (scope.wh='' OR d.warehouse_id=scope.wh)
		  ORDER BY d.seq DESC LIMIT 500)
		UNION SELECT 'documents',d.id,d.warehouse_id FROM stock_documents d,scope
		WHERE d.production_sku_id IS NOT NULL AND d.org_id=scope.org AND (scope.wh='' OR d.warehouse_id=scope.wh)
		AND NOT EXISTS(SELECT 1 FROM stock_documents r WHERE r.reverses_id=d.id)
		AND NOT EXISTS(SELECT 1 FROM stock_documents f WHERE f.production_issue_id=d.id
			AND NOT EXISTS(SELECT 1 FROM stock_documents r WHERE r.reverses_id=f.id))`, p.OrgID, p.User.WarehouseID)
	if err != nil {
		return nil, err
	}
	return records, fillSyncRecords(ctx, tx, p.OrgID, records)
}

func (a *app) syncFeed(w http.ResponseWriter, r *http.Request, _ principal, auth authentication) error {
	if auth.browser {
		return forbidden
	}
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
	instance, generation, err := syncIdentity(ctx, tx)
	if err != nil {
		return err
	}
	after := r.URL.Query().Get("after")
	page := syncPage{InstanceID: instance, Scope: fmt.Sprintf("%d/%s/%s", syncVersion, p.User.Role, p.User.WarehouseID), Snapshot: after == "",
		Records: make([]syncRecord, 0), ServerTime: timestamp(time.Now())}
	if page.Snapshot {
		var seq int64
		marker := "0"
		err = tx.QueryRowContext(ctx, `SELECT seq,marker FROM sync_commits WHERE org_id=? ORDER BY seq DESC LIMIT 1`, p.OrgID).Scan(&seq, &marker)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		page.Cursor = cursorAt(generation, seq, marker)
		page.Records, err = snapshotRecords(ctx, tx, p)
	} else {
		if r.URL.Query().Get("scope") != page.Scope {
			return syncScopeChanged
		}
		var seq int64
		seq, err = readSyncCursor(ctx, tx, p.OrgID, generation, after)
		if err != nil {
			return err
		}
		page.Cursor = after
		err = appendSyncChanges(ctx, tx, p, generation, seq, &page)
	}
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	send(w, 200, page)
	return nil
}

func appendSyncChanges(ctx context.Context, tx *sql.Tx, p principal, generation string, seq int64, page *syncPage) error {
	const maxCommits = 20
	rows, err := tx.QueryContext(ctx, `SELECT seq,marker,records FROM sync_commits WHERE org_id=? AND seq>?
		ORDER BY seq LIMIT ?`, p.OrgID, seq, maxCommits+1)
	if err != nil {
		return err
	}
	defer rows.Close()
	for i := 0; rows.Next(); i++ {
		if i == maxCommits {
			page.More = true
			break
		}
		var marker, payload string
		if err := rows.Scan(&seq, &marker, &payload); err != nil {
			return err
		}
		var records []syncRecord
		if err := json.Unmarshal([]byte(payload), &records); err != nil {
			return err
		}
		for _, record := range records {
			if record.WarehouseID == "" || p.User.WarehouseID == "" || record.WarehouseID == p.User.WarehouseID {
				page.Records = append(page.Records, record)
			}
		}
		page.Cursor = cursorAt(generation, seq, marker)
	}
	return rows.Err()
}
