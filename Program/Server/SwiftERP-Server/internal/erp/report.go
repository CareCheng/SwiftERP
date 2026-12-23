package erp

import (
	"net/http"
	"time"
)

type financialDay struct {
	Date                string `json:"date"`
	Receipts            string `json:"receipts"`
	Shipments           string `json:"shipments"`
	ShipmentCost        string `json:"shipmentCost"`
	GrossProfit         string `json:"grossProfit"`
	Payments            string `json:"payments"`
	UnpricedReceipts    int    `json:"unpricedReceipts"`
	IncompleteShipments int    `json:"incompleteShipments"`
}

type financialAmounts struct {
	receipts, shipments, cost, payments   int64
	unpricedReceipts, incompleteShipments int
}

func (m financialAmounts) format(date string) financialDay {
	day := financialDay{Date: date, Receipts: decimalMoney(m.receipts), Shipments: decimalMoney(m.shipments),
		ShipmentCost: decimalMoney(m.cost), Payments: decimalMoney(m.payments), UnpricedReceipts: m.unpricedReceipts,
		IncompleteShipments: m.incompleteShipments}
	if m.incompleteShipments == 0 {
		day.GrossProfit = decimalMoney(m.shipments - m.cost)
	}
	return day
}

func (a *app) finance(w http.ResponseWriter, r *http.Request, _ principal, auth authentication) error {
	from, to, err := dateRange(r)
	if err != nil {
		return err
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
	scope, err := listInput(r, p)
	if err != nil {
		return err
	}
	now := time.Now()
	today, err := orgDate(now, p)
	if err != nil {
		return err
	}
	if to == "" {
		to = today
	}
	if from == "" {
		from = to
	}
	first, _ := time.Parse(time.DateOnly, from)
	last, _ := time.Parse(time.DateOnly, to)
	if first.After(last) || last.After(first.AddDate(0, 0, 365)) {
		return invalid("财务统计请选择不超过 366 天的有效日期范围")
	}
	result := struct {
		Currency         string         `json:"currency"`
		From             string         `json:"from"`
		To               string         `json:"to"`
		Today            string         `json:"today"`
		Timezone         string         `json:"timezone"`
		UpdatedAt        string         `json:"updatedAt"`
		StockValue       string         `json:"stockValue"`
		UnpricedBalances int            `json:"unpricedBalances"`
		Outstanding      string         `json:"outstanding"`
		Totals           financialDay   `json:"totals"`
		Days             []financialDay `json:"days"`
	}{Currency: currency, From: from, To: to, Today: today, Timezone: p.Timezone, UpdatedAt: timestamp(now)}
	args := warehouseScope(p, scope)
	var value, outstanding int64
	err = tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(b.stock_value),0),COALESCE(SUM(b.quantity>0 AND NOT l.cost_known),0)
 FROM inventory_lots b JOIN stock_lines l ON l.id=b.receipt_line_id JOIN stock_documents d ON d.id=l.document_id
 WHERE d.org_id=? AND (?='' OR d.warehouse_id=?)`, args...).Scan(&value, &result.UnpricedBalances)
	if err != nil {
		return err
	}
	err = tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(`+outstandingAmount+`),0) FROM stock_documents d
		WHERE d.org_id=? AND (?='' OR d.warehouse_id=?) AND `+payableCondition, args...).Scan(&outstanding)
	if err != nil {
		return err
	}
	result.StockValue, result.Outstanding = decimalMoney(value), decimalMoney(outstanding)
	rows, err := tx.QueryContext(ctx, `WITH scope(org_id,warehouse_id,date_from,date_to) AS (VALUES(?,?,?,?)),
		movements AS (
			SELECT d.business_date AS day, COALESCE(original.type,d.type) AS kind,l.amount,l.value_delta,l.cost_known
			FROM stock_documents d JOIN stock_lines l ON l.document_id=d.id JOIN scope f ON d.org_id=f.org_id
			LEFT JOIN stock_documents original ON original.id=d.reverses_id
			WHERE (f.warehouse_id='' OR d.warehouse_id=f.warehouse_id) AND d.business_date BETWEEN f.date_from AND f.date_to
		),
		entries AS (
			SELECT day,
				CASE WHEN kind='receipt' THEN COALESCE(amount,0) ELSE 0 END AS inbound,
				CASE WHEN kind='shipment' THEN COALESCE(amount,0) ELSE 0 END AS outbound,
				CASE WHEN kind='shipment' THEN -value_delta ELSE 0 END AS cost,
				0 AS paid,
				kind='receipt' AND amount IS NULL AS missing_inbound,
				kind='shipment' AND (amount IS NULL OR NOT cost_known) AS missing_outbound
			FROM movements
			UNION ALL
			SELECT sp.business_date,0,0,0,sp.amount,0,0 FROM supplier_payments sp JOIN stock_documents d ON d.id=sp.document_id
			JOIN scope f ON d.org_id=f.org_id WHERE (f.warehouse_id='' OR d.warehouse_id=f.warehouse_id)
			AND sp.business_date BETWEEN f.date_from AND f.date_to
		)
		SELECT day,SUM(inbound),SUM(outbound),SUM(cost),SUM(paid),SUM(missing_inbound),SUM(missing_outbound)
		FROM entries GROUP BY day`, p.OrgID, scope.warehouse, from, to)
	if err != nil {
		return err
	}
	defer rows.Close()
	days := make(map[string]financialAmounts)
	var totals financialAmounts
	for rows.Next() {
		var day string
		var amounts financialAmounts
		if err := rows.Scan(&day, &amounts.receipts, &amounts.shipments, &amounts.cost, &amounts.payments,
			&amounts.unpricedReceipts, &amounts.incompleteShipments); err != nil {
			return err
		}
		days[day] = amounts
		totals.receipts += amounts.receipts
		totals.shipments += amounts.shipments
		totals.cost += amounts.cost
		totals.payments += amounts.payments
		totals.unpricedReceipts += amounts.unpricedReceipts
		totals.incompleteShipments += amounts.incompleteShipments
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for date := first; !date.After(last); date = date.AddDate(0, 0, 1) {
		day := date.Format(time.DateOnly)
		result.Days = append(result.Days, days[day].format(day))
	}
	result.Totals = totals.format("")
	if err := tx.Commit(); err != nil {
		return err
	}
	send(w, 200, result)
	return nil
}
