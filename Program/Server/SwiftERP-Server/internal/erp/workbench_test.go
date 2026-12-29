package erp

import (
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

func TestFinancePresetsUseOrganizationDate(t *testing.T) {
	now := time.Date(2024, time.February, 29, 16, 0, 0, 0, time.UTC)
	for preset, from := range map[string]string{"today": "2024-03-01", "month": "2024-03-01", "year": "2024-01-01"} {
		req := httptest.NewRequest("GET", "/finance?period="+preset, nil)
		got, err := financePeriod(req, principal{Timezone: "Asia/Shanghai"}, now)
		if err != nil || got.From != from || got.To != "2024-03-01" || got.Today != got.To {
			t.Fatalf("%s: %+v (%v)", preset, got, err)
		}
	}
}

func TestWorkbenchAndFinanceLedgers(t *testing.T) {
	db, _ := testDatabase(t)
	app := client{handler: NewHandler(db, "https://erp.example.test", true, ServerOptions{})}
	admin := webLoginForTest(t, app, "owner")
	warehouse := mutation(t, admin, "/warehouses", "workbench-warehouse", map[string]string{"name": "北仓"}, 201)
	other := mutation(t, admin, "/warehouses", "workbench-other-warehouse", map[string]string{"name": "南仓"}, 201)
	mutation(t, admin, "/users", "workbench-viewer", map[string]string{"username": "reader", "name": "只读成员",
		"role": "viewer", "warehouseId": warehouse.ID, "password": testPassword}, 201)
	reader := loginForTest(t, app, "reader")

	vendor := mutation(t, admin, "/suppliers", "workbench-supplier", supplierInput{Name: "测试供应商"}, 201)
	sku := mutation(t, admin, "/products", "workbench-product", productInput{Name: "计价件", Unit: "件", Variants: []variantInput{{}}}, 201)
	const receiptDate, saleDate = "2024-12-31", "2025-01-01"
	receive := func(key, warehouse, date, quantity, price string) writeResult {
		return mutation(t, admin, "/documents", key, posting{
			Type: "receipt", WarehouseID: warehouse, SupplierID: vendor.ID, BusinessDate: date,
			Lines: []postingLine{{SKUID: sku.ID, Quantity: quantity, UnitPrice: price}},
		}, 201)
	}
	receipt := receive("workbench-receipt", warehouse.ID, receiptDate, "5", "20")
	unpriced := receive("workbench-unpriced", warehouse.ID, saleDate, "3", "")
	hidden := receive("workbench-hidden", other.ID, saleDate, "3", "80")
	ship := func(key, source, price string) writeResult {
		var row stockDocument
		check(t, reader.call("GET", "/documents/"+source, nil, nil), 200, &row)
		return mutation(t, admin, "/documents", key, posting{
			Type: "shipment", WarehouseID: warehouse.ID, BusinessDate: saleDate,
			Lines: []postingLine{{SourceLineID: row.Lines[0].ID, Quantity: "2", UnitPrice: price}},
		}, 201)
	}
	sale := ship("workbench-sale", receipt.ID, "35")
	ship("workbench-incomplete", unpriced.ID, "7")
	reversal := mutation(t, admin, "/documents/"+sale.ID+"/reverse", "workbench-sale-reversal", map[string]string{"note": "原单更正"}, 201)

	payPath := "/documents/" + receipt.ID + "/payments"
	partial := mutation(t, admin, payPath, "workbench-payment", paymentInput{Amount: "25", Method: "cash", Reference: "cash-test"}, 201)
	mutation(t, admin, payPath+"/"+partial.ID+"/reverse", "workbench-payment-reverse", map[string]string{"note": "重复登记"}, 201)
	mutation(t, admin, "/documents/"+hidden.ID+"/payments", "workbench-hidden-payment", paymentInput{Amount: "50", Method: "bank"}, 201)

	var overview struct {
		currentBalances
		Today    int
		Activity []dayActivity
		Recent   []recentDocument
	}
	check(t, reader.call("GET", "/summary", nil, nil), 200, &overview)
	if overview.StockValue != "100.00" || overview.Stocked != 2 || overview.UnpricedBalances != 1 ||
		overview.Outstanding != "100.00" || overview.OutstandingDocuments != 1 || overview.Today != 1 ||
		len(overview.Activity) != 7 || overview.Activity[6].Reversals != 1 || len(overview.Recent) != 5 || overview.Recent[0].ID != reversal.ID {
		t.Fatalf("scoped workbench: %+v", overview)
	}

	check(t, reader.call("GET", "/summary?trendDays=30", nil, nil), 200, &overview)
	if len(overview.Activity) != 30 {
		t.Fatalf("30 day workbench window: %d", len(overview.Activity))
	}
	today := overview.Activity[29]
	if today.ReceiptAmount != "0.00" || today.ShipmentAmount != "-70.00" || today.PaymentAmount != "0.00" {
		t.Fatalf("workbench amount trend: %+v", today)
	}
	check(t, reader.call("GET", "/summary?trendDays=14", nil, nil), 422, nil)

	const reportScope = "/finance?from=" + receiptDate + "&to=2025-02-03"
	var byMonth financeReport
	check(t, reader.call("GET", reportScope+"&groupBy=month", nil, nil), 200, &byMonth)
	months := byMonth.Periods
	if len(months) != 3 || months[0].From != receiptDate || months[0].To != receiptDate || months[0].Receipts != "100.00" ||
		months[1].Shipments != "84.00" || months[1].ShipmentCost != "40.00" || months[1].IncompleteShipments != 1 ||
		months[1].GrossProfit != "" || months[1].UnpricedReceipts != 1 || months[2].To != "2025-02-03" || months[2].GrossProfit != "0.00" ||
		byMonth.Totals.Shipments != "84.00" || byMonth.Outstanding != overview.Outstanding || len(byMonth.Days) != 0 {
		t.Fatalf("monthly reconciliation: %+v", byMonth)
	}
	var byYear financeReport
	check(t, reader.call("GET", reportScope+"&groupBy=year", nil, nil), 200, &byYear)
	if len(byYear.Periods) != 2 || byYear.Periods[1].From != saleDate || byYear.Periods[1].To != "2025-02-03" || byYear.Totals != byMonth.Totals {
		t.Fatalf("yearly reconciliation: %+v", byYear)
	}
	var legacy financeReport
	check(t, reader.call("GET", "/finance?from="+saleDate+"&to="+saleDate, nil, nil), 200, &legacy)
	if len(legacy.Days) != 1 || legacy.Days[0].Date != saleDate || len(legacy.Periods) != 0 {
		t.Fatalf("daily response: %+v", legacy)
	}
	check(t, reader.call("GET", "/finance?period=month&from="+receiptDate, nil, nil), 422, nil)
	check(t, reader.call("GET", "/finance?groupBy=day&from=2023-01-01&to=2024-01-03", nil, nil), 422, nil)

	movements := "/finance/movements?type=shipment&from=" + saleDate + "&limit=1&q=" + url.QueryEscape(sku.Number)
	var first page[financialMovement]
	check(t, reader.call("GET", movements, nil, nil), 200, &first)
	if len(first.Items) != 1 || first.Items[0].DocumentID != reversal.ID || first.Items[0].Status != "reversal" ||
		first.Items[0].Quantity != "2" || first.Items[0].Amount != "-70.00" || first.Items[0].ShipmentCost != "-40.00" || first.NextCursor == "" {
		t.Fatalf("reversal in movements: %+v", first)
	}
	var rest page[financialMovement]
	check(t, reader.call("GET", movements+"&after="+first.NextCursor, nil, nil), 200, &rest)
	if len(rest.Items) != 1 || rest.Items[0].ShipmentCost != "" || rest.Items[0].Quantity != "-2" || rest.NextCursor == "" {
		t.Fatalf("unpriced movement on next page: %+v", rest)
	}
	check(t, reader.call("GET", movements+"&after="+rest.NextCursor, nil, nil), 200, &rest)
	if len(rest.Items) != 1 || rest.Items[0].DocumentID != sale.ID || rest.Items[0].Status != "reversed" {
		t.Fatalf("original shipment: %+v", rest)
	}

	var payments page[financialPayment]
	check(t, reader.call("GET", "/finance/payments?period=today&supplierId="+vendor.ID, nil, nil), 200, &payments)
	if len(payments.Items) != 2 || payments.Items[0].Amount != "-25.00" || payments.Items[0].DocumentID != receipt.ID ||
		payments.Items[0].Status != "reversal" || payments.Items[1].Status != "reversed" ||
		payments.Items[0].SettlementNumber != payments.Items[1].SettlementNumber {
		t.Fatalf("scoped payment history: %+v", payments)
	}
	for _, path := range []string{"/summary", "/finance", "/finance/movements", "/finance/payments"} {
		check(t, reader.call("GET", path+"?warehouseId="+other.ID, nil, nil), 403, nil)
	}
}
