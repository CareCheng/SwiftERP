package erp

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

type client struct {
	handler http.Handler
	token   string
	cookie  string
}

func (c client) call(method, path string, body any, headers map[string]string) *httptest.ResponseRecorder {
	var payload []byte
	if body != nil {
		payload, _ = json.Marshal(body)
	}
	request := httptest.NewRequest(method, "https://erp.example.test/api/v1"+path, bytes.NewReader(payload))
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		request.Header.Set("Authorization", "Bearer "+c.token)
	}
	if c.cookie != "" {
		request.Header.Set("Cookie", c.cookie)
		request.Header.Set("Origin", "https://erp.example.test")
	}
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	response := httptest.NewRecorder()
	c.handler.ServeHTTP(response, request)
	return response
}

func check(t *testing.T, response *httptest.ResponseRecorder, status int, into any) {
	t.Helper()
	if response.Code != status {
		t.Fatalf("got %d, want %d: %s", response.Code, status, response.Body)
	}
	if into != nil {
		if err := json.Unmarshal(response.Body.Bytes(), into); err != nil {
			t.Fatal(err)
		}
	}
}

const testPassword = "local-smoke-018-warehouse"

func testDatabase(t *testing.T) (*sql.DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "swifterp.sqlite3")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := Bootstrap(context.Background(), db, "流程测试", "Asia/Shanghai", "owner", testPassword); err != nil {
		t.Fatal(err)
	}
	if err := Bootstrap(context.Background(), db, "another", "Asia/Shanghai", "owner-2", testPassword); err == nil {
		t.Fatal("initialized database a second time")
	}
	return db, path
}

func loginForTest(t *testing.T, c client, username string) client {
	t.Helper()
	c.token, c.cookie = "", ""
	var result struct{ Token string }
	check(t, c.call("POST", "/session", map[string]string{"username": username, "password": testPassword, "client": "app"}, nil), 200, &result)
	if len(result.Token) != 64 {
		t.Fatal("missing app credential")
	}
	c.token = result.Token
	c.cookie = ""
	return c
}

func webLoginForTest(t *testing.T, c client, username string) client {
	t.Helper()
	response := c.call("POST", "/session", map[string]string{"username": username, "password": testPassword, "client": "web"}, map[string]string{"Origin": "https://erp.example.test"})
	check(t, response, 200, nil)
	cookie := response.Result().Cookies()[0]
	c.cookie = cookie.Name + "=" + cookie.Value
	c.token = ""
	return c
}

func mutation(t *testing.T, c client, path, key string, body any, status int) writeResult {
	t.Helper()
	response := c.call("POST", path, body, map[string]string{"Idempotency-Key": key})
	var result writeResult
	check(t, response, status, &result)
	return result
}

func TestInventoryFlow(t *testing.T) {
	db, path := testDatabase(t)
	app := client{handler: NewHandler(db, "https://erp.example.test", true, ServerOptions{})}
	check(t, app.call("GET", "/inventory", nil, nil), 401, nil)
	admin := webLoginForTest(t, app, "owner")
	east := mutation(t, admin, "/warehouses", "warehouse-east-key", map[string]string{"name": "东仓"}, 201)
	west := mutation(t, admin, "/warehouses", "warehouse-west-key", map[string]string{"name": "西仓"}, 201)
	sku := mutation(t, admin, "/products", "product-widget-key", productInput{Name: "Widget", Unit: "件", Variants: []variantInput{{Barcode: "90123"}}}, 201)
	mutation(t, admin, "/products", "product-clash-key", productInput{Name: "Duplicate", Unit: "件", Variants: []variantInput{{Barcode: "90123"}}}, 409)
	mutation(t, admin, "/users", "scoped-user-create", map[string]string{"username": "worker", "name": "作业员", "role": "operator",
		"warehouseId": east.ID, "password": testPassword}, 201)
	reader := mutation(t, admin, "/users", "viewer-user-create", map[string]string{"username": "viewer", "name": "只读", "role": "viewer",
		"warehouseId": east.ID, "password": testPassword}, 201)
	operator := loginForTest(t, app, "worker")
	viewer := loginForTest(t, app, "viewer")

	var source string
	warehousePost := func(kind, warehouse, quantity string) posting {
		line := postingLine{Quantity: quantity}
		if kind == "receipt" {
			line.SKUID = sku.ID
		} else {
			line.SourceLineID = source
		}
		return posting{Type: kind, WarehouseID: warehouse, Lines: []postingLine{line}, Note: "fixture"}
	}
	inbound := warehousePost("receipt", east.ID, "12.500")
	receipt := mutation(t, operator, "/documents", "same-stock-receipt", inbound, 201)
	var received stockDocument
	check(t, operator.call("GET", "/documents/"+receipt.ID, nil, nil), 200, &received)
	source = received.Lines[0].ID
	inbound.Lines[0].Quantity = "12.5"
	replayed := mutation(t, operator, "/documents", "same-stock-receipt", inbound, 201)
	if receipt != replayed {
		t.Fatalf("replay changed outcome: %v %v", receipt, replayed)
	}
	inbound.Lines[0].Quantity = "12.51"
	mutation(t, operator, "/documents", "same-stock-receipt", inbound, 409)
	mutation(t, viewer, "/documents", "viewer-stock-nope", inbound, 403)
	mutation(t, operator, "/documents", "west-access-guard", warehousePost("receipt", west.ID, "1"), 403)
	other := mutation(t, admin, "/documents", "west-admin-receipt", warehousePost("receipt", west.ID, "10"), 201)
	check(t, operator.call("GET", "/documents/"+other.ID, nil, nil), 404, nil)
	check(t, operator.call("GET", "/inventory?warehouseId="+west.ID, nil, nil), 403, nil)

	if _, err := db.Exec(`CREATE TRIGGER test_abort_post BEFORE INSERT ON outbox_events
		BEGIN SELECT RAISE(ABORT,'test injected write failure'); END`); err != nil {
		t.Fatal(err)
	}
	mutation(t, operator, "/documents", "failed-then-retry", warehousePost("shipment", east.ID, "0.5"), 500)
	var count int
	if err := db.QueryRow("SELECT count(*) FROM stock_documents WHERE warehouse_id=?", east.ID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("partial posting: count=%d error=%v", count, err)
	}
	if _, err := db.Exec("DROP TRIGGER test_abort_post"); err != nil {
		t.Fatal(err)
	}
	mutation(t, operator, "/documents", "failed-then-retry", warehousePost("shipment", east.ID, "0.5"), 201)

	var workers sync.WaitGroup
	results := make(chan *httptest.ResponseRecorder, 2)
	for i := range 2 {
		workers.Go(func() {
			results <- operator.call("POST", "/documents", warehousePost("shipment", east.ID, "8"),
				map[string]string{"Idempotency-Key": fmt.Sprintf("concurrent-out-%d", i)})
		})
	}
	workers.Wait()
	close(results)
	var winner writeResult
	conflicts := 0
	for response := range results {
		switch response.Code {
		case 201:
			check(t, response, 201, &winner)
		case 409:
			conflicts++
		default:
			t.Fatalf("unexpected concurrency result: %d %s", response.Code, response.Body)
		}
	}
	if winner.ID == "" || conflicts != 1 {
		t.Fatalf("expected one posting and one conflict, winner=%v conflicts=%d", winner, conflicts)
	}
	reversal := mutation(t, operator, "/documents/"+winner.ID+"/reverse", "reverse-outgoing-doc", map[string]string{"note": "更正"}, 201)
	mutation(t, operator, "/documents/"+winner.ID+"/reverse", "repeat-reversal-new", map[string]string{"note": "重复"}, 409)
	var detail stockDocument
	check(t, operator.call("GET", "/documents/"+reversal.ID, nil, nil), 200, &detail)
	if detail.ReversesID != winner.ID || detail.Lines[0].Quantity != "8" || detail.Lines[0].BalanceAfter != "12" {
		t.Fatalf("invalid reversal: %+v", detail)
	}
	var balances page[balance]
	check(t, operator.call("GET", "/inventory?q=Widget", nil, nil), 200, &balances)
	if len(balances.Items) != 1 || balances.Items[0].Quantity != "12" {
		t.Fatalf("wrong scoped stock: %+v", balances)
	}
	var records page[stockDocument]
	check(t, operator.call("GET", "/documents?limit=1", nil, nil), 200, &records)
	if len(records.Items) != 1 || records.Items[0].ID != reversal.ID || records.NextCursor == "" {
		t.Fatalf("wrong first page: %+v", records)
	}
	check(t, operator.call("GET", "/documents?limit=1&after="+records.NextCursor, nil, nil), 200, &records)
	if len(records.Items) != 1 || records.Items[0].ID != winner.ID {
		t.Fatalf("wrong second page: %+v", records)
	}
	check(t, viewer.call("GET", "/audit", nil, nil), 403, nil)
	check(t, admin.call("GET", "/audit", nil, nil), 200, nil)
	update := map[string]any{"name": "只读", "role": "viewer", "warehouseId": east.ID, "active": false}
	headers := map[string]string{"If-Match": `"2"`, "Idempotency-Key": "deactivate-reader-01"}
	check(t, admin.call("PUT", "/users/"+reader.ID, update, headers), 412, nil)
	headers["If-Match"] = `"1"`
	check(t, admin.call("PUT", "/users/"+reader.ID, update, headers), 200, nil)
	check(t, viewer.call("GET", "/inventory", nil, nil), 401, nil)
	headers["Idempotency-Key"] = "deactivate-last-admin"
	var owner principal
	check(t, admin.call("GET", "/session", nil, nil), 200, &owner)
	check(t, admin.call("PUT", "/users/"+owner.User.ID, update, headers), 409, nil)
	check(t, operator.call("DELETE", "/session", nil, nil), 204, nil)
	check(t, operator.call("GET", "/session", nil, nil), 401, nil)

	var divergence int
	err := db.QueryRow(`SELECT count(*) FROM inventory_lots b WHERE b.quantity !=
		(SELECT sum(quantity) FROM stock_lines WHERE id=b.receipt_line_id OR source_line_id=b.receipt_line_id)`).Scan(&divergence)
	if err != nil || divergence != 0 {
		t.Fatalf("balance projection diverged: %d %v", divergence, err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if err := reopened.QueryRow("SELECT count(*) FROM stock_lines").Scan(&count); err != nil || count != 5 {
		t.Fatalf("reopen changed movements: count=%d error=%v", count, err)
	}
}

func TestWebSessionAndRoutes(t *testing.T) {
	db, _ := testDatabase(t)
	handler := NewHandler(db, "https://erp.example.test", true, ServerOptions{})
	anonymous := client{handler: handler}
	body := map[string]string{"username": "owner", "password": testPassword, "client": "web"}
	check(t, anonymous.call("POST", "/session", body, map[string]string{"Origin": "https://external.test"}), 403, nil)
	response := anonymous.call("POST", "/session", body, map[string]string{"Origin": "https://erp.example.test"})
	check(t, response, 200, nil)
	cookies := response.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || !cookies[0].Secure || cookies[0].SameSite != http.SameSiteStrictMode ||
		!strings.HasPrefix(cookies[0].Name, "__Host-") || strings.Contains(response.Body.String(), `"token"`) {
		t.Fatalf("unexpected browser login response")
	}
	headers := map[string]string{"Cookie": cookies[0].Name + "=" + cookies[0].Value, "Idempotency-Key": "browser-cookie-check"}
	check(t, anonymous.call("POST", "/warehouses", map[string]string{"name": "A"}, headers), 403, nil)
	headers["Origin"] = "https://erp.example.test"
	check(t, anonymous.call("POST", "/warehouses", map[string]string{"name": "A"}, headers), 201, nil)
	check(t, anonymous.call("GET", "/not-a-route", nil, nil), 404, nil)
	check(t, anonymous.call("DELETE", "/session", nil, headers), 204, nil)
	check(t, anonymous.call("GET", "/session", nil, headers), 401, nil)
}
