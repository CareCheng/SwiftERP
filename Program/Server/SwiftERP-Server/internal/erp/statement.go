package erp

import (
	"bytes"
	"database/sql"
	"errors"
	"html/template"
	"net/http"
	"time"
)

type statementLine struct {
	Code      string `json:"code"`
	Name      string `json:"name"`
	Unit      string `json:"unit"`
	Quantity  string `json:"quantity"`
	UnitPrice string `json:"unitPrice"`
	Amount    string `json:"amount"`
}

type receiptStatement struct {
	Organization string          `json:"organization"`
	Supplier     string          `json:"supplier"`
	Warehouse    string          `json:"warehouse"`
	From         string          `json:"from"`
	To           string          `json:"to"`
	Documents    int             `json:"documents"`
	Items        int             `json:"items"`
	Unpriced     int             `json:"unpriced"`
	Amount       string          `json:"amount"`
	Paid         string          `json:"paid"`
	Outstanding  string          `json:"outstanding"`
	Lines        []statementLine `json:"lines"`
}

const statementScope = `WITH receipts AS (
	SELECT d.*,` + paidAmount + ` AS paid FROM stock_documents d
	WHERE d.org_id=? AND (?='' OR d.warehouse_id=?) AND d.supplier_id=?
	AND d.business_date BETWEEN ? AND ? AND d.type='receipt'
	AND NOT EXISTS(SELECT 1 FROM stock_documents r WHERE r.reverses_id=d.id)
) `

func (a *app) receiptStatement(w http.ResponseWriter, r *http.Request, _ principal, auth authentication) error {
	from, to, err := dateRange(r)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	vendor, paper := q.Get("supplierId"), q.Get("paper")
	if !validID(vendor) || from == "" || to == "" || (paper != "" && paper != "a4" && paper != "continuous") {
		return invalid("请选择供应商、起止日期与有效纸张")
	}
	first, _ := time.Parse(time.DateOnly, from)
	last, _ := time.Parse(time.DateOnly, to)
	if last.After(first.AddDate(0, 0, 365)) {
		return invalid("入库汇总日期范围最多 366 天")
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
	result := receiptStatement{Organization: p.OrgName, Warehouse: "全部仓库", From: from, To: to, Lines: []statementLine{}}
	if err := tx.QueryRowContext(ctx, "SELECT name FROM suppliers WHERE org_id=? AND id=?", p.OrgID, vendor).Scan(&result.Supplier); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return notFound
		}
		return err
	}
	if scope.warehouse != "" {
		if err := tx.QueryRowContext(ctx, "SELECT name FROM warehouses WHERE org_id=? AND id=?", p.OrgID, scope.warehouse).Scan(&result.Warehouse); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return notFound
			}
			return err
		}
	}
	args := append(warehouseScope(p, scope), vendor, from, to)
	var paid, outstanding int64
	if err := tx.QueryRowContext(ctx, statementScope+`
		SELECT COUNT(*),COALESCE(SUM(paid),0),COALESCE(SUM(COALESCE(amount,0)-paid),0) FROM receipts`,
		args...).Scan(&result.Documents, &paid, &outstanding); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, statementScope+`
		SELECT l.sku_code,p.name,s.specification,l.unit,SUM(l.quantity),l.unit_price,SUM(l.amount),COUNT(*)-COUNT(l.amount)
		FROM receipts d JOIN stock_lines l ON l.document_id=d.id
		JOIN skus s ON s.id=l.sku_id JOIN products p ON p.id=s.product_id
		GROUP BY l.sku_id,l.sku_code,p.name,s.specification,l.unit,l.unit_price ORDER BY p.name,l.sku_code,l.unit_price LIMIT 2001`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	var total int64
	distinct := make(map[string]bool)
	for rows.Next() {
		var line statementLine
		var quantity int64
		var price, amount sql.NullInt64
		var unpriced int
		var specification string
		if err := rows.Scan(&line.Code, &line.Name, &specification, &line.Unit, &quantity, &price, &amount, &unpriced); err != nil {
			return err
		}
		line.Name = productName(line.Name, specification)
		line.Quantity, line.UnitPrice, line.Amount = decimalQuantity(quantity), nullableMoney(price), nullableMoney(amount)
		total += amount.Int64
		result.Unpriced += unpriced
		result.Lines = append(result.Lines, line)
		distinct[line.Code] = true
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(result.Lines) > 2000 {
		return invalid("汇总超过 2000 行，请缩小起止日期或仓库范围")
	}
	result.Items = len(distinct)
	result.Amount, result.Paid, result.Outstanding = decimalMoney(total), decimalMoney(paid), decimalMoney(outstanding)
	if err := tx.Commit(); err != nil {
		return err
	}
	if paper == "" {
		send(w, 200, result)
		return nil
	}
	var html bytes.Buffer
	if err := statementPrint.Execute(&html, struct {
		receiptStatement
		Continuous bool
	}{result, paper == "continuous"}); err != nil {
		return err
	}
	send(w, 200, map[string]string{"html": html.String(), "title": "供应商入库汇总 · " + result.Supplier})
	return nil
}

var statementPrint = template.Must(template.New("statement").Parse(`<!doctype html>
<html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>供应商入库汇总</title><style>
{{if .Continuous}}@page{size:241mm 93mm;margin:6mm 11mm}{{else}}@page{size:A4;margin:10mm}{{end}}
*{box-sizing:border-box}body{color:#000;background:#fff;margin:0;font:10pt/1.35 sans-serif}
h1{font-size:15pt;margin:0 0 1mm}p{margin:1mm 0}header{border-bottom:1px solid;padding-bottom:1.5mm}
table{width:100%;border-collapse:collapse;margin:2mm 0}th,td{border:.2mm solid #444;padding:1mm 1.6mm;text-align:left;overflow-wrap:anywhere}
thead{display:table-header-group}tr,footer{break-inside:avoid}.num{text-align:right;white-space:nowrap;font-variant-numeric:tabular-nums}
@media screen{body{margin:auto;padding:4mm;max-width:220mm}table{font-size:9pt}th,td{padding:1mm}}
</style></head><body>
<header><h1>供应商入库汇总</h1><p>{{.Organization}} · {{.Supplier}}</p><p>{{.From}} 至 {{.To}}　｜　{{.Warehouse}}</p></header>
<p>入库单 {{.Documents}} 张　商品 {{.Items}} 种{{if .Unpriced}}　待补价格 {{.Unpriced}} 行{{end}}</p>
<table><thead><tr><th scope="col">商品 / SKU</th><th scope="col" class="num">数量</th><th scope="col" class="num">入库单价</th><th scope="col" class="num">金额</th></tr></thead>
<tbody>{{range .Lines}}<tr><td>{{.Name}}<br><small>{{.Code}}</small></td><td class="num">{{.Quantity}} {{.Unit}}</td>
<td class="num">{{if .UnitPrice}}{{.UnitPrice}}{{else}}待补{{end}}</td><td class="num">{{if .Amount}}{{.Amount}}{{else}}—{{end}}</td></tr>
{{else}}<tr><td colspan="4">该范围内没有有效入库</td></tr>{{end}}</tbody></table>
<footer><p>已计价金额（CNY） <strong>{{.Amount}}</strong>　已付 {{.Paid}}　确认应付余额 {{.Outstanding}}</p>
<p>制表 ____________　复核 ____________</p></footer>
</body></html>`))
