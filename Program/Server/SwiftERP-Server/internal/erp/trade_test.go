package erp

import (
	"context"
	"database/sql"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestTradeFlow(t *testing.T) {
	db, _ := testDatabase(t)
	app := client{handler: NewHandler(db, "https://erp.example.test", true, ServerOptions{})}
	admin := webLoginForTest(t, app, "owner")
	warehouse := mutation(t, admin, "/warehouses", "trade-warehouse", map[string]string{"name": "采购仓"}, 201)
	other := mutation(t, admin, "/warehouses", "trade-other-warehouse", map[string]string{"name": "其他仓"}, 201)
	mutation(t, admin, "/users", "trade-read-user", map[string]string{"username": "viewer", "name": "只读", "role": "viewer",
		"warehouseId": other.ID, "password": testPassword}, 201)
	viewer := loginForTest(t, app, "viewer")

	vendor := mutation(t, admin, "/suppliers", "trade-new-supplier", supplierInput{Name: "供应商测试", Contact: "联系人", Phone: "13910002000", CustomFields: []customField{{Name: "结账提醒", Type: "switch", Value: "true"}}}, 201)
	input := productInput{Name: "原商品名", Unit: "件", Variants: []variantInput{{}}, CustomFields: []customField{{Name: "材质", Type: "text", Value: "碳钢"}},
		ReceiptFields: []customField{{Name: "订单号", Type: "text", Value: "PO-010"}, {Name: "验收", Type: "select", Options: []string{"合格", "待验"}}}}
	product := mutation(t, admin, "/products", "trade-new-product", input, 201)
	var found page[struct{ Version int }]
	check(t, admin.call("GET", "/products?q=%E7%A2%B3%E9%92%A2", nil, nil), 200, &found)
	if len(found.Items) != 1 || found.Items[0].Version != 1 {
		t.Fatalf("custom field search: %v", found)
	}

	zone, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	yesterday := time.Now().In(zone).AddDate(0, 0, -1).Format(time.DateOnly)
	receipt := posting{Type: "receipt", WarehouseID: warehouse.ID, BusinessDate: yesterday, SupplierID: vendor.ID,
		Lines: []postingLine{{SKUID: product.ID, Quantity: "10", UnitPrice: "5.25", CustomFields: []customField{
			{Name: "快递单号", Type: "text", Value: "TRACK-20"}, {Name: "检验说明", Type: "text", Value: "<script>escape()</script>"},
		}}}}
	first := mutation(t, admin, "/documents", "trade-first-receipt", receipt, 201)
	var supplierSearch page[supplier]
	check(t, admin.call("GET", "/suppliers?q=1000200", nil, nil), 200, &supplierSearch)
	if len(supplierSearch.Items) != 1 || len(supplierSearch.Items[0].CustomFields) != 1 {
		t.Fatalf("supplier phone search: %+v", supplierSearch)
	}
	check(t, admin.call("PUT", "/suppliers/"+vendor.ID, supplierInput{Name: "供应商新名"},
		map[string]string{"If-Match": `"1"`, "Idempotency-Key": "trade-rename-supplier"}), 200, nil)
	input.Name = "新商品名"
	input.Variants[0].ID = product.ID
	headers := map[string]string{"If-Match": `"1"`, "Idempotency-Key": "trade-update-product"}
	check(t, admin.call("PUT", "/products/"+product.ID, input, headers), 200, nil)
	check(t, admin.call("PUT", "/products/"+product.ID, input, headers), 200, nil)
	headers["Idempotency-Key"] = "trade-product-edit-stale"
	check(t, admin.call("PUT", "/products/"+product.ID, input, headers), 412, nil)
	headers["If-Match"], headers["Idempotency-Key"], input.Unit = `"2"`, "trade-product-change-unit", "箱"
	check(t, admin.call("PUT", "/products/"+product.ID, input, headers), 409, nil)
	receipt.Lines[0].UnitPrice = "8.00"
	second := mutation(t, admin, "/documents", "trade-second-receipt", receipt, 201)
	getDoc := func(id string) stockDocument {
		var row stockDocument
		check(t, admin.call("GET", "/documents/"+id, nil, nil), 200, &row)
		return row
	}
	firstDoc := getDoc(first.ID)
	sale := posting{Type: "shipment", WarehouseID: warehouse.ID, BusinessDate: yesterday,
		Lines: []postingLine{{SourceLineID: firstDoc.Lines[0].ID, Quantity: "4", UnitPrice: "10.50"}}}
	shipment := mutation(t, admin, "/documents", "trade-sale-post", sale, 201)
	if doc := firstDoc; doc.Lines[0].Code != product.Number || doc.Lines[0].Name != "原商品名" || doc.Supplier != "供应商测试" ||
		doc.Amount != "52.50" || doc.Outstanding != "52.50" || len(doc.Lines[0].CustomFields) != 4 ||
		doc.Lines[0].CustomFields[0].Value != "PO-010" || doc.Lines[0].CustomFields[1].Value != "" {
		t.Fatalf("receipt snapshot: %+v", doc)
	}
	if doc := getDoc(shipment.ID); doc.Lines[0].StockValueChange != "-21.00" || doc.Amount != "42.00" ||
		doc.Lines[0].Code != product.Number || doc.Lines[0].SourceDocumentID != first.ID {
		t.Fatalf("shipment: %+v", doc)
	}

	var docs page[stockDocument]
	check(t, admin.call("GET", "/documents?q=TRACK-20&supplierId="+vendor.ID+"&type=receipt&from="+yesterday+"&to="+yesterday, nil, nil), 200, &docs)
	if len(docs.Items) != 2 || docs.Items[0].ID != second.ID {
		t.Fatalf("document filters: %+v", docs)
	}
	var suppliersByDate page[struct{ Outstanding string }]
	check(t, admin.call("GET", "/suppliers?from="+yesterday+"&to="+yesterday, nil, nil), 200, &suppliersByDate)
	if len(suppliersByDate.Items) != 1 || suppliersByDate.Items[0].Outstanding != "132.50" {
		t.Fatalf("supplier balance: %+v", suppliersByDate)
	}
	var printable struct{ HTML string }
	check(t, admin.call("GET", "/documents/"+first.ID+"/print", nil, nil), 200, &printable)
	if !strings.Contains(printable.HTML, "TRACK-20") || !strings.Contains(printable.HTML, "&lt;script&gt;") || strings.Contains(printable.HTML, "<script>") {
		t.Fatalf("print snapshot: %s", printable.HTML)
	}
	check(t, viewer.call("GET", "/documents/"+first.ID+"/print", nil, nil), 404, nil)
	check(t, viewer.call("GET", "/finance?warehouseId="+warehouse.ID, nil, nil), 403, nil)
	check(t, viewer.call("POST", "/documents/"+first.ID+"/payments", paymentInput{Method: "bank", Amount: "12.50"}, nil), 403, nil)

	paymentPath := "/documents/" + first.ID + "/payments"
	partial := mutation(t, admin, paymentPath, "trade-first-payment", paymentInput{Method: "bank", Amount: "12.50", Reference: "BANK-1"}, 201)
	retry := mutation(t, admin, paymentPath, "trade-first-payment", paymentInput{Method: "bank", Amount: "12.5", Reference: "BANK-1"}, 201)
	if partial != retry || getDoc(first.ID).Outstanding != "40.00" {
		t.Fatal("payment replay changed outstanding")
	}
	if _, err := db.Exec(`CREATE TRIGGER reject_trade_audit BEFORE INSERT ON audit_events WHEN NEW.action='supplier.payment.post'
		BEGIN SELECT RAISE(ABORT,'trade audit failure'); END`); err != nil {
		t.Fatal(err)
	}
	mutation(t, admin, paymentPath, "trade-test-rollback", paymentInput{Method: "bank", Amount: "20.00"}, 500)
	if getDoc(first.ID).Outstanding != "40.00" {
		t.Fatal("failed audit left a payment")
	}
	if _, err := db.Exec("DROP TRIGGER reject_trade_audit"); err != nil {
		t.Fatal(err)
	}

	results := make(chan int, 2)
	var wait sync.WaitGroup
	for _, key := range []string{"trade-concurrent-a", "trade-concurrent-b"} {
		wait.Go(func() {
			results <- admin.call("POST", paymentPath, paymentInput{Method: "bank", Amount: "40.00"}, map[string]string{"Idempotency-Key": key}).Code
		})
	}
	wait.Wait()
	close(results)
	counts := map[int]int{}
	for status := range results {
		counts[status]++
	}
	if counts[201] != 1 || counts[409] != 1 || getDoc(first.ID).Outstanding != "0.00" {
		t.Fatalf("concurrent payments: %v", counts)
	}
	mutation(t, admin, "/documents/"+first.ID+"/reverse", "trade-receipt-paid", map[string]string{"note": "测试"}, 409)
	mutation(t, admin, paymentPath+"/"+partial.ID+"/reverse", "trade-payment-reverse", map[string]string{"note": "更正"}, 201)
	if getDoc(first.ID).Outstanding != "12.50" {
		t.Fatal("payment reversal did not restore outstanding")
	}
	var payments page[payment]
	check(t, admin.call("GET", paymentPath, nil, nil), 200, &payments)
	if len(payments.Items) != 3 || payments.Items[0].Amount != "-12.50" || payments.Items[0].ReversesID != partial.ID {
		t.Fatalf("payment history: %+v", payments)
	}
	var report struct {
		StockValue, Outstanding string
		Totals                  financialDay
	}
	check(t, admin.call("GET", "/finance?from="+yesterday+"&warehouseId="+warehouse.ID, nil, nil), 200, &report)
	if report.StockValue != "111.50" || report.Outstanding != "92.50" || report.Totals.Receipts != "132.50" ||
		report.Totals.Shipments != "42.00" || report.Totals.ShipmentCost != "21.00" || report.Totals.GrossProfit != "21.00" ||
		report.Totals.Payments != "40.00" {
		t.Fatalf("financial report: %+v", report)
	}
	mutation(t, admin, "/documents/"+shipment.ID+"/reverse", "trade-sale-reverse", map[string]string{"note": "退回"}, 201)
	check(t, admin.call("GET", "/finance?from="+yesterday+"&warehouseId="+warehouse.ID, nil, nil), 200, &report)
	if report.StockValue != "132.50" || report.Totals.Shipments != "0.00" || report.Totals.GrossProfit != "0.00" {
		t.Fatalf("financial report after reversing sale: %+v", report)
	}
}

func TestSchemaRequiresFreshDevelopmentDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "other.sqlite3")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE TABLE retained(value TEXT); INSERT INTO retained VALUES('kept'); PRAGMA user_version=3"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if candidate, err := Open(path); err == nil {
		candidate.Close()
		t.Fatal("unexpected schema accepted")
	}
	if err := checkDatabase(context.Background(), path); err == nil {
		t.Fatal("unexpected schema accepted in settings")
	}
	db, err = sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var version int
	var value string
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != 3 {
		t.Fatalf("version changed: %v %d", err, version)
	}
	if err := db.QueryRow("SELECT value FROM retained").Scan(&value); err != nil || value != "kept" {
		t.Fatalf("data changed: %v %s", err, value)
	}
}

func TestBatchPostingAndLaterPricing(t *testing.T) {
	db, _ := testDatabase(t)
	admin := webLoginForTest(t, client{handler: NewHandler(db, "https://erp.example.test", true, ServerOptions{})}, "owner")
	w := mutation(t, admin, "/warehouses", "batch-warehouse", map[string]string{"name": "批次仓"}, 201)
	s := mutation(t, admin, "/suppliers", "batch-supplier", supplierInput{Name: "供货商"}, 201)
	a := mutation(t, admin, "/products", "batch-product-one", productInput{Name: "甲", Unit: "件",
		Variants: []variantInput{{Barcode: "A-123"}}, ReceiptFields: []customField{{Name: "来货日期", Type: "date"}}}, 201)
	b := mutation(t, admin, "/products", "batch-product-two", productInput{Name: "乙", Unit: "盒", Variants: []variantInput{{}},
		ReceiptFields: []customField{{Name: "验收", Type: "switch", Value: "false"}}}, 201)
	var products page[product]
	check(t, admin.call("GET", "/products?barcode=A-123", nil, nil), 200, &products)
	if len(products.Items) != 1 || products.Items[0].ID != a.ID {
		t.Fatalf("barcode exact match: %+v", products)
	}
	check(t, admin.call("GET", "/products?barcode=A-12", nil, nil), 200, &products)
	if len(products.Items) != 0 {
		t.Fatalf("barcode should not match a prefix: %+v", products)
	}
	in := mutation(t, admin, "/documents", "batch-receipt", posting{Type: "receipt", WarehouseID: w.ID, SupplierID: s.ID,
		Lines: []postingLine{{SKUID: a.ID, Quantity: "3"}, {SKUID: b.ID, Quantity: "4", UnitPrice: "2.50"}}}, 201)
	var receipt stockDocument
	check(t, admin.call("GET", "/documents/"+in.ID, nil, nil), 200, &receipt)
	if receipt.BusinessDate == "" || len(receipt.Lines) != 2 || receipt.Lines[0].CustomFields[0].Name != "来货日期" ||
		receipt.Lines[1].CustomFields[0].Value != "false" || receipt.Outstanding != "" {
		t.Fatalf("receipt: %+v", receipt)
	}
	aLine, bLine := receipt.Lines[0].ID, receipt.Lines[1].ID
	sale := posting{Type: "shipment", WarehouseID: w.ID, Lines: []postingLine{
		{SourceLineID: aLine, Quantity: "2", UnitPrice: "8"}, {SourceLineID: bLine, Quantity: "5"},
	}}
	mutation(t, admin, "/documents", "batch-blocked-ship", sale, 409)
	var stock page[balance]
	check(t, admin.call("GET", "/inventory?supplierId="+s.ID+"&skuId="+a.ID, nil, nil), 200, &stock)
	if len(stock.Items) != 1 || stock.Items[0].Quantity != "3" {
		t.Fatalf("partial shipment: %+v", stock)
	}
	sale.Lines[1].Quantity = "1"
	out := mutation(t, admin, "/documents", "batch-success-ship", sale, 201)
	mutation(t, admin, "/documents/"+in.ID+"/reverse", "batch-blocked-reversal", map[string]string{"note": "检查批次依赖"}, 409)
	patch := map[string]any{"reason": "补采购价", "lines": []amendmentLine{
		{ID: aLine, UnitPrice: "1.01", CustomFields: receipt.Lines[0].CustomFields}, {ID: bLine, UnitPrice: "2.50", CustomFields: receipt.Lines[1].CustomFields},
	}}
	headers := map[string]string{"Idempotency-Key": "batch-amend-price", "If-Match": `"1"`}
	check(t, admin.call("PUT", "/documents/"+in.ID, patch, headers), 200, nil)
	check(t, admin.call("PUT", "/documents/"+in.ID, patch, headers), 200, nil)
	headers["Idempotency-Key"] = "batch-amend-stale"
	check(t, admin.call("PUT", "/documents/"+in.ID, patch, headers), 412, nil)
	check(t, admin.call("GET", "/documents/"+in.ID, nil, nil), 200, &receipt)
	if receipt.Outstanding != "13.03" || receipt.Version != 2 || len(receipt.Amendments) != 1 {
		t.Fatalf("amendment: %+v", receipt)
	}
	var shipment stockDocument
	check(t, admin.call("GET", "/documents/"+out.ID, nil, nil), 200, &shipment)
	if shipment.Lines[0].StockValueChange != "-2.02" || !shipment.Lines[0].CostKnown || shipment.Lines[1].SourceDocumentID != in.ID {
		t.Fatalf("revalued shipment: %+v", shipment)
	}
	patch = map[string]any{"reason": "补销售价", "lines": []amendmentLine{{ID: shipment.Lines[0].ID, UnitPrice: "8"}, {ID: shipment.Lines[1].ID, UnitPrice: "6.12"}}}
	headers["Idempotency-Key"] = "batch-amend-sale"
	check(t, admin.call("PUT", "/documents/"+out.ID, patch, headers), 200, nil)
	mutation(t, admin, "/documents/"+out.ID+"/reverse", "batch-reverse-shipment", map[string]string{"note": "检查回补"}, 201)
	check(t, admin.call("GET", "/inventory?supplierId="+s.ID+"&skuId="+a.ID, nil, nil), 200, &stock)
	if len(stock.Items) != 1 || stock.Items[0].Quantity != "3" || stock.Items[0].StockValue != "3.03" {
		t.Fatalf("reversal: %+v", stock)
	}
	mutation(t, admin, "/documents/"+in.ID+"/reverse", "batch-reverse-receipt", map[string]string{"note": "退回整单"}, 201)
	check(t, admin.call("GET", "/inventory", nil, nil), 200, &stock)
	if len(stock.Items) != 0 {
		t.Fatalf("reversed receipt still available: %+v", stock)
	}
}

func TestScanEntryFields(t *testing.T) {
	db, _ := testDatabase(t)
	admin := webLoginForTest(t, client{handler: NewHandler(db, "https://erp.example.test", true, ServerOptions{})}, "owner")
	warehouse := mutation(t, admin, "/warehouses", "scan-warehouse", map[string]string{"name": "扫码仓"}, 201)
	input := productInput{Name: "扫码商品", Unit: "件", Variants: []variantInput{{}},
		CustomFields:  []customField{{Name: "型号", Type: "text", Scan: true}},
		ReceiptFields: []customField{{Name: "快递单号", Type: "text", Scan: true}, {Name: "订单号", Type: "text"}}}
	item := mutation(t, admin, "/products", "scan-product-create", input, 201)
	for _, field := range []customField{{Name: "验收", Type: "switch"}, {Name: "到货", Type: "date"}, {Name: "等级", Type: "select", Options: []string{"甲"}}} {
		field.Scan = true
		rejected := input
		rejected.ReceiptFields = []customField{field}
		mutation(t, admin, "/products", "scan-reject-"+field.Type, rejected, 422)
	}
	profile := func() product {
		var row struct{ Item product }
		check(t, admin.call("GET", "/products/"+item.ID, nil, nil), 200, &row)
		return row.Item
	}
	if row := profile(); !reflect.DeepEqual(row.CustomFields, input.CustomFields) || !reflect.DeepEqual(row.ReceiptFields, input.ReceiptFields) {
		t.Fatalf("scan settings: %+v", row)
	}

	// Apps released before this setting omit it, so template fields follow the product.
	receipt := mutation(t, admin, "/documents", "scan-receipt-post", posting{Type: "receipt", WarehouseID: warehouse.ID,
		Lines: []postingLine{{SKUID: item.ID, Quantity: "1", CustomFields: []customField{
			{Name: "快递单号", Type: "text", Value: "SF-1001"}, {Name: "订单号", Type: "text", Value: "PO-1", Scan: true},
			{Name: "箱号", Type: "text", Value: "BOX-9", Scan: true}}}}}, 201)
	line := func() documentLine {
		var doc stockDocument
		check(t, admin.call("GET", "/documents/"+receipt.ID, nil, nil), 200, &doc)
		return doc.Lines[0]
	}
	posted := line()
	want := []customField{{Name: "快递单号", Type: "text", Value: "SF-1001", Scan: true}, {Name: "订单号", Type: "text", Value: "PO-1"},
		{Name: "箱号", Type: "text", Value: "BOX-9", Scan: true}}
	if !reflect.DeepEqual(posted.CustomFields, want) {
		t.Fatalf("receipt fields: %+v", posted.CustomFields)
	}

	input.Variants[0].ID, input.ReceiptFields[0].Scan = item.ID, false
	check(t, admin.call("PUT", "/products/"+item.ID, input, map[string]string{"If-Match": `"1"`, "Idempotency-Key": "scan-product-update"}), 200, nil)
	if row := profile(); row.ReceiptFields[0].Scan || !row.CustomFields[0].Scan {
		t.Fatalf("updated scan settings: %+v", row)
	}
	want[0].Value = "SF-1002"
	check(t, admin.call("PUT", "/documents/"+receipt.ID, map[string]any{"reason": "更正单号", "lines": []amendmentLine{{ID: posted.ID, CustomFields: want}}},
		map[string]string{"If-Match": `"1"`, "Idempotency-Key": "scan-receipt-amend"}), 200, nil)
	if fields := line().CustomFields; !reflect.DeepEqual(fields, want) {
		t.Fatalf("amended fields: %+v", fields)
	}
}

func TestSerialReceiptsAndSupplierStatement(t *testing.T) {
	db, _ := testDatabase(t)
	admin := webLoginForTest(t, client{handler: NewHandler(db, "https://erp.example.test", true, ServerOptions{})}, "owner")
	warehouse := mutation(t, admin, "/warehouses", "serial-warehouse", map[string]string{"name": "序列仓"}, 201)
	vendor := mutation(t, admin, "/suppliers", "serial-supplier", supplierInput{Name: "序列供应商"}, 201)
	input := productInput{Name: "设备", Unit: "台", Variants: []variantInput{{}}, SerialLabel: "设备 SN"}
	product := mutation(t, admin, "/products", "serial-sku-one", input, 201)
	retry := mutation(t, admin, "/products", "serial-sku-one", input, 201)
	other := mutation(t, admin, "/products", "serial-sku-two", productInput{Name: "配件", Unit: "件", Variants: []variantInput{{}}, SerialLabel: "独立条码"}, 201)
	var clock struct{ Today string }
	check(t, admin.call("GET", "/clock", nil, nil), 200, &clock)
	prefix := strings.ReplaceAll(clock.Today, "-", "")
	if retry != product || product.Number != prefix+"0001" || other.Number != prefix+"0002" {
		t.Fatalf("SKU sequence: %+v, %+v, %+v", product, retry, other)
	}
	mutation(t, admin, "/products", "serial-reject-old", map[string]string{"name": "旧", "unit": "件", "code": "OLD"}, 400)

	in := posting{Type: "receipt", WarehouseID: warehouse.ID, SupplierID: vendor.ID, BusinessDate: clock.Today,
		Lines: []postingLine{{SKUID: product.ID, Serial: "K-001", Quantity: "1", UnitPrice: "5.00"},
			{SKUID: product.ID, Serial: "K-002", Quantity: "1", UnitPrice: "5.00"}}}
	in.Lines[1].Serial = "K-001"
	mutation(t, admin, "/documents", "serial-duplicate-first", in, 409)
	in.Lines[1].Serial, in.Lines[1].Quantity = "K-002", "2"
	mutation(t, admin, "/documents", "serial-invalid-quantity", in, 422)
	in.Lines[1].Quantity = "1"
	receipt := mutation(t, admin, "/documents", "serial-post-first", in, 201)
	mutation(t, admin, "/documents/"+receipt.ID+"/payments", "serial-post-payment", paymentInput{Amount: "2.50", Method: "cash", BusinessDate: clock.Today}, 201)

	in.Lines = []postingLine{{SKUID: other.ID, Serial: "K-001", Quantity: "1", UnitPrice: "8.00"}}
	mutation(t, admin, "/documents", "serial-cross-sku", in, 409)
	in.Lines = []postingLine{{SKUID: product.ID, Serial: "K-003", Quantity: "1", UnitPrice: "8.00"},
		{SKUID: product.ID, Serial: "K-004", Quantity: "1"}}
	mutation(t, admin, "/documents", "serial-second-receipt", in, 201)
	in.Lines = []postingLine{{SKUID: product.ID, Serial: "K-005", Quantity: "1", UnitPrice: "13.00"}}
	reversed := mutation(t, admin, "/documents", "serial-reversed-receipt", in, 201)
	mutation(t, admin, "/documents/"+reversed.ID+"/reverse", "serial-reverse", map[string]string{"note": "录错"}, 201)

	var lots page[balance]
	check(t, admin.call("GET", "/inventory?q=K-001", nil, nil), 200, &lots)
	if len(lots.Items) != 1 || lots.Items[0].Serial != "K-001" {
		t.Fatalf("serial inventory lookup: %+v", lots)
	}
	shipment := posting{Type: "shipment", WarehouseID: warehouse.ID, Lines: []postingLine{{SourceLineID: lots.Items[0].ID, Quantity: "0.5"}}}
	mutation(t, admin, "/documents", "serial-fraction-out", shipment, 422)
	shipment.Lines[0].Quantity = "1"
	out := mutation(t, admin, "/documents", "serial-post-out", shipment, 201)
	var doc stockDocument
	check(t, admin.call("GET", "/documents/"+out.ID, nil, nil), 200, &doc)
	if len(doc.Lines) != 1 || doc.Lines[0].Serial != "K-001" || doc.Lines[0].SerialLabel != "设备 SN" || doc.Lines[0].SourceDocumentID != receipt.ID {
		t.Fatalf("shipment serial trace: %+v", doc)
	}

	path := "/finance/receipt-statement?supplierId=" + vendor.ID + "&from=" + clock.Today + "&to=" + clock.Today
	var statement receiptStatement
	check(t, admin.call("GET", path, nil, nil), 200, &statement)
	if statement.Documents != 2 || statement.Items != 1 || statement.Amount != "18.00" || statement.Paid != "2.50" ||
		statement.Outstanding != "7.50" || statement.Unpriced != 1 || len(statement.Lines) != 3 ||
		statement.Lines[1].Quantity != "2" || statement.Lines[1].Amount != "10.00" {
		t.Fatalf("supplier receipt statement: %+v", statement)
	}
	var preview map[string]string
	check(t, admin.call("GET", path+"&paper=continuous", nil, nil), 200, &preview)
	if !strings.Contains(preview["html"], "241mm 93mm") || !strings.Contains(preview["html"], "18.00") || strings.Contains(preview["html"], "K-001") {
		t.Fatalf("aggregated print preview: %v", preview)
	}
	otherWarehouse := mutation(t, admin, "/warehouses", "serial-other-wh", map[string]string{"name": "空仓"}, 201)
	mutation(t, admin, "/users", "serial-scoped-viewer", map[string]string{"username": "reader", "name": "受限", "role": "viewer",
		"warehouseId": otherWarehouse.ID, "password": testPassword}, 201)
	reader := loginForTest(t, admin, "reader")
	check(t, reader.call("GET", path+"&warehouseId="+warehouse.ID, nil, nil), 403, nil)
	check(t, reader.call("GET", path, nil, nil), 200, &statement)
	if statement.Documents != 0 || len(statement.Lines) != 0 {
		t.Fatalf("out-of-scope receipt data: %+v", statement)
	}
}
