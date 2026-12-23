package erp

import (
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const quantityScale int64 = 1000
const maxMovement int64 = 1_000_000_000_000

var quantityPattern = regexp.MustCompile(`^[0-9]{1,10}(\.[0-9]{1,3})?$`)
var documentID = regexp.MustCompile(`^[0-9]{19}[a-f0-9]{32}$`)

func parseQuantity(value string) (int64, error) {
	if !quantityPattern.MatchString(value) {
		return 0, invalid("数量须为正数，最多三位小数")
	}
	whole, decimal, _ := strings.Cut(value, ".")
	units, _ := strconv.ParseInt(whole, 10, 64)
	fraction, _ := strconv.ParseInt((decimal + "000")[:3], 10, 64)
	quantity := units*quantityScale + fraction
	if quantity <= 0 || quantity > maxMovement {
		return 0, invalid("数量须大于零且不超过 1000000000")
	}
	return quantity, nil
}

func decimalQuantity(value int64) string {
	sign := ""
	if value < 0 {
		sign, value = "-", -value
	}
	result := sign + strconv.FormatInt(value/quantityScale, 10)
	if fraction := value % quantityScale; fraction != 0 {
		result += strings.TrimRight(fmt.Sprintf(".%03d", fraction), "0")
	}
	return result
}

type dayActivity struct {
	Date      string `json:"date"`
	Receipts  int    `json:"receipts"`
	Shipments int    `json:"shipments"`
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
	zone, err := time.LoadLocation(p.Timezone)
	if err != nil {
		return err
	}
	now := time.Now()
	start := now.In(zone).AddDate(0, 0, -6)
	result := struct {
		Products   int           `json:"products"`
		Warehouses int           `json:"warehouses"`
		Stocked    int           `json:"stocked"`
		Today      int           `json:"today"`
		UpdatedAt  string        `json:"updatedAt"`
		Activity   []dayActivity `json:"activity"`
	}{UpdatedAt: timestamp(now)}
	err = tx.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM skus WHERE org_id=?),
		(SELECT count(*) FROM warehouses WHERE org_id=? AND (?='' OR id=?)),
		(SELECT count(*) FROM inventory_lots b JOIN stock_lines l ON l.id=b.receipt_line_id JOIN stock_documents d ON d.id=l.document_id WHERE d.org_id=? AND b.quantity>0 AND (?='' OR d.warehouse_id=?)),
		(SELECT count(*) FROM stock_documents WHERE org_id=? AND business_date=? AND (?='' OR warehouse_id=?))`,
		p.OrgID, p.OrgID, scope.warehouse, scope.warehouse, p.OrgID, scope.warehouse, scope.warehouse,
		p.OrgID, now.In(zone).Format(time.DateOnly), scope.warehouse, scope.warehouse).
		Scan(&result.Products, &result.Warehouses, &result.Stocked, &result.Today)
	if err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT business_date,sum(type='receipt'),sum(type='shipment') FROM stock_documents
		WHERE org_id=? AND business_date BETWEEN ? AND ? AND (?='' OR warehouse_id=?) GROUP BY business_date`,
		p.OrgID, start.Format(time.DateOnly), now.In(zone).Format(time.DateOnly), scope.warehouse, scope.warehouse)
	if err != nil {
		return err
	}
	defer rows.Close()
	days := make(map[string]dayActivity)
	for rows.Next() {
		var day dayActivity
		if err := rows.Scan(&day.Date, &day.Receipts, &day.Shipments); err != nil {
			return err
		}
		days[day.Date] = day
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for offset := 0; offset < 7; offset++ {
		date := start.AddDate(0, 0, offset).Format(time.DateOnly)
		day := days[date]
		day.Date = date
		result.Activity = append(result.Activity, day)
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	send(w, 200, result)
	return nil
}

func absQuantity(quantity int64) int64 {
	if quantity < 0 {
		return -quantity
	}
	return quantity
}
