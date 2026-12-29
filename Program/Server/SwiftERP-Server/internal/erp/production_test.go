package erp

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestProductionBatchesAndRevaluation(t *testing.T) {
	db, _ := testDatabase(t)
	gateway := client{handler: NewHandler(db, "https://erp.example.test", true, ServerOptions{})}
	owner := loginForTest(t, gateway, "owner")
	north := mutation(t, owner, "/warehouses", "production-north", map[string]string{"name": "北仓"}, 201)
	south := mutation(t, owner, "/warehouses", "production-south", map[string]string{"name": "南仓"}, 201)
	product := func(kind, name string) string {
		return mutation(t, owner, "/products", "production-sku-"+kind, productInput{
			Name: name, Unit: "件", Kind: kind, Variants: []variantInput{{}},
		}, 201).ID
	}
	raw, finished, other := product("material", "原料"), product("finished", "成品"), product("goods", "其他商品")
	receive := func(key, warehouse, sku, qty, price string) writeResult {
		return mutation(t, owner, "/documents", key, posting{Type: "receipt", WarehouseID: warehouse,
			Lines: []postingLine{{SKUID: sku, Quantity: qty, UnitPrice: price, BatchNumber: "material-a"}}}, 201)
	}
	first := receive("production-receipt-1", north.ID, raw, "6", "10")
	second := receive("production-receipt-2", north.ID, raw, "4", "")
	receive("production-receipt-3", south.ID, raw, "1", "12")
	receive("production-receipt-4", north.ID, other, "1", "12")
	var balances page[balance]
	check(t, owner.call("GET", "/inventory?view=batches&q=MATERIAL-A&limit=2", nil, nil), 200, &balances)
	if balances.NextCursor == "" || len(balances.Items) != 2 {
		t.Fatal("batch list paginated source rows")
	}
	check(t, owner.call("GET", "/inventory?view=batches&warehouseId="+north.ID+"&skuId="+raw, nil, nil), 200, &balances)
	if len(balances.Items) != 1 || balances.Items[0].Quantity != "10" || balances.Items[0].ReceiptCount != 2 ||
		balances.Items[0].Priced || balances.Items[0].StockValue != "60.00" || balances.Items[0].Name != "原料" {
		t.Fatalf("wrong grouped stock: %+v", balances)
	}
	check(t, owner.call("GET", "/inventory?view=batches&q="+first.Number, nil, nil), 200, &balances)
	if len(balances.Items) != 1 || balances.Items[0].ReceiptID != first.ID || balances.Items[0].Quantity != "6" {
		t.Fatal("source filter did not apply before grouping")
	}

	batchScope := "&warehouseId=" + north.ID + "&skuId=" + raw
	check(t, owner.call("GET", "/inventory?view=batches&valuation=pending"+batchScope, nil, nil), 200, &balances)
	if len(balances.Items) != 1 || balances.Items[0].Quantity != "4" || balances.Items[0].ReceiptID != second.ID {
		t.Fatalf("pending valuation should filter sources before grouping: %+v", balances.Items)
	}
	check(t, owner.call("GET", "/inventory?view=batches&valuation=priced"+batchScope, nil, nil), 200, &balances)
	if len(balances.Items) != 1 || balances.Items[0].Quantity != "6" || balances.Items[0].ReceiptID != first.ID {
		t.Fatalf("priced valuation should filter sources before grouping: %+v", balances.Items)
	}
	check(t, owner.call("GET", "/inventory?valuation=unknown", nil, nil), 422, nil)

	fetch := func(result writeResult) stockDocument {
		var doc stockDocument
		check(t, owner.call("GET", "/documents/"+result.ID, nil, nil), 200, &doc)
		return doc
	}
	material1, material2 := fetch(first).Lines[0], fetch(second).Lines[0]
	issueBody := posting{Type: "shipment", WarehouseID: north.ID, Production: &productionPosting{OutputSKUID: finished},
		Lines: []postingLine{{SourceLineID: material1.ID, Quantity: "6"}, {SourceLineID: material2.ID, Quantity: "2"}}}
	issue := mutation(t, owner, "/documents", "production-issue", issueBody, 201)
	if doc := fetch(issue); doc.ProductionItem == nil || doc.ProductionItem.ID != finished || doc.ProductionReceiptID != "" {
		t.Fatalf("wrong production issue: %+v", doc)
	}
	doneBody := posting{Type: "receipt", WarehouseID: north.ID, Production: &productionPosting{IssueID: issue.ID, ProcessingCost: "10"},
		Lines: []postingLine{{SKUID: finished, Quantity: "6", BatchNumber: "FIN-A"}}}
	done := mutation(t, owner, "/documents", "production-complete", doneBody, 201)
	if repeated := mutation(t, owner, "/documents", "production-complete", doneBody, 201); repeated.ID != done.ID {
		t.Fatal("retry created another finished receipt")
	}
	mutation(t, owner, "/documents", "production-complete-duplicate", doneBody, 409)
	mutation(t, owner, "/documents/"+issue.ID+"/reverse", "production-issue-reverse", map[string]string{"note": "测试"}, 409)
	doc := fetch(done)
	if doc.ProductionIssueID != issue.ID || doc.ProductionCost != "" || doc.Lines[0].CostKnown {
		t.Fatalf("unknown material cost disappeared: %+v", doc)
	}
	sold := mutation(t, owner, "/documents", "production-sale", posting{Type: "shipment", WarehouseID: north.ID,
		Lines: []postingLine{{SourceLineID: doc.Lines[0].ID, Quantity: "2", UnitPrice: "30"}}}, 201)
	batch := doc.Lines[0].BatchID
	if batch == "" || fetch(sold).Lines[0].BatchID != batch {
		t.Fatal("sale must expose the same batch identity as its receipt")
	}
	var trace page[stockDocument]
	check(t, owner.call("GET", "/documents?batchId="+batch+"&limit=1", nil, nil), 200, &trace)
	if len(trace.Items) != 1 || trace.Items[0].ID != sold.ID || trace.NextCursor == "" {
		t.Fatalf("unexpected first page of batch history: %+v", trace)
	}
	cursor := trace.NextCursor
	trace = page[stockDocument]{}
	check(t, owner.call("GET", "/documents?batchId="+batch+"&limit=1&after="+cursor, nil, nil), 200, &trace)
	if len(trace.Items) != 1 || trace.Items[0].ID != done.ID || trace.NextCursor != "" {
		t.Fatalf("unexpected second page of batch history: %+v", trace)
	}
	check(t, owner.call("GET", "/documents?batchId="+batch+"&register=receipt", nil, nil), 200, &trace)
	if len(trace.Items) != 0 {
		t.Fatal("finished output was shown as a regular receipt")
	}
	check(t, owner.call("GET", "/documents?batchNumber=FIN-A&skuId="+finished+"&register=production", nil, nil), 200, &trace)
	if len(trace.Items) != 1 || trace.Items[0].ID != done.ID {
		t.Fatalf("production register missed the completion: %+v", trace)
	}
	check(t, owner.call("GET", "/documents?register=previous", nil, nil), 422, nil)
	check(t, owner.call("GET", "/documents?status=unknown", nil, nil), 422, nil)
	mutation(t, webLoginForTest(t, gateway, "owner"), "/users", "production-south-viewer", map[string]string{
		"username": "south-viewer", "name": "南仓只读", "role": "viewer", "warehouseId": south.ID, "password": testPassword,
	}, 201)
	southViewer := loginForTest(t, gateway, "south-viewer")
	check(t, southViewer.call("GET", "/documents?batchId="+batch, nil, nil), 200, &trace)
	if len(trace.Items) != 0 {
		t.Fatal("batch history escaped the user's warehouse scope")
	}

	nextSKU := mutation(t, owner, "/products", "production-sku-next-output", productInput{
		Name: "二次加工成品", Unit: "件", Kind: "finished", Variants: []variantInput{{}},
	}, 201)
	nextIssue := mutation(t, owner, "/documents", "production-next-issue", posting{
		Type: "shipment", WarehouseID: north.ID, Production: &productionPosting{OutputSKUID: nextSKU.ID},
		Lines: []postingLine{{SourceLineID: doc.Lines[0].ID, Quantity: "1"}},
	}, 201)
	nextDone := mutation(t, owner, "/documents", "production-next-completion", posting{
		Type: "receipt", WarehouseID: north.ID, Production: &productionPosting{IssueID: nextIssue.ID, ProcessingCost: "2"},
		Lines: []postingLine{{SKUID: nextSKU.ID, Quantity: "1"}},
	}, 201)
	if fetch(nextDone).Lines[0].CostKnown {
		t.Fatal("downstream production should await the same material price")
	}
	var finance financeReport
	check(t, owner.call("GET", "/finance", nil, nil), 200, &finance)

	body := map[string]any{"reason": "原料补价", "lines": []amendmentLine{{ID: material2.ID, UnitPrice: "12"}}}
	check(t, owner.call("PUT", "/documents/"+second.ID, body, map[string]string{
		"If-Match": versionTag(1), "Idempotency-Key": "production-reprice",
	}), 200, nil)
	if doc := fetch(done); doc.ProductionCost != "94.00" || !doc.Lines[0].CostKnown || doc.Lines[0].StockValueChange != "94.00" {
		t.Fatalf("incorrect finished cost: %+v", doc)
	}
	if doc := fetch(sold); doc.Lines[0].StockValueChange != "-31.33" || doc.Amount != "60.00" {
		t.Fatalf("incorrect cost on the sale: %+v", doc)
	}
	if doc := fetch(nextDone); doc.ProductionCost != "17.67" || doc.Lines[0].StockValueChange != "17.67" || !doc.Lines[0].CostKnown {
		t.Fatalf("incorrect downstream production cost: %+v", doc)
	}
	check(t, owner.call("GET", "/inventory?view=batches&q=FIN-A", nil, nil), 200, &balances)
	if len(balances.Items) != 1 || balances.Items[0].StockValue != "47.00" || balances.Items[0].Quantity != "3" || balances.Items[0].ProductionIssueID != issue.ID {
		t.Fatalf("wrong revalued finished balance: %+v", balances)
	}
	check(t, owner.call("GET", "/finance?groupBy=total", nil, nil), 200, &finance)
	if finance.Totals.Shipments != "60.00" || finance.Totals.ShipmentCost != "31.33" || finance.Totals.GrossProfit != "28.67" ||
		finance.Totals.IncompleteShipments != 0 || finance.Totals.Receipts != "132.00" {
		t.Fatalf("internal production contaminated purchasing or sales: %+v", finance.Totals)
	}
	mutation(t, owner, "/documents/"+done.ID+"/reverse", "production-finish-in-use", map[string]string{"note": "核对"}, 409)
	reversal := mutation(t, owner, "/documents/"+sold.ID+"/reverse", "production-sale-return", map[string]string{"note": "核对"}, 201)
	check(t, owner.call("GET", "/documents?batchId="+batch+"&register=reversal", nil, nil), 200, &trace)
	if len(trace.Items) != 1 || trace.Items[0].ID != reversal.ID || trace.Items[0].Lines[0].BatchID != batch {
		t.Fatalf("batch history lost the reversal: %+v", trace)
	}
	check(t, owner.call("GET", "/documents?batchId="+batch+"&status=reversed", nil, nil), 200, &trace)
	if len(trace.Items) != 1 || trace.Items[0].ID != sold.ID {
		t.Fatalf("reversed status did not identify the original sale: %+v", trace)
	}
	mutation(t, owner, "/documents/"+done.ID+"/reverse", "production-finish-still-used", map[string]string{"note": "核对"}, 409)
	mutation(t, owner, "/documents/"+nextDone.ID+"/reverse", "production-next-completion-reverse", map[string]string{"note": "核对"}, 201)
	mutation(t, owner, "/documents/"+nextIssue.ID+"/reverse", "production-next-issue-reverse", map[string]string{"note": "核对"}, 201)
	mutation(t, owner, "/documents/"+done.ID+"/reverse", "production-finish-reverse", map[string]string{"note": "核对"}, 201)
	if fetch(issue).ProductionReceiptID != "" {
		t.Fatal("issue cannot be completed after reversing its output")
	}
	mutation(t, owner, "/documents/"+issue.ID+"/reverse", "production-issue-restores", map[string]string{"note": "核对"}, 201)
	check(t, owner.call("GET", "/inventory?warehouseId="+north.ID+"&skuId="+raw+"&view=batches", nil, nil), 200, &balances)
	if len(balances.Items) != 1 || balances.Items[0].Quantity != "10" || balances.Items[0].StockValue != "108.00" {
		t.Fatalf("production reversal lost raw quantity or cost: %+v", balances)
	}

	var synced syncPage
	check(t, owner.call("GET", "/sync", nil, nil), 200, &synced)
	for _, row := range synced.Records {
		if row.Kind == "inventory" && !strings.Contains(string(row.Data), `"batchNumber"`) {
			t.Fatal("offline source is missing its batch")
		}
	}
}

func TestOfflineProductionSync(t *testing.T) {
	db, _ := testDatabase(t)
	gateway := client{handler: NewHandler(db, "https://erp.example.test", true, ServerOptions{})}
	operator := loginForTest(t, gateway, "owner")
	reader := loginForTest(t, gateway, "owner")
	warehouse := mutation(t, operator, "/warehouses", "offline-production-warehouse", map[string]string{"name": "工厂"}, 201)
	raw := mutation(t, operator, "/products", "offline-production-raw", productInput{
		Name: "原料", Unit: "件", Kind: "material", Variants: []variantInput{{}},
	}, 201)
	output := mutation(t, operator, "/products", "offline-production-output", productInput{
		Name: "成品", Unit: "件", Kind: "finished", SerialLabel: "SN", Variants: []variantInput{{}},
	}, 201)
	source := mutation(t, operator, "/documents", "offline-production-source", posting{Type: "receipt", WarehouseID: warehouse.ID,
		Lines: []postingLine{{SKUID: raw.ID, Quantity: "1", UnitPrice: "10.01", BatchNumber: "OFFLINE-RAW"}}}, 201)
	var original stockDocument
	check(t, operator.call("GET", "/documents/"+source.ID, nil, nil), 200, &original)
	var snapshot syncPage
	check(t, reader.call("GET", "/sync", nil, nil), 200, &snapshot)
	legacyScope := url.Values{"after": {snapshot.Cursor}, "scope": {"admin/"}}
	check(t, reader.call("GET", "/sync?"+legacyScope.Encode(), nil, nil), 409, nil)

	recorded := timestamp(time.Now())
	issue := posting{Type: "shipment", WarehouseID: warehouse.ID, BusinessDate: original.BusinessDate,
		ClientDocumentID: "72acb5ca-2011-4db6-8ea6-782d7a16b481", Number: "CK-A001-A002-A003-A004", ClientRecordedAt: recorded,
		Production: &productionPosting{OutputSKUID: output.ID}, Lines: []postingLine{{SourceLineID: original.Lines[0].ID, Quantity: "1"}}}
	finish := posting{Type: "receipt", WarehouseID: warehouse.ID, BusinessDate: original.BusinessDate,
		ClientDocumentID: "72acb5ca-2011-4db6-8ea6-782d7a16b482", Number: "RK-A001-A002-A003-A004", ClientRecordedAt: recorded,
		Production: &productionPosting{IssueID: issue.ClientDocumentID, ProcessingCost: "2"},
		Lines:      []postingLine{{SKUID: output.ID, Quantity: "1", Serial: "F1"}, {SKUID: output.ID, Quantity: "1", Serial: "F2"}}}
	headers := map[string]string{"Idempotency-Key": "offline-finish", "X-SwiftERP-Sync-Cursor": snapshot.Cursor}
	check(t, operator.call("POST", "/documents", finish, headers), 409, nil)
	headers["Idempotency-Key"] = "offline-issue"
	var issued, finished, repeated writeResult
	check(t, operator.call("POST", "/documents", issue, headers), 201, &issued)
	headers["Idempotency-Key"] = "offline-finish"
	check(t, operator.call("POST", "/documents", finish, headers), 201, &finished)
	headers["Idempotency-Key"] = "offline-finish-replay"
	check(t, reader.call("POST", "/documents", finish, headers), 201, &repeated)
	if finished.ID != repeated.ID || finished.Number != finish.Number {
		t.Fatal("offline completion was posted again")
	}
	query := url.Values{"after": {snapshot.Cursor}, "scope": {snapshot.Scope}}
	var delta syncPage
	check(t, reader.call("GET", "/sync?"+query.Encode(), nil, nil), 200, &delta)
	var confirmedIssue, confirmedFinish stockDocument
	var removed bool
	for _, record := range delta.Records {
		if record.Kind == "inventory" && record.ID == original.Lines[0].ID {
			removed = string(record.Data) == "null"
		}
		if record.Kind != "documents" {
			continue
		}
		switch record.ID {
		case issued.ID:
			if err := json.Unmarshal(record.Data, &confirmedIssue); err != nil {
				t.Fatal(err)
			}
		case finished.ID:
			if err := json.Unmarshal(record.Data, &confirmedFinish); err != nil {
				t.Fatal(err)
			}
		}
	}
	if !removed || confirmedIssue.ProductionReceiptID != finished.ID || confirmedFinish.ProductionIssueID != issued.ID ||
		confirmedFinish.ClientDocumentID != finish.ClientDocumentID || confirmedFinish.ProductionCost != "12.01" {
		t.Fatalf("unconfirmed production: %+v %+v", confirmedIssue, confirmedFinish)
	}
	line1, line2 := confirmedFinish.Lines[0], confirmedFinish.Lines[1]
	if line1.BatchNumber != line2.BatchNumber || line1.BatchNumber == "" || line1.StockValueChange != "6.01" ||
		line2.StockValueChange != "6.00" || line1.Serial != "F1" || line2.Serial != "F2" {
		t.Fatalf("bad serial allocations: %+v %+v", line1, line2)
	}
}
