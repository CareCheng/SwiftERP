package erp

import (
	"strings"
	"testing"
)

func TestCatalogAndSupplierSettlement(t *testing.T) {
	db, _ := testDatabase(t)
	app := client{handler: NewHandler(db, "https://erp.example.test", true, ServerOptions{})}
	admin := webLoginForTest(t, app, "owner")
	warehouse := mutation(t, admin, "/warehouses", "address-warehouse", map[string]string{"name": "收货仓", "address": "华南路 8 号"}, 201)
	if !strings.HasPrefix(warehouse.Number, "WH") || len(warehouse.Number) != 14 {
		t.Fatalf("warehouse code: %q", warehouse.Number)
	}
	var warehouses page[struct{ Code, Address string }]
	check(t, admin.call("GET", "/warehouses?q=8", nil, nil), 200, &warehouses)
	if len(warehouses.Items) != 1 || warehouses.Items[0].Address != "华南路 8 号" {
		t.Fatalf("warehouse search: %+v", warehouses)
	}

	const code = "https://example.invalid/收款?payload=Aa%2B%2F&v=01"
	vendorInput := supplierInput{Name: "东城供货",
		ReceivingAccounts: []receivingAccount{{Method: "alipay", Name: "测试商户", Account: "owner@example.invalid", QR: code, Default: true}}}
	vendor := mutation(t, admin, "/suppliers", "settlement-vendor", vendorInput, 201)
	if !strings.HasPrefix(vendor.Number, "SUP") {
		t.Fatalf("vendor code: %q", vendor.Number)
	}
	accountPath := "/suppliers/" + vendor.ID + "/receiving-accounts"
	var profile receivingDetails
	check(t, admin.call("GET", accountPath, nil, nil), 200, &profile)
	if len(profile.Accounts) != 1 || profile.Accounts[0].QR != code || profile.Version != 1 {
		t.Fatalf("profile: %+v", profile)
	}
	response := admin.call("GET", "/suppliers", nil, nil)
	if strings.Contains(response.Body.String(), code) || strings.Contains(response.Body.String(), "receivingAccounts") {
		t.Fatal("directory response leaked payment details")
	}
	mutation(t, admin, "/users", "settlement-reader", map[string]string{
		"username": "reader", "name": "只读", "role": "viewer", "password": testPassword, "warehouseId": warehouse.ID,
	}, 201)
	reader := loginForTest(t, app, "reader")
	check(t, reader.call("GET", accountPath, nil, nil), 403, nil)

	catalog := productInput{Name: "手持终端", Unit: "台", SerialLabel: "SN", ProductBarcode: "GENERIC", Variants: []variantInput{
		{Specification: "黑色 / 256 GB", Barcode: "BLACK"},
		{Specification: "蓝色 / 512 GB", Barcode: "BLUE"},
	}}
	sku := mutation(t, admin, "/products", "variant-product", catalog, 201)
	var matches page[product]
	check(t, admin.call("GET", "/products?barcode=GENERIC", nil, nil), 200, &matches)
	if len(matches.Items) != 2 || matches.Items[0].ProductID != matches.Items[1].ProductID {
		t.Fatalf("common barcode: %+v", matches)
	}
	check(t, admin.call("GET", "/products?barcode=BLUE", nil, nil), 200, &matches)
	if len(matches.Items) != 1 || matches.Items[0].ID == sku.ID || matches.Items[0].Specification != "蓝色 / 512 GB" {
		t.Fatalf("variant barcode: %+v", matches)
	}
	secondSKU := matches.Items[0].ID
	postReceipt := func(key, variant, serial, price string) writeResult {
		return mutation(t, admin, "/documents", key, posting{Type: "receipt", WarehouseID: warehouse.ID, SupplierID: vendor.ID,
			Lines: []postingLine{{SKUID: variant, Serial: serial, Quantity: "1", UnitPrice: price}}}, 201)
	}
	first := postReceipt("variant-first", sku.ID, "SN-BLACK", "21.00")
	second := postReceipt("variant-second", secondSKU, "SN-BLUE", "35.10")
	unpriced := postReceipt("variant-unpriced", secondSKU, "SN-NEW", "")
	var firstDoc stockDocument
	check(t, admin.call("GET", "/documents/"+first.ID, nil, nil), 200, &firstDoc)
	if !strings.Contains(firstDoc.Lines[0].Name, "黑色 / 256 GB") {
		t.Fatal("receipt lost its posted specification")
	}

	arg := settlementInput{SupplierID: vendor.ID, WarehouseID: warehouse.ID, DocumentIDs: []string{second.ID, first.ID},
		Amount: "30.00", Method: "alipay", Reference: "AUDIT-990", SupplierVersion: profile.Version}
	index := 0
	arg.AccountIndex = &index
	const path = "/finance/settlements"
	check(t, reader.call("POST", path, arg, nil), 403, nil)

	bad := arg
	bad.DocumentIDs = []string{first.ID, unpriced.ID}
	mutation(t, admin, path, "batch-incomplete", bad, 409)
	bad = arg
	bad.SupplierVersion++
	mutation(t, admin, path, "batch-outdated-profile", bad, 409)

	if _, err := db.Exec(`CREATE TRIGGER fail_batch BEFORE INSERT ON supplier_payments
		WHEN NEW.amount=900 BEGIN SELECT RAISE(ABORT,'fixture rollback'); END`); err != nil {
		t.Fatal(err)
	}
	mutation(t, admin, path, "batch-write-once", arg, 500)
	check(t, admin.call("GET", "/documents/"+first.ID, nil, nil), 200, &firstDoc)
	if firstDoc.Paid != "0.00" {
		t.Fatal("partial payment survived failed settlement")
	}
	if _, err := db.Exec("DROP TRIGGER fail_batch"); err != nil {
		t.Fatal(err)
	}

	settlement := mutation(t, admin, path, "batch-write-once", arg, 201)
	arg.DocumentIDs = []string{first.ID, second.ID}
	retry := mutation(t, admin, path, "batch-write-once", arg, 201)
	if retry != settlement {
		t.Fatalf("duplicate settlement: %+v / %+v", settlement, retry)
	}
	var payments page[payment]
	check(t, admin.call("GET", "/documents/"+first.ID+"/payments", nil, nil), 200, &payments)
	if len(payments.Items) != 1 || payments.Items[0].Amount != "21.00" || payments.Items[0].SettlementNumber != settlement.Number {
		t.Fatalf("first allocation: %+v", payments)
	}
	check(t, admin.call("GET", "/documents/"+second.ID+"/payments", nil, nil), 200, &payments)
	if len(payments.Items) != 1 || payments.Items[0].Amount != "9.00" {
		t.Fatalf("second allocation: %+v", payments)
	}
	arg.Amount, arg.DocumentIDs = "1.00", []string{second.ID}
	mutation(t, admin, path, "different-key-same-reference", arg, 409)
}
