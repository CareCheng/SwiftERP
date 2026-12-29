package erp

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
)

const maxDocumentLines = 50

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
	BatchID          string        `json:"batchId,omitempty"`
	BatchNumber      string        `json:"batchNumber"`
	SourceSupplier   string        `json:"sourceSupplier"`
	ReversesLineID   string        `json:"reversesLineId"`
}

type stockDocument struct {
	ID                      string              `json:"id"`
	Number                  string              `json:"number"`
	ClientDocumentID        string              `json:"clientDocumentId,omitempty"`
	ClientRecordedAt        string              `json:"clientRecordedAt,omitempty"`
	PostingSequence         int64               `json:"postingSequence"`
	Type                    string              `json:"type"`
	WarehouseID             string              `json:"warehouseId"`
	Warehouse               string              `json:"warehouse"`
	Note                    string              `json:"note"`
	BusinessDate            string              `json:"businessDate"`
	PostedAt                string              `json:"postedAt"`
	Actor                   string              `json:"actor"`
	ReversesID              string              `json:"reversesId"`
	ReversedByID            string              `json:"reversedById"`
	SupplierID              string              `json:"supplierId"`
	Supplier                string              `json:"supplier"`
	DueDate                 string              `json:"dueDate"`
	Amount                  string              `json:"amount"`
	Paid                    string              `json:"paid"`
	Outstanding             string              `json:"outstanding"`
	Currency                string              `json:"currency"`
	Version                 int                 `json:"version"`
	Lines                   []documentLine      `json:"lines"`
	Amendments              []documentAmendment `json:"amendments,omitempty"`
	RelatedShipments        []relatedShipment   `json:"relatedShipments,omitempty"`
	ProductionOutput        string              `json:"productionOutputSkuId,omitempty"`
	ProductionItem          *product            `json:"productionItem,omitempty"`
	ProductionIssueID       string              `json:"productionIssueId,omitempty"`
	ProductionIssueNumber   string              `json:"productionIssueNumber,omitempty"`
	ProductionReceiptID     string              `json:"productionReceiptId,omitempty"`
	ProductionReceiptNumber string              `json:"productionReceiptNumber,omitempty"`
	ProductionCost          string              `json:"productionCost,omitempty"`
	ProcessingCost          string              `json:"processingCost,omitempty"`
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

const documentSelect = `SELECT d.id,d.number,d.seq,d.type,w.id,w.name,d.note,d.business_date,d.posted_at,u.username,
	COALESCE(d.reverses_id,''),COALESCE((SELECT reversal.id FROM stock_documents reversal WHERE reversal.reverses_id=d.id),''),
	COALESCE(d.supplier_id,''),d.supplier_name,d.due_date,COALESCE(d.client_document_id,''),d.client_recorded_at,d.amount,` + paidAmount + `,d.version,
	COALESCE(d.production_sku_id,''),COALESCE(issue.id,''),COALESCE(issue.number,''),COALESCE(finished.id,''),COALESCE(finished.number,''),
	(SELECT CASE WHEN MIN(cost_known)=1 THEN SUM(value_delta) END FROM stock_lines WHERE document_id=d.id
	 AND (d.production_sku_id IS NOT NULL OR d.production_issue_id IS NOT NULL)),d.processing_cost
	FROM stock_documents d JOIN warehouses w ON w.id=d.warehouse_id JOIN users u ON u.id=d.actor_id
	LEFT JOIN stock_documents issue ON issue.id=d.production_issue_id
	LEFT JOIN stock_documents finished ON finished.id=(SELECT f.id FROM stock_documents f WHERE f.production_issue_id=d.id
		AND NOT EXISTS(SELECT 1 FROM stock_documents r WHERE r.reverses_id=f.id))`

func scanDocument(s rowScanner) (stockDocument, string, error) {
	var d stockDocument
	var paid int64
	var amount, cost sql.NullInt64
	var processingCost int64
	err := s.Scan(&d.ID, &d.Number, &d.PostingSequence, &d.Type, &d.WarehouseID, &d.Warehouse, &d.Note, &d.BusinessDate, &d.PostedAt, &d.Actor,
		&d.ReversesID, &d.ReversedByID, &d.SupplierID, &d.Supplier, &d.DueDate, &d.ClientDocumentID, &d.ClientRecordedAt, &amount, &paid, &d.Version,
		&d.ProductionOutput, &d.ProductionIssueID, &d.ProductionIssueNumber, &d.ProductionReceiptID, &d.ProductionReceiptNumber,
		&cost, &processingCost)
	if d.ProductionOutput != "" {
		cost.Int64 = -cost.Int64
	}
	d.ProductionCost = nullableMoney(cost)
	if d.ProductionIssueID != "" {
		d.ProcessingCost = decimalMoney(processingCost)
	}
	d.Amount, d.Paid, d.Currency = nullableMoney(amount), decimalMoney(paid), currency
	if d.Type == "receipt" && d.SupplierID != "" && d.ReversedByID == "" && amount.Valid {
		d.Outstanding = decimalMoney(amount.Int64 - paid)
	}
	return d, d.ID, err
}

func loadLines(ctx context.Context, tx *sql.Tx, d *stockDocument) error {
	rows, err := tx.QueryContext(ctx, `SELECT l.id,l.sku_id,l.sku_code,l.product_name,l.unit,l.quantity,l.balance_after,l.unit_price,l.amount,
		l.value_delta,l.cost_known,l.serial_label,l.serial,l.custom_fields,COALESCE(l.source_line_id,''),COALESCE(src.id,''),src.number,
		COALESCE(src.supplier_name,''),COALESCE(l.reverses_line_id,''),COALESCE(batch.id,''),COALESCE(batch.number,'')
		FROM stock_lines l LEFT JOIN stock_lines receipt ON receipt.id=l.source_line_id
		LEFT JOIN stock_documents src ON src.id=receipt.document_id
		LEFT JOIN batches batch ON batch.id=COALESCE(l.batch_id,receipt.batch_id) WHERE l.document_id=? ORDER BY l.position`, d.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	d.Lines = make([]documentLine, 0)
	for rows.Next() {
		var l documentLine
		var qty, after, value int64
		var price, amount sql.NullInt64
		var sourceNumber sql.NullString
		var fields string
		if err := rows.Scan(&l.ID, &l.SKUID, &l.Code, &l.Name, &l.Unit, &qty, &after, &price, &amount, &value, &l.CostKnown, &l.SerialLabel, &l.Serial, &fields,
			&l.SourceLineID, &l.SourceDocumentID, &sourceNumber, &l.SourceSupplier, &l.ReversesLineID, &l.BatchID, &l.BatchNumber); err != nil {
			return err
		}
		l.Quantity, l.BalanceAfter, l.StockValueChange = decimalQuantity(qty), decimalQuantity(after), decimalMoney(value)
		l.UnitPrice, l.Amount = nullableMoney(price), nullableMoney(amount)
		if sourceNumber.Valid {
			l.SourceNumber = sourceNumber.String
		}
		if err := json.Unmarshal([]byte(fields), &l.CustomFields); err != nil {
			return err
		}
		d.Lines = append(d.Lines, l)
	}
	return rows.Err()
}

var documentRegister = map[string]string{
	"":           "",
	"receipt":    " AND d.type='receipt' AND d.production_issue_id IS NULL",
	"shipment":   " AND d.type='shipment' AND d.production_sku_id IS NULL",
	"production": " AND (d.production_sku_id IS NOT NULL OR d.production_issue_id IS NOT NULL)",
	"reversal":   " AND d.type='reversal'",
}

var documentStatus = map[string]string{
	"":         "",
	"posted":   " AND NOT EXISTS (SELECT 1 FROM stock_documents r WHERE r.reverses_id=d.id)",
	"reversed": " AND EXISTS (SELECT 1 FROM stock_documents r WHERE r.reverses_id=d.id)",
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
	register, registerOK := documentRegister[q.Get("register")]
	status, statusOK := documentStatus[q.Get("status")]
	batch, batchNumber, sku := q.Get("batchId"), q.Get("batchNumber"), q.Get("skuId")
	if !registerOK || !statusOK || (batch != "" && !validID(batch)) ||
		((batchNumber != "" || sku != "") && (batchNumber == "" || len(batchNumber) > 100 || !validID(sku))) {
		return invalid("单据台账、状态或批次筛选无效")
	}
	batchScope := ""
	const batchLines = ` AND EXISTS (SELECT 1 FROM stock_lines l LEFT JOIN stock_lines src ON src.id=l.source_line_id`
	if batch != "" {
		batchScope = batchLines + ` WHERE l.document_id=d.id AND COALESCE(l.batch_id,src.batch_id)=?)`
	} else if batchNumber != "" {
		batchScope = batchLines + ` JOIN batches b ON b.id=COALESCE(l.batch_id,src.batch_id)
			WHERE l.document_id=d.id AND b.sku_id=? AND b.number=?)`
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
	args := append(warehouseScope(p, scope), from, from, to, to, supplier, supplier, kind, kind, withSupplier, outstanding)
	if batch != "" {
		args = append(args, batch)
	} else if batchNumber != "" {
		args = append(args, sku, batchNumber)
	}
	result, err := list(ctx, tx, scope, documentSelect+`
		WHERE d.org_id=? AND (?='' OR w.id=?) AND (?='' OR d.business_date>=?) AND (?='' OR d.business_date<=?)
		AND (?='' OR d.supplier_id=?) AND (?='' OR d.type=?) AND (?='' OR d.supplier_id IS NOT NULL)
		AND (?='' OR (`+payableCondition+` AND (`+outstandingAmount+`)>0))`+register+status+batchScope+` AND d.id<?
		AND (d.number||' '||w.name||' '||d.business_date||' '||d.supplier_name||' '||d.note||' '||
			COALESCE((SELECT group_concat(l.product_name||' '||l.sku_code||' '||l.serial||' '||l.custom_fields||' '||COALESCE(b.number,'')||' '||COALESCE(receipt.number,''),' ')
				FROM stock_lines l LEFT JOIN stock_lines src ON src.id=l.source_line_id
				LEFT JOIN batches b ON b.id=COALESCE(l.batch_id,src.batch_id)
				LEFT JOIN stock_documents receipt ON receipt.id=src.document_id WHERE l.document_id=d.id),'')) LIKE ? ESCAPE '\'
		ORDER BY d.id DESC LIMIT ?`, scanDocument, args...)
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
	rows, err := tx.QueryContext(ctx, `SELECT d.id,d.number,d.business_date,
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
		if err := rows.Scan(&row.ID, &row.Number, &row.BusinessDate, &row.Reversed); err != nil {
			return nil, err
		}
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
	if err := documentExtras(ctx, tx, &row); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	w.Header().Set("ETag", versionTag(row.Version))
	send(w, 200, row)
	return nil
}

func documentExtras(ctx context.Context, tx *sql.Tx, row *stockDocument) error {
	if row.ProductionOutput != "" {
		item, _, err := scanProduct(tx.QueryRowContext(ctx, productSelect+" WHERE s.id=?", row.ProductionOutput))
		if err != nil {
			return err
		}
		row.ProductionItem = &item
	}
	if row.Type == "receipt" {
		var err error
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
	defer rows.Close()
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
	return rows.Close()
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
