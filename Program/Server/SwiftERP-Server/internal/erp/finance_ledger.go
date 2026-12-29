package erp

import (
	"database/sql"
	"net/http"
	"time"
)

func readFinancialPage[T any](a *app, w http.ResponseWriter, r *http.Request, auth authentication,
	query string, scan func(rowScanner) (T, string, error), filters ...any) error {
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
	args := append(warehouseScope(p, scope), period.From, period.To)
	result, err := list(ctx, tx, scope, query, scan, append(args, filters...)...)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	send(w, 200, struct {
		page[T]
		businessPeriod
	}{page: result, businessPeriod: period})
	return nil
}

type financialMovement struct {
	ID           string `json:"id"`
	DocumentID   string `json:"documentId"`
	Number       string `json:"number"`
	Type         string `json:"type"`
	Purpose      string `json:"purpose,omitempty"`
	Status       string `json:"status"`
	BusinessDate string `json:"businessDate"`
	Warehouse    string `json:"warehouse"`
	Supplier     string `json:"supplier"`
	Name         string `json:"name"`
	Code         string `json:"code"`
	Unit         string `json:"unit"`
	Serial       string `json:"serial"`
	Quantity     string `json:"quantity"`
	UnitPrice    string `json:"unitPrice"`
	Amount       string `json:"amount"`
	ShipmentCost string `json:"shipmentCost"`
}

func (a *app) financialMovements(w http.ResponseWriter, r *http.Request, _ principal, auth authentication) error {
	kind := r.URL.Query().Get("type")
	if kind != "" && kind != "receipt" && kind != "shipment" {
		return invalid("请选择入库或出库")
	}
	return readFinancialPage(a, w, r, auth, `SELECT l.id,d.id,d.number,COALESCE(original.type,d.type),
		CASE WHEN d.reverses_id IS NOT NULL THEN 'reversal'
			WHEN EXISTS(SELECT 1 FROM stock_documents rev WHERE rev.reverses_id=d.id) THEN 'reversed' ELSE 'posted' END,
		d.business_date,w.name,d.supplier_name,l.product_name,l.sku_code,l.unit,l.serial,l.quantity,l.unit_price,l.amount,
		CASE WHEN COALESCE(original.type,d.type)='shipment' AND l.cost_known THEN -l.value_delta END,
		CASE WHEN COALESCE(original.production_sku_id,d.production_sku_id) IS NOT NULL THEN 'production_issue'
			WHEN COALESCE(original.production_issue_id,d.production_issue_id) IS NOT NULL THEN 'production_output' ELSE '' END
		FROM stock_lines l JOIN stock_documents d ON d.id=l.document_id JOIN warehouses w ON w.id=d.warehouse_id
		LEFT JOIN stock_documents original ON original.id=d.reverses_id
		WHERE d.org_id=? AND (?='' OR d.warehouse_id=?) AND d.business_date BETWEEN ? AND ?
		AND (?='' OR COALESCE(original.type,d.type)=?) AND (d.business_date||l.id)<?
		AND (d.number||' '||l.product_name||' '||l.sku_code||' '||l.serial||' '||d.supplier_name||' '||w.name) LIKE ? ESCAPE '\'
		ORDER BY d.business_date DESC,l.id DESC LIMIT ?`, func(s rowScanner) (financialMovement, string, error) {
		var row financialMovement
		var quantity int64
		var price, amount, cost sql.NullInt64
		err := s.Scan(&row.ID, &row.DocumentID, &row.Number, &row.Type, &row.Status, &row.BusinessDate, &row.Warehouse, &row.Supplier,
			&row.Name, &row.Code, &row.Unit, &row.Serial, &quantity, &price, &amount, &cost, &row.Purpose)
		row.Quantity = decimalQuantity(quantity)
		row.UnitPrice, row.Amount, row.ShipmentCost = nullableMoney(price), nullableMoney(amount), nullableMoney(cost)
		return row, row.BusinessDate + row.ID, err
	}, kind, kind)
}

type financialPayment struct {
	ID               string `json:"id"`
	DocumentID       string `json:"documentId"`
	Number           string `json:"number"`
	SettlementNumber string `json:"settlementNumber"`
	BusinessDate     string `json:"businessDate"`
	Supplier         string `json:"supplier"`
	Warehouse        string `json:"warehouse"`
	Method           string `json:"method"`
	Reference        string `json:"reference"`
	Amount           string `json:"amount"`
	Status           string `json:"status"`
}

func (a *app) financialPayments(w http.ResponseWriter, r *http.Request, _ principal, auth authentication) error {
	supplier := r.URL.Query().Get("supplierId")
	if supplier != "" && !validID(supplier) {
		return invalid("供应商筛选无效")
	}
	return readFinancialPage(a, w, r, auth, `SELECT sp.id,d.id,d.number,printf('PAY-%06d',st.seq),sp.business_date,
		d.supplier_name,w.name,sp.method,sp.reference,sp.amount,
		CASE WHEN sp.reverses_id IS NOT NULL THEN 'reversal'
			WHEN EXISTS(SELECT 1 FROM supplier_payments rev WHERE rev.reverses_id=sp.id) THEN 'reversed' ELSE 'posted' END
		FROM supplier_payments sp JOIN stock_documents d ON d.id=sp.document_id JOIN warehouses w ON w.id=d.warehouse_id
		JOIN supplier_settlements st ON st.id=sp.settlement_id
		WHERE d.org_id=? AND (?='' OR d.warehouse_id=?) AND sp.business_date BETWEEN ? AND ?
		AND (?='' OR d.supplier_id=?) AND (sp.business_date||sp.id)<?
		AND (printf('PAY-%06d',st.seq)||' '||d.number||' '||d.supplier_name||' '||sp.reference||' '||w.name) LIKE ? ESCAPE '\'
		ORDER BY sp.business_date DESC,sp.id DESC LIMIT ?`, func(s rowScanner) (financialPayment, string, error) {
		var row financialPayment
		var amount int64
		err := s.Scan(&row.ID, &row.DocumentID, &row.Number, &row.SettlementNumber, &row.BusinessDate,
			&row.Supplier, &row.Warehouse, &row.Method, &row.Reference, &amount, &row.Status)
		row.Amount = decimalMoney(amount)
		return row, row.BusinessDate + row.ID, err
	}, supplier, supplier)
}
