package erp

import (
	"bytes"
	"html/template"
	"net/http"
	"strings"
)

var printForm = template.Must(template.New("stock").Parse(`<!doctype html>
<html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>{{.Document.Number}}</title>
<style>
{{if .Continuous}}@page{size:241mm 93mm;margin:6mm 11mm}{{else}}@page{size:A4;margin:10mm}{{end}}
*{box-sizing:border-box}body{color:#000;font:10pt/1.25 sans-serif;margin:0}
h1{font-size:14pt;margin:0 0 2mm}p{margin:1mm 0}table{width:100%;border-collapse:collapse;margin:2mm 0}
th,td{border:0.2mm solid #333;padding:1mm 1.6mm;text-align:left;overflow-wrap:anywhere}
thead{display:table-header-group}tr{break-inside:avoid}.num{text-align:right;white-space:nowrap}
small{font-size:9pt} @media screen{body{padding:4mm;max-width:225mm;margin:auto}}
</style></head><body>
<h1>{{.Organization}}　{{.Title}}　{{.Document.Number}}</h1>
<p>{{.Document.BusinessDate}}　仓库 {{.Document.Warehouse}}　{{.State}}{{if .Document.Supplier}}　供应商 {{.Document.Supplier}}{{end}}{{if .Document.DueDate}}　到期 {{.Document.DueDate}}{{end}}</p>
<table><thead><tr><th scope="col">商品 / SKU</th><th scope="col">数量</th><th scope="col">批次号</th>{{if ne .Document.Type "receipt"}}<th scope="col">来源入库单</th>{{end}}
{{if .Prices}}<th scope="col">单价</th><th scope="col">金额</th>{{end}}{{if .Fields}}<th scope="col">附加信息</th>{{end}}</tr></thead>
<tbody>{{range .Document.Lines}}<tr>
<td>{{.Name}} / {{.Code}}{{if .Serial}}<br><small>{{.SerialLabel}} {{.Serial}}</small>{{end}}</td><td class="num">{{.Quantity}} {{.Unit}}</td><td>{{.BatchNumber}}</td>{{if ne $.Document.Type "receipt"}}<td>{{if .SourceNumber}}{{.SourceNumber}}{{else}}—{{end}}</td>{{end}}
{{if $.Prices}}<td class="num">{{if .UnitPrice}}{{.UnitPrice}}{{else}}—{{end}}</td><td class="num">{{if .Amount}}{{.Amount}}{{else}}—{{end}}</td>{{end}}
{{if $.Fields}}<td>{{range .CustomFields}}{{if .Value}}<small>{{.Name}}：{{.Value}}</small><br>{{end}}{{end}}</td>{{end}}</tr>{{end}}</tbody></table>
{{if .Document.ProductionIssueNumber}}<p>生产单 {{.Document.ProductionIssueNumber}}</p>{{end}}
{{if .Prices}}{{if or .Document.ProductionOutput .Document.ProductionIssueID}}<p>生产成本（CNY） {{if .Document.ProductionCost}}{{.Document.ProductionCost}}{{else}}待核算{{end}}{{if .Document.ProcessingCost}}　加工费 {{.Document.ProcessingCost}}{{end}}</p>{{else}}<p>合计（CNY） {{if .Document.Amount}}{{.Document.Amount}}{{else}}待补价格{{end}}{{if .Document.Outstanding}}　已付 {{.Document.Paid}}　未付 {{.Document.Outstanding}}{{end}}</p>{{end}}{{end}}
{{if .Document.Note}}<p>备注 {{.Document.Note}}</p>{{end}}
<p>经办 {{.Document.Actor}}{{if .Signature}}　　　经办签字 ______________　复核签字 ______________{{end}}</p>
</body></html>`))

func (a *app) printDocument(w http.ResponseWriter, r *http.Request, _ principal, auth authentication) error {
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
	doc, err := documentByID(ctx, tx, p, r.PathValue("id"))
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	q := r.URL.Query()
	paper := q.Get("paper")
	if paper != "" && paper != "continuous" && paper != "a4" {
		return invalid("请选择连续纸或 A4")
	}
	for _, name := range []string{"prices", "fields", "signature"} {
		if v := q.Get(name); v != "" && v != "true" && v != "false" {
			return invalid("打印设置无效")
		}
	}
	for i := range doc.Lines {
		for j := range doc.Lines[i].CustomFields {
			field := &doc.Lines[i].CustomFields[j]
			if field.Type == "switch" && field.Value != "" {
				field.Value = strings.NewReplacer("true", "开启", "false", "关闭").Replace(field.Value)
			}
		}
	}
	kind := map[string]string{"receipt": "入库单", "shipment": "出库单", "reversal": "库存冲销单"}
	if doc.ProductionOutput != "" {
		kind[doc.Type] = "生产领料单"
	}
	if doc.ProductionIssueID != "" {
		kind[doc.Type] = "完工入库单"
	}
	state := "已过账"
	if doc.ReversedByID != "" {
		state = "已冲销"
	}
	var html bytes.Buffer
	if err := printForm.Execute(&html, struct {
		Document                              stockDocument
		Title, Organization, State            string
		Continuous, Prices, Fields, Signature bool
	}{doc, kind[doc.Type], p.OrgName, state, paper != "a4", q.Get("prices") != "false", q.Get("fields") != "false", q.Get("signature") != "false"}); err != nil {
		return err
	}
	send(w, 200, map[string]string{"html": html.String(), "title": kind[doc.Type] + " " + doc.Number})
	return nil
}
