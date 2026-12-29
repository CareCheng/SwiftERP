package erp

import (
	"database/sql"
	"net/http"
	"time"
)

type dayActivity struct {
	Date           string `json:"date"`
	Receipts       int    `json:"receipts"`
	Shipments      int    `json:"shipments"`
	Reversals      int    `json:"reversals"`
	ReceiptAmount  string `json:"receiptAmount"`
	ShipmentAmount string `json:"shipmentAmount"`
	PaymentAmount  string `json:"paymentAmount"`
}

type recentDocument struct {
	ID           string `json:"id"`
	Number       string `json:"number"`
	Type         string `json:"type"`
	BusinessDate string `json:"businessDate"`
	Warehouse    string `json:"warehouse"`
	Supplier     string `json:"supplier"`
	Amount       string `json:"amount"`
	Reversed     bool   `json:"reversed"`
}

func (a *app) summary(w http.ResponseWriter, r *http.Request, _ principal, auth authentication) error {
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
	scope, err := listInput(r, p)
	if err != nil {
		return err
	}
	window := 7
	switch r.URL.Query().Get("trendDays") {
	case "", "7":
	case "30":
		window = 30
	default:
		return invalid("工作台趋势请选择最近 7 或 30 个业务日")
	}
	now := time.Now()
	today, err := orgDate(now, p)
	if err != nil {
		return err
	}
	day, _ := time.Parse(time.DateOnly, today)
	first := day.AddDate(0, 0, 1-window)
	period := businessPeriod{From: first.Format(time.DateOnly), To: today}
	balances, err := scopedBalances(ctx, tx, p, scope)
	if err != nil {
		return err
	}
	result := struct {
		currentBalances
		Products     int              `json:"products"`
		Warehouses   int              `json:"warehouses"`
		Today        int              `json:"today"`
		BusinessDate string           `json:"businessDate"`
		Currency     string           `json:"currency"`
		UpdatedAt    string           `json:"updatedAt"`
		Activity     []dayActivity    `json:"activity"`
		Recent       []recentDocument `json:"recent"`
	}{currentBalances: balances, BusinessDate: today, Currency: currency, UpdatedAt: timestamp(now), Recent: make([]recentDocument, 0)}
	err = tx.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM skus WHERE org_id=?),
		(SELECT COUNT(*) FROM warehouses WHERE org_id=? AND (?='' OR id=?))`, p.OrgID, p.OrgID, scope.warehouse, scope.warehouse).
		Scan(&result.Products, &result.Warehouses)
	if err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT business_date,SUM(type='receipt'),SUM(type='shipment'),SUM(type='reversal')
		FROM stock_documents WHERE org_id=? AND (?='' OR warehouse_id=?) AND business_date BETWEEN ? AND ?
		GROUP BY business_date`, append(warehouseScope(p, scope), first.Format(time.DateOnly), today)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	days := make(map[string]dayActivity)
	for rows.Next() {
		var day dayActivity
		if err := rows.Scan(&day.Date, &day.Receipts, &day.Shipments, &day.Reversals); err != nil {
			return err
		}
		days[day.Date] = day
	}
	if err := rows.Err(); err != nil {
		return err
	}
	amounts, _, err := readFinancialAmounts(ctx, tx, p, scope, period)
	if err != nil {
		return err
	}
	result.Activity = make([]dayActivity, 0, window)
	for offset := range window {
		date := first.AddDate(0, 0, offset).Format(time.DateOnly)
		day := days[date]
		day.Date = date
		day.ReceiptAmount = decimalMoney(amounts[date].receipts)
		day.ShipmentAmount = decimalMoney(amounts[date].shipments)
		day.PaymentAmount = decimalMoney(amounts[date].payments)
		result.Activity = append(result.Activity, day)
	}
	current := days[today]
	result.Today = current.Receipts + current.Shipments + current.Reversals
	recent, err := tx.QueryContext(ctx, `SELECT d.id,d.number,d.type,d.business_date,w.name,d.supplier_name,d.amount,
		EXISTS(SELECT 1 FROM stock_documents rev WHERE rev.reverses_id=d.id)
		FROM stock_documents d JOIN warehouses w ON w.id=d.warehouse_id
		WHERE d.org_id=? AND (?='' OR d.warehouse_id=?) ORDER BY d.id DESC LIMIT 6`, warehouseScope(p, scope)...)
	if err != nil {
		return err
	}
	defer recent.Close()
	for recent.Next() {
		var row recentDocument
		var amount sql.NullInt64
		if err := recent.Scan(&row.ID, &row.Number, &row.Type, &row.BusinessDate, &row.Warehouse, &row.Supplier, &amount, &row.Reversed); err != nil {
			return err
		}
		row.Amount = nullableMoney(amount)
		result.Recent = append(result.Recent, row)
	}
	if err := recent.Err(); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	send(w, 200, result)
	return nil
}
