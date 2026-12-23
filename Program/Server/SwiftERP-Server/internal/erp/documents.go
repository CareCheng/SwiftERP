package erp

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

const maxDocumentLines = 50

type balance struct {
	ID            string `json:"id"`
	WarehouseID   string `json:"warehouseId"`
	Warehouse     string `json:"warehouse"`
	SKUID         string `json:"skuId"`
	Code          string `json:"code"`
	Name          string `json:"name"`
	Specification string `json:"specification"`
	Unit          string `json:"unit"`
	Quantity      string `json:"quantity"`
	StockValue    string `json:"stockValue"`
	Priced        bool   `json:"priced"`
	SerialLabel   string `json:"serialLabel"`
	Serial        string `json:"serial"`
	Supplier      string `json:"supplier"`
	SupplierID    string `json:"supplierId"`
	ReceiptID     string `json:"receiptId"`
	ReceiptNumber string `json:"receiptNumber"`
	BusinessDate  string `json:"businessDate"`
}

func (a *app) inventory(w http.ResponseWriter, r *http.Request, _ principal, auth authentication) error {
	supplier, sku := r.URL.Query().Get("supplierId"), r.URL.Query().Get("skuId")
	if (supplier != "" && !validID(supplier)) || (sku != "" && !validID(sku)) {
		return invalid("商品或供应商筛选无效")
	}
	return readPage(a, w, r, auth, "", `SELECT l.id,d.warehouse_id,w.name,s.id,s.code,p.name,p.unit,s.specification,b.quantity,b.stock_value,
		l.cost_known,l.serial_label,l.serial,d.supplier_name,COALESCE(d.supplier_id,''),d.id,d.seq,d.business_date
		FROM inventory_lots b JOIN stock_lines l ON l.id=b.receipt_line_id JOIN stock_documents d ON d.id=l.document_id
		JOIN warehouses w ON w.id=d.warehouse_id JOIN skus s ON s.id=l.sku_id JOIN products p ON p.id=s.product_id
		WHERE d.org_id=? AND (?='' OR w.id=?) AND (?='' OR d.supplier_id=?) AND (?='' OR l.sku_id=?)
		AND b.quantity>0 AND l.id<? AND (s.code||' '||p.name||' '||s.specification||' '||p.custom_fields||' '||d.supplier_name||' '||w.name||' '||
		printf('ST-%06d',d.seq)||' '||l.serial||' '|| COALESCE((SELECT group_concat(cb.code,' ') FROM catalog_barcodes cb WHERE cb.product_id=p.id AND (cb.sku_id IS NULL OR cb.sku_id=s.id)),'')||' '||l.custom_fields) LIKE ? ESCAPE '\' ORDER BY l.id DESC LIMIT ?`,
		func(s rowScanner) (balance, string, error) {
			var row balance
			var qty, value, seq int64
			err := s.Scan(&row.ID, &row.WarehouseID, &row.Warehouse, &row.SKUID, &row.Code, &row.Name, &row.Unit, &row.Specification, &qty, &value,
				&row.Priced, &row.SerialLabel, &row.Serial, &row.Supplier, &row.SupplierID, &row.ReceiptID, &seq, &row.BusinessDate)
			row.Quantity, row.StockValue, row.ReceiptNumber = decimalQuantity(qty), decimalMoney(value), documentNumber(seq)
			return row, row.ID, err
		}, func(p principal, q listQuery) []any {
			return append(warehouseScope(p, q), supplier, supplier, sku, sku)
		})
}

type documentLine struct {
	SerialLabel      string        `json:"serialLabel"`
	Serial           string        `json:"serial"`
	ID               string        `json:"id"`
	SKUID            string        `json:"skuId"`
	Code             string        `json:"code"`
	Name             string        `json:"name"`
	Unit             string        `json:"unit"`
	Quantity         string        `json:"quantity"`
	BalanceAfter     string        `json:"balanceAfter"`
	UnitPrice        string        `json:"unitPrice"`
	Amount           string        `json:"amount"`
	StockValueChange string        `json:"stockValueChange"`
	CostKnown        bool          `json:"costKnown"`
	CustomFields     []customField `json:"customFields"`
	SourceLineID     string        `json:"sourceLineId"`
	SourceDocumentID string        `json:"sourceDocumentId"`
	SourceNumber     string        `json:"sourceNumber"`
	SourceSupplier   string        `json:"sourceSupplier"`
	ReversesLineID   string        `json:"reversesLineId"`
}

type stockDocument struct {
	ID               string              `json:"id"`
	Number           string              `json:"number"`
	Type             string              `json:"type"`
	WarehouseID      string              `json:"warehouseId"`
	Warehouse        string              `json:"warehouse"`
	Note             string              `json:"note"`
	BusinessDate     string              `json:"businessDate"`
	PostedAt         string              `json:"postedAt"`
	Actor            string              `json:"actor"`
	ReversesID       string              `json:"reversesId"`
	ReversedByID     string              `json:"reversedById"`
	SupplierID       string              `json:"supplierId"`
	Supplier         string              `json:"supplier"`
	DueDate          string              `json:"dueDate"`
	Amount           string              `json:"amount"`
	Paid             string              `json:"paid"`
	Outstanding      string              `json:"outstanding"`
	Currency         string              `json:"currency"`
	Version          int                 `json:"version"`
	Lines            []documentLine      `json:"lines"`
	Amendments       []documentAmendment `json:"amendments,omitempty"`
	RelatedShipments []relatedShipment   `json:"relatedShipments,omitempty"`
}

type relatedShipment struct {
	ID           string `json:"id"`
	Number       string `json:"number"`
	BusinessDate string `json:"businessDate"`
	Reversed     bool   `json:"reversed"`
}

type documentAmendment struct {
	Version   int    `json:"version"`
	Actor     string `json:"actor"`
	Reason    string `json:"reason"`
	AmendedAt string `json:"amendedAt"`
}

const documentSelect = `SELECT d.id,d.seq,d.type,w.id,w.name,d.note,d.business_date,d.posted_at,u.username,
	COALESCE(d.reverses_id,''),COALESCE((SELECT reversal.id FROM stock_documents reversal WHERE reversal.reverses_id=d.id),''),
	COALESCE(d.supplier_id,''),d.supplier_name,d.due_date,d.amount,` + paidAmount + `,d.version
	FROM stock_documents d JOIN warehouses w ON w.id=d.warehouse_id JOIN users u ON u.id=d.actor_id`

func documentNumber(sequence int64) string { return fmt.Sprintf("ST-%06d", sequence) }

func scanDocument(s rowScanner) (stockDocument, string, error) {
	var d stockDocument
	var sequence, paid int64
	var amount sql.NullInt64
	err := s.Scan(&d.ID, &sequence, &d.Type, &d.WarehouseID, &d.Warehouse, &d.Note, &d.BusinessDate, &d.PostedAt, &d.Actor,
		&d.ReversesID, &d.ReversedByID, &d.SupplierID, &d.Supplier, &d.DueDate, &amount, &paid, &d.Version)
	d.Number, d.Amount, d.Paid, d.Currency = documentNumber(sequence), nullableMoney(amount), decimalMoney(paid), currency
	if d.Type == "receipt" && d.SupplierID != "" && d.ReversedByID == "" && amount.Valid {
		d.Outstanding = decimalMoney(amount.Int64 - paid)
	}
	return d, d.ID, err
}

func loadLines(ctx context.Context, tx *sql.Tx, d *stockDocument) error {
	rows, err := tx.QueryContext(ctx, `SELECT l.id,l.sku_id,l.sku_code,l.product_name,l.unit,l.quantity,l.balance_after,l.unit_price,l.amount,
		l.value_delta,l.cost_known,l.serial_label,l.serial,l.custom_fields,COALESCE(l.source_line_id,''),COALESCE(src.id,''),src.seq,
		COALESCE(src.supplier_name,''),COALESCE(l.reverses_line_id,'')
		FROM stock_lines l LEFT JOIN stock_lines receipt ON receipt.id=l.source_line_id
		LEFT JOIN stock_documents src ON src.id=receipt.document_id WHERE l.document_id=? ORDER BY l.position`, d.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	d.Lines = make([]documentLine, 0)
	for rows.Next() {
		var l documentLine
		var qty, after, value int64
		var price, amount, seq sql.NullInt64
		var fields string
		if err := rows.Scan(&l.ID, &l.SKUID, &l.Code, &l.Name, &l.Unit, &qty, &after, &price, &amount, &value, &l.CostKnown, &l.SerialLabel, &l.Serial, &fields,
			&l.SourceLineID, &l.SourceDocumentID, &seq, &l.SourceSupplier, &l.ReversesLineID); err != nil {
			return err
		}
		l.Quantity, l.BalanceAfter, l.StockValueChange = decimalQuantity(qty), decimalQuantity(after), decimalMoney(value)
		l.UnitPrice, l.Amount = nullableMoney(price), nullableMoney(amount)
		if seq.Valid {
			l.SourceNumber = documentNumber(seq.Int64)
		}
		if err := json.Unmarshal([]byte(fields), &l.CustomFields); err != nil {
			return err
		}
		d.Lines = append(d.Lines, l)
	}
	return rows.Err()
}

func (a *app) documents(w http.ResponseWriter, r *http.Request, _ principal, auth authentication) error {
	from, to, err := dateRange(r)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	supplier, kind, outstanding, withSupplier := q.Get("supplierId"), q.Get("type"), q.Get("outstanding"), q.Get("withSupplier")
	if (supplier != "" && !validID(supplier)) || (kind != "" && kind != "receipt" && kind != "shipment" && kind != "reversal") || (outstanding != "" && outstanding != "true") || (withSupplier != "" && withSupplier != "true") {
		return invalid("供应商、单据类型或待付款筛选无效")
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
	result, err := list(ctx, tx, scope, documentSelect+`
		WHERE d.org_id=? AND (?='' OR w.id=?) AND (?='' OR d.business_date>=?) AND (?='' OR d.business_date<=?)
		AND (?='' OR d.supplier_id=?) AND (?='' OR d.type=?) AND (?='' OR d.supplier_id IS NOT NULL)
		AND (?='' OR (`+payableCondition+` AND (`+outstandingAmount+`)>0)) AND d.id<?
		AND (printf('ST-%06d',d.seq)||' '||w.name||' '||d.business_date||' '||d.supplier_name||' '||d.note||' '||
			COALESCE((SELECT group_concat(l.product_name||' '||l.sku_code||' '||l.serial||' '||l.custom_fields,' ') FROM stock_lines l WHERE l.document_id=d.id),'')) LIKE ? ESCAPE '\'
		ORDER BY d.id DESC LIMIT ?`, scanDocument, append(warehouseScope(p, scope), from, from, to, to, supplier, supplier, kind, kind, withSupplier, outstanding)...)
	if err != nil {
		return err
	}
	for i := range result.Items {
		if err := loadLines(ctx, tx, &result.Items[i]); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	send(w, 200, result)
	return nil
}

func documentByID(ctx context.Context, tx *sql.Tx, p principal, target string) (stockDocument, error) {
	d, _, err := scanDocument(tx.QueryRowContext(ctx, documentSelect+` WHERE d.org_id=? AND d.id=? AND (?='' OR w.id=?)`,
		p.OrgID, target, p.User.WarehouseID, p.User.WarehouseID))
	if errors.Is(err, sql.ErrNoRows) {
		return d, notFound
	}
	if err != nil {
		return d, err
	}
	err = loadLines(ctx, tx, &d)
	return d, err
}

func receiptShipments(ctx context.Context, tx *sql.Tx, id string) ([]relatedShipment, error) {
	rows, err := tx.QueryContext(ctx, `SELECT d.id,d.seq,d.business_date,
		EXISTS(SELECT 1 FROM stock_documents rev WHERE rev.reverses_id=d.id)
		FROM stock_documents d WHERE d.type='shipment' AND d.id IN (
			SELECT shipped.document_id FROM stock_lines receipt JOIN stock_lines shipped ON shipped.source_line_id=receipt.id
			WHERE receipt.document_id=?) ORDER BY d.seq DESC LIMIT 50`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []relatedShipment
	for rows.Next() {
		var row relatedShipment
		var seq int64
		if err := rows.Scan(&row.ID, &seq, &row.BusinessDate, &row.Reversed); err != nil {
			return nil, err
		}
		row.Number = documentNumber(seq)
		result = append(result, row)
	}
	return result, rows.Err()
}

func (a *app) document(w http.ResponseWriter, r *http.Request, _ principal, auth authentication) error {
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
	row, err := documentByID(ctx, tx, p, r.PathValue("id"))
	if err != nil {
		return err
	}
	if row.Type == "receipt" {
		row.RelatedShipments, err = receiptShipments(ctx, tx, row.ID)
		if err != nil {
			return err
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT a.version,u.name,a.reason,a.amended_at FROM document_amendments a
		JOIN users u ON u.id=a.actor_id WHERE a.document_id=? ORDER BY a.version DESC LIMIT 50`, row.ID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var entry documentAmendment
		if err := rows.Scan(&entry.Version, &entry.Actor, &entry.Reason, &entry.AmendedAt); err != nil {
			rows.Close()
			return err
		}
		row.Amendments = append(row.Amendments, entry)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	w.Header().Set("ETag", versionTag(row.Version))
	send(w, 200, row)
	return nil
}

func (a *app) clock(w http.ResponseWriter, _ *http.Request, p principal, _ authentication) error {
	now := time.Now()
	today, err := orgDate(now, p)
	if err != nil {
		return err
	}
	w.Header().Set("Cache-Control", "no-store")
	send(w, 200, map[string]string{"serverTime": timestamp(now), "today": today, "timezone": p.Timezone})
	return nil
}

func noteValid(note string) bool { return len(note) <= 600 && !strings.ContainsRune(note, 0) }
