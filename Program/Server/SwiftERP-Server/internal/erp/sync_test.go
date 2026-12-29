package erp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"swifterp/internal/dbupgrade"
)

func TestOfflinePostingAndSynchronization(t *testing.T) {
	db, _ := testDatabase(t)
	gateway := client{handler: NewHandler(db, "https://erp.example.test", true, ServerOptions{})}
	a := loginForTest(t, gateway, "owner")
	b := loginForTest(t, gateway, "owner")
	warehouse := mutation(t, a, "/warehouses", "sync-warehouse-east", map[string]string{"name": "East"}, 201)
	west := mutation(t, a, "/warehouses", "sync-warehouse-west", map[string]string{"name": "West"}, 201)
	sku := mutation(t, a, "/products", "sync-product-unique", productInput{Name: "Widget", Unit: "件", Variants: []variantInput{{Barcode: "1337"}}}, 201)
	mutation(t, webLoginForTest(t, gateway, "owner"), "/users", "sync-operator-east", map[string]string{"username": "worker", "name": "Worker", "role": "operator",
		"warehouseId": warehouse.ID, "password": testPassword}, 201)
	worker := loginForTest(t, gateway, "worker")
	var base syncPage
	check(t, worker.call("GET", "/sync", nil, nil), 200, &base)
	for _, record := range base.Records {
		if record.ID == west.ID || record.WarehouseID == west.ID {
			t.Fatalf("received another warehouse: %+v", record)
		}
	}
	now := time.Now()
	day := now.In(time.FixedZone("CST", 8*3600)).Format(time.DateOnly)
	receipt := posting{Type: "receipt", WarehouseID: warehouse.ID, BusinessDate: day,
		ClientDocumentID: "72acb5ca-2011-4db6-8ea6-782d7a16b487", Number: "RK-A001-A002-A003-A004",
		ClientRecordedAt: timestamp(now), Lines: []postingLine{{SKUID: sku.ID, Quantity: "10"}}}
	headers := map[string]string{"Idempotency-Key": "offline-receipt-001", "X-SwiftERP-Sync-Cursor": base.Cursor}
	var received, replayed writeResult
	check(t, a.call("POST", "/documents", receipt, headers), 201, &received)
	check(t, b.call("POST", "/documents", receipt, headers), 201, &replayed)
	if received != replayed {
		t.Fatalf("retry posted a different receipt: %+v %+v", received, replayed)
	}
	headers["Idempotency-Key"] = "offline-receipt-other-key"
	check(t, b.call("POST", "/documents", receipt, headers), 201, &replayed)
	if received.ID != replayed.ID || received.Number != receipt.Number {
		t.Fatal("client document identity did not survive retry")
	}
	var detail stockDocument
	check(t, a.call("GET", "/documents/"+received.ID, nil, nil), 200, &detail)
	delta := func(c client, after syncPage) syncPage {
		t.Helper()
		var next syncPage
		query := url.Values{"after": {after.Cursor}, "scope": {after.Scope}}
		check(t, c.call("GET", "/sync?"+query.Encode(), nil, nil), 200, &next)
		return next
	}
	afterReceipt := delta(worker, base)
	var balanceBefore balance
	for _, record := range afterReceipt.Records {
		if record.Kind == "inventory" && record.ID == detail.Lines[0].ID {
			if err := json.Unmarshal(record.Data, &balanceBefore); err != nil {
				t.Fatal(err)
			}
		}
	}
	if balanceBefore.Quantity != "10" {
		t.Fatalf("wrong synchronized balance: %+v", balanceBefore)
	}
	var wg sync.WaitGroup
	results := make(chan int, 2)
	for i, device := range []client{a, b} {
		wg.Go(func() {
			order := posting{Type: "shipment", WarehouseID: warehouse.ID, BusinessDate: day,
				ClientDocumentID: fmt.Sprintf("72acb5ca-2011-4db6-8ea6-782d7a16b48%d", i+1),
				Number:           fmt.Sprintf("CK-B001-B002-B003-B00%d", i+1), ClientRecordedAt: timestamp(now),
				Lines: []postingLine{{SourceLineID: detail.Lines[0].ID, Quantity: "10"}}}
			result := device.call("POST", "/documents", order, map[string]string{
				"Idempotency-Key": fmt.Sprintf("offline-shipment-%d", i), "X-SwiftERP-Sync-Cursor": afterReceipt.Cursor,
			})
			results <- result.Code
		})
	}
	wg.Wait()
	close(results)
	count := map[int]int{}
	for result := range results {
		count[result]++
	}
	if count[201] != 1 || count[409] != 1 {
		t.Fatalf("expected one shipment and one conflict, got %v", count)
	}
	afterShip := delta(worker, afterReceipt)
	var removed bool
	for _, record := range afterShip.Records {
		if record.Kind == "inventory" && record.ID == detail.Lines[0].ID && string(record.Data) == "null" {
			removed = true
		}
	}
	if !removed {
		t.Fatal("stock that reached zero had no removal record")
	}
	serialSku := mutation(t, a, "/products", "offline-serial-sku", productInput{Name: "Scanner", Unit: "件", SerialLabel: "SN", Variants: []variantInput{{}}}, 201)
	serialReceipt := mutation(t, a, "/documents", "offline-serial-in", posting{Type: "receipt", WarehouseID: warehouse.ID,
		BusinessDate: day, Lines: []postingLine{{SKUID: serialSku.ID, Quantity: "1", Serial: "OFFLINE-SN-1"}}}, 201)
	var tagged stockDocument
	check(t, a.call("GET", "/documents/"+serialReceipt.ID, nil, nil), 200, &tagged)
	serial := posting{Type: "shipment", WarehouseID: warehouse.ID, BusinessDate: day,
		ClientDocumentID: "72acb5ca-2011-4db6-8ea6-782d7a16b492", Number: "CK-E001-E002-E003-E004",
		ClientRecordedAt: timestamp(now), Lines: []postingLine{{SourceLineID: tagged.Lines[0].ID, Quantity: "1"}}}
	check(t, a.call("POST", "/documents", serial, map[string]string{"Idempotency-Key": "offline-serial-shipment-a",
		"X-SwiftERP-Sync-Cursor": afterShip.Cursor}), 201, nil)
	serial.ClientDocumentID = "72acb5ca-2011-4db6-8ea6-782d7a16b493"
	serial.Number = "CK-E001-E002-E003-E005"
	denied := b.call("POST", "/documents", serial, map[string]string{"Idempotency-Key": "offline-serial-shipment-b",
		"X-SwiftERP-Sync-Cursor": afterShip.Cursor})
	check(t, denied, 409, nil)
	if !strings.Contains(denied.Body.String(), "serial_unavailable") {
		t.Fatalf("unexpected repeat serial result: %s", denied.Body)
	}
	if err := ResetSyncHistory(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	a = loginForTest(t, gateway, "owner")
	headers["Idempotency-Key"] = "offline-restore-001"
	headers["X-SwiftERP-Sync-Cursor"] = afterShip.Cursor
	receipt.Number = "RK-C001-C002-C003-C004"
	receipt.ClientDocumentID = "72acb5ca-2011-4db6-8ea6-782d7a16b490"
	reply := a.call("POST", "/documents", receipt, headers)
	check(t, reply, 409, nil)
	if !strings.Contains(reply.Body.String(), "sync_history_changed") {
		t.Fatalf("old history accepted: %s", reply.Body)
	}
}

func TestDeviceSessionRotationAndPolicy(t *testing.T) {
	db, _ := testDatabase(t)
	base := client{handler: NewHandler(db, "https://erp.example.test", true, ServerOptions{})}
	web := webLoginForTest(t, base, "owner")
	var policy sessionPolicy
	check(t, web.call("GET", "/server/session-policy", nil, nil), 200, &policy)
	policy.AccessMinutes, policy.IdleDays, policy.OfflineHours = 1, 10, 48
	precondition := map[string]string{"If-Match": versionTag(policy.Version)}
	check(t, web.call("PUT", "/server/session-policy", policy, precondition), 200, nil)
	check(t, web.call("PUT", "/server/session-policy", policy, precondition), 412, nil)
	var grant deviceReply
	check(t, base.call("POST", "/session", map[string]string{"username": "owner", "password": testPassword, "client": "app"},
		map[string]string{deviceSessionHeader: "1"}), 200, &grant)
	if grant.RefreshToken == "" || grant.AccessUntil-grant.ServerTime != 60 || grant.OfflineUntil-grant.ServerTime != 48*3600 {
		t.Fatal("incorrect device policy")
	}
	app := base
	app.token = grant.Token
	check(t, app.call("GET", "/server/session-policy", nil, nil), 403, nil)
	if _, err := db.Exec("UPDATE sessions SET expires_at=0 WHERE device_id=?", grant.DeviceID); err != nil {
		t.Fatal(err)
	}
	check(t, app.call("GET", "/session", nil, nil), 401, nil)
	next := randomToken()
	refresh := map[string]string{"deviceId": grant.DeviceID, "refreshToken": grant.RefreshToken, "nextRefreshToken": next}
	var rotated deviceReply
	check(t, base.call("POST", "/session/refresh", refresh, nil), 200, nil)
	check(t, base.call("POST", "/session/refresh", refresh, nil), 200, &rotated)
	app.token = rotated.Token
	check(t, app.call("GET", "/session", nil, nil), 200, nil)
	check(t, app.call("DELETE", "/session", nil, nil), http.StatusNoContent, nil)
	refresh["refreshToken"], refresh["nextRefreshToken"] = next, randomToken()
	check(t, base.call("POST", "/session/refresh", refresh, nil), 401, nil)
}

func TestDeviceSecurityChangeRetainsReverifiedDevice(t *testing.T) {
	db, _ := testDatabase(t)
	base := client{handler: NewHandler(db, "https://erp.example.test", true, ServerOptions{})}
	signIn := map[string]string{"username": "owner", "password": testPassword, "client": "app"}
	header := map[string]string{deviceSessionHeader: "1"}
	var first, second deviceReply
	check(t, base.call("POST", "/session", signIn, header), 200, &first)
	check(t, base.call("POST", "/session", signIn, header), 200, &second)
	current := base
	current.token = first.Token
	account := map[string]string{"username": "owner", "name": first.User.Name, "password": "new-admin-password-123"}
	check(t, current.call("PUT", "/account", account, map[string]string{"If-Match": versionTag(first.User.Version)}), 200, nil)
	check(t, current.call("GET", "/session", nil, nil), 200, nil)
	check(t, base.call("POST", "/session/refresh", map[string]string{"deviceId": second.DeviceID,
		"refreshToken": second.RefreshToken, "nextRefreshToken": randomToken()}, nil), 401, nil)
	check(t, base.call("POST", "/session/refresh", map[string]string{"deviceId": first.DeviceID,
		"refreshToken": first.RefreshToken, "nextRefreshToken": randomToken()}, nil), 200, nil)
}

func TestMigrateExistingStockNumbers(t *testing.T) {
	legacy, _, _ := strings.Cut(schema, "CREATE TABLE session_policy")
	_, path := testDatabase(t)
	legacyPath := path + ".legacy"
	old, err := dbupgrade.Open(legacyPath, "rwc")
	if err != nil {
		t.Fatal(err)
	}
	_, err = old.Exec(legacy + `
		INSERT INTO organizations VALUES('org','legacy','UTC');
		INSERT INTO warehouses(id,org_id,code,name,address) VALUES('wh','org','WH','example','');
		INSERT INTO users(id,org_id,username,name,password,role) VALUES('user','org','owner','owner','unused','admin');
		INSERT INTO stock_documents(seq,id,org_id,warehouse_id,actor_id,type,supplier_name,due_date,note,business_date,posted_at)
			VALUES(42,'receipt','org','wh','user','receipt','','','','2026-12-01','2026-12-01T00:00:00Z');
		INSERT INTO products(id,org_id,name,custom_fields,receipt_fields,serial_label,unit) VALUES('prod','org','legacy','[]','[]','','件');
		INSERT INTO skus(id,org_id,product_id,code,specification) VALUES('sku','org','prod','202612010001','');
		INSERT INTO stock_lines(id,document_id,position,org_id,sku_id,sku_code,product_name,unit,
		  quantity,balance_after,serial_label,serial,custom_fields,unit_price,amount,value_delta,cost_known)
		  VALUES('line','receipt',0,'org','sku','202612010001','legacy','件',1000,1000,'','','[]',500,500,500,1);
		INSERT INTO inventory_lots VALUES('line',1000,500);
		PRAGMA user_version=6;`)
	old.Close()
	if err != nil {
		t.Fatal(err)
	}
	if err := dbupgrade.Migrate(context.Background(), legacyPath, 6); err != nil {
		t.Fatal(err)
	}
	migrated, err := Open(legacyPath)
	if err != nil {
		t.Fatal(err)
	}
	defer migrated.Close()
	var number string
	if err := migrated.QueryRow("SELECT number FROM stock_documents WHERE seq=42").Scan(&number); err != nil || number != "ST-000042" {
		t.Fatalf("legacy number = %q, %v", number, err)
	}
	var batch string
	var quantity, value int
	if err := migrated.QueryRow(`SELECT b.number,l.quantity,l.stock_value FROM inventory_lots l JOIN stock_lines s ON s.id=l.receipt_line_id
		JOIN batches b ON b.id=s.batch_id WHERE s.id='line'`).Scan(&batch, &quantity, &value); err != nil ||
		batch != "PL-000042-01" || quantity != 1000 || value != 500 {
		t.Fatalf("migration lost legacy lot: %s %d %d %v", batch, quantity, value, err)
	}
}
