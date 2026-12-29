package erp

import (
	"context"
	"database/sql"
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

func (m *financialAmounts) add(other financialAmounts) {
	m.receipts += other.receipts
	m.shipments += other.shipments
	m.cost += other.cost
	m.payments += other.payments
	m.unpricedReceipts += other.unpricedReceipts
	m.incompleteShipments += other.incompleteShipments
}

type businessPeriod struct {
	Currency  string `json:"currency"`
	From      string `json:"from"`
	To        string `json:"to"`
	Today     string `json:"today"`
	Timezone  string `json:"timezone"`
	UpdatedAt string `json:"updatedAt"`
}

func financePeriod(r *http.Request, p principal, now time.Time) (businessPeriod, error) {
	from, to, err := dateRange(r)
	if err != nil {
		return businessPeriod{}, err
	}
	today, err := orgDate(now, p)
	if err != nil {
		return businessPeriod{}, err
	}
	preset := r.URL.Query().Get("period")
	if preset != "" && (from != "" || to != "") {
		return businessPeriod{}, invalid("请选择预设期间或输入起止日期")
	}
	switch preset {
	case "":
		if to == "" {
			to = today
		}
		if from == "" {
			from = to
		}
	case "today":
		from, to = today, today
	case "month":
		from, to = today[:7]+"-01", today
	case "year":
		from, to = today[:4]+"-01-01", today
	default:
		return businessPeriod{}, invalid("期间选项无效")
	}
	if from > to {
		return businessPeriod{}, invalid("结束日期须在开始日期当日或之后")
	}
	return businessPeriod{Currency: currency, From: from, To: to, Today: today, Timezone: p.Timezone, UpdatedAt: timestamp(now)}, nil
}

type currentBalances struct {
	StockValue           string `json:"stockValue"`
	Stocked              int    `json:"stocked"`
	UnpricedBalances     int    `json:"unpricedBalances"`
	Outstanding          string `json:"outstanding"`
	OutstandingDocuments int    `json:"outstandingDocuments"`
}

func scopedBalances(ctx context.Context, tx *sql.Tx, p principal, scope listQuery) (currentBalances, error) {
	var result currentBalances
	var stockValue, outstanding int64
	args := warehouseScope(p, scope)
	err := tx.QueryRowContext(ctx, `SELECT COUNT(DISTINCT l.batch_id||d.warehouse_id),COALESCE(SUM(b.stock_value),0),
		COUNT(DISTINCT CASE WHEN NOT l.cost_known THEN l.batch_id||d.warehouse_id END)
		FROM inventory_lots b JOIN stock_lines l ON l.id=b.receipt_line_id JOIN stock_documents d ON d.id=l.document_id
		WHERE d.org_id=? AND (?='' OR d.warehouse_id=?) AND b.quantity>0`, args...).
		Scan(&result.Stocked, &stockValue, &result.UnpricedBalances)
	if err != nil {
		return result, err
	}
	err = tx.QueryRowContext(ctx, `SELECT COUNT(*),COALESCE(SUM(balance),0) FROM (
		SELECT `+outstandingAmount+` AS balance FROM stock_documents d WHERE d.org_id=? AND (?='' OR d.warehouse_id=?)
		AND `+payableCondition+` AND d.amount IS NOT NULL) WHERE balance>0`, args...).
		Scan(&result.OutstandingDocuments, &outstanding)
	result.StockValue, result.Outstanding = decimalMoney(stockValue), decimalMoney(outstanding)
	return result, err
}

type financialPeriod struct {
	financialDay
	From string `json:"from"`
	To   string `json:"to"`
}

type financeReport struct {
	businessPeriod
	currentBalances
	Totals  financialDay      `json:"totals"`
	Days    []financialDay    `json:"days,omitempty"`
	Periods []financialPeriod `json:"periods,omitempty"`
}

func (a *app) finance(w http.ResponseWriter, r *http.Request, _ principal, auth authentication) error {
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
	period, err := financePeriod(r, p, time.Now())
	if err != nil {
		return err
	}
	group := r.URL.Query().Get("groupBy")
	first, _ := time.Parse(time.DateOnly, period.From)
	last, _ := time.Parse(time.DateOnly, period.To)
	// Limits count calendar buckets, including partial buckets at either end.
	switch group {
	case "", "day":
		if last.After(first.AddDate(0, 0, 365)) {
			return invalid("按日统计请选择不超过 366 天的日期范围")
		}
	case "month":
		if (last.Year()-first.Year())*12+int(last.Month()-first.Month()) >= 120 {
			return invalid("按月统计请选择不超过 120 个自然月的日期范围")
		}
	case "year", "total":
		if last.Year()-first.Year() >= 30 {
			return invalid("请选择不超过 30 个自然年的日期范围")
		}
	default:
		return invalid("统计粒度无效")
	}
	balances, err := scopedBalances(ctx, tx, p, scope)
	if err != nil {
		return err
	}
	report := financeReport{businessPeriod: period, currentBalances: balances}
	days, totals, err := readFinancialAmounts(ctx, tx, p, scope, period)
	if err != nil {
		return err
	}
	report.Totals = totals.format("")
	if group == "" {
		for date := first; !date.After(last); date = date.AddDate(0, 0, 1) {
			day := date.Format(time.DateOnly)
			report.Days = append(report.Days, days[day].format(day))
		}
	} else if group != "total" {
		for start := first; !start.After(last); {
			next := nextFinancialBucket(start, group)
			end := next.AddDate(0, 0, -1)
			if end.After(last) {
				end = last
			}
			var amounts financialAmounts
			for date := start; !date.After(end); date = date.AddDate(0, 0, 1) {
				amounts.add(days[date.Format(time.DateOnly)])
			}
			from, to := start.Format(time.DateOnly), end.Format(time.DateOnly)
			report.Periods = append(report.Periods, financialPeriod{financialDay: amounts.format(from), From: from, To: to})
			start = next
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	send(w, 200, report)
	return nil
}

func nextFinancialBucket(date time.Time, group string) time.Time {
	switch group {
	case "year":
		return time.Date(date.Year()+1, time.January, 1, 0, 0, 0, 0, time.UTC)
	case "month":
		return time.Date(date.Year(), date.Month()+1, 1, 0, 0, 0, 0, time.UTC)
	default:
		return date.AddDate(0, 0, 1)
	}
}

func readFinancialAmounts(ctx context.Context, tx *sql.Tx, p principal, scope listQuery, period businessPeriod) (map[string]financialAmounts, financialAmounts, error) {
	var totals financialAmounts
	rows, err := tx.QueryContext(ctx, `WITH scope(org_id,warehouse_id,date_from,date_to) AS (VALUES(?,?,?,?)),
		movements AS (
			SELECT d.business_date AS day, COALESCE(original.type,d.type) AS kind,l.amount,l.value_delta,l.cost_known
			FROM stock_documents d JOIN stock_lines l ON l.document_id=d.id JOIN scope f ON d.org_id=f.org_id
			LEFT JOIN stock_documents original ON original.id=d.reverses_id
			WHERE (f.warehouse_id='' OR d.warehouse_id=f.warehouse_id) AND d.business_date BETWEEN f.date_from AND f.date_to
			AND COALESCE(original.production_sku_id,d.production_sku_id,original.production_issue_id,d.production_issue_id) IS NULL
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
		FROM entries GROUP BY day`, p.OrgID, scope.warehouse, period.From, period.To)
	if err != nil {
		return nil, totals, err
	}
	defer rows.Close()
	days := make(map[string]financialAmounts)
	for rows.Next() {
		var day string
		var amounts financialAmounts
		if err := rows.Scan(&day, &amounts.receipts, &amounts.shipments, &amounts.cost, &amounts.payments,
			&amounts.unpricedReceipts, &amounts.incompleteShipments); err != nil {
			return nil, totals, err
		}
		days[day] = amounts
		totals.add(amounts)
	}
	return days, totals, rows.Err()
}
