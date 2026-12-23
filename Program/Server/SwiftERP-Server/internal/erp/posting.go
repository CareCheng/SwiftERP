package erp

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"
)

type postingLine struct {
	Serial       string        `json:"serial,omitempty"`
	SKUID        string        `json:"skuId,omitempty"`
	SourceLineID string        `json:"sourceLineId,omitempty"`
	Quantity     string        `json:"quantity"`
	UnitPrice    string        `json:"unitPrice"`
	CustomFields []customField `json:"customFields"`
}

type posting struct {
	Type, WarehouseID, Note, SupplierID, BusinessDate, DueDate string
	Lines                                                      []postingLine
}

func validatePosting(input *posting) error {
	input.Note = strings.TrimSpace(input.Note)
	if !validID(input.WarehouseID) || !noteValid(input.Note) || len(input.Lines) < 1 || len(input.Lines) > maxDocumentLines {
		return invalid("请选择仓库并添加 1 至 50 条商品明细")
	}
	if input.BusinessDate != "" && !dateValid(input.BusinessDate) {
		return invalid("业务日期无效")
	}
	switch input.Type {
	case "receipt":
		if (input.SupplierID != "" && !validID(input.SupplierID)) ||
			(input.DueDate != "" && (input.SupplierID == "" || !dateValid(input.DueDate))) {
			return invalid("请选择有效供应商及付款到期日")
		}
	case "shipment":
		if input.SupplierID != "" || input.DueDate != "" {
			return invalid("供应商和到期日适用于入库")
		}
	default:
		return invalid("请选择入库或出库")
	}
	seen := make(map[string]bool)
	for i := range input.Lines {
		l := &input.Lines[i]
		l.Serial = strings.TrimSpace(l.Serial)
		if l.Serial != "" && !textValid(l.Serial, 120) {
			return invalid("按件码须为 1 至 120 字节")
		}
		if input.Type == "receipt" {
			if !validID(l.SKUID) || l.SourceLineID != "" {
				return invalid("请选择入库商品")
			}
		} else {
			if !documentID.MatchString(l.SourceLineID) || l.SKUID != "" || l.Serial != "" || seen[l.SourceLineID] {
				return invalid("请选择库存批次，每批次只能添加一次")
			}
			seen[l.SourceLineID] = true
		}
		qty, err := parseQuantity(l.Quantity)
		if err != nil {
			return err
		}
		l.Quantity = decimalQuantity(qty)
		price, err := optionalPrice(l.UnitPrice)
		if err != nil {
			return err
		}
		l.UnitPrice = nullableMoney(price)
		if err := normalizeFields(l.CustomFields); err != nil {
			return err
		}
	}
	return nil
}

type ledgerLine struct {
	ID, SKU, Code, Name, Unit, Source, Reverses string
	SerialLabel, Serial                         string
	Quantity, After, Value                      int64
	Price, Amount                               sql.NullInt64
	Known                                       bool
	Fields                                      []customField
}

func lineAmount(price sql.NullInt64, quantity int64) (sql.NullInt64, error) {
	if !price.Valid {
		return sql.NullInt64{}, nil
	}
	amount, fits := roundedAmount(price.Int64, absQuantity(quantity), quantityScale)
	if !fits || amount > maxAmount {
		return sql.NullInt64{}, invalid("数量乘单价超出单据金额上限")
	}
	return sql.NullInt64{Int64: amount, Valid: true}, nil
}

func insertStockHead(ctx context.Context, tx *sql.Tx, p principal, in posting, supplierName, reverses string, now time.Time) (writeResult, error) {
	result := writeResult{ID: orderedID(), Version: 1}
	var seq int64
	err := tx.QueryRowContext(ctx, `INSERT INTO stock_documents(id,org_id,warehouse_id,actor_id,type,supplier_id,supplier_name,
		due_date,note,business_date,posted_at,reverses_id) VALUES(?,?,?,?,?,NULLIF(?,''),?,?,?,?,?,NULLIF(?,'')) RETURNING seq`,
		result.ID, p.OrgID, in.WarehouseID, p.User.ID, in.Type, in.SupplierID, supplierName, in.DueDate, in.Note, in.BusinessDate, timestamp(now), reverses).Scan(&seq)
	result.Number = documentNumber(seq)
	return result, err
}

func saveLedgerLine(ctx context.Context, tx *sql.Tx, org, document string, position int, l ledgerLine) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO stock_lines(id,document_id,position,org_id,sku_id,sku_code,product_name,unit,source_line_id,
		reverses_line_id,quantity,balance_after,serial_label,serial,custom_fields,unit_price,amount,value_delta,cost_known)
		VALUES(?,?,?,?,?,?,?,?,NULLIF(?,''),NULLIF(?,''),?,?,?,?,?,?,?,?,?)`, l.ID, document, position, org, l.SKU, l.Code, l.Name, l.Unit,
		l.Source, l.Reverses, l.Quantity, l.After, l.SerialLabel, l.Serial, fieldsJSON(l.Fields), l.Price, l.Amount, l.Value, l.Known)
	return err
}

func updateDocumentAmount(ctx context.Context, tx *sql.Tx, doc string) error {
	var total int64
	var complete bool
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(amount),0),COUNT(*)=COUNT(amount) FROM stock_lines WHERE document_id=?`, doc).Scan(&total, &complete); err != nil {
		return err
	}
	if absQuantity(total) > maxAmount {
		return invalid("单据已录金额合计超出上限")
	}
	_, err := tx.ExecContext(ctx, "UPDATE stock_documents SET amount=? WHERE id=?", sql.NullInt64{Int64: total, Valid: complete}, doc)
	return err
}

func saveLot(ctx context.Context, tx *sql.Tx, source string, quantity, value int64) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO inventory_lots VALUES(?,?,?) ON CONFLICT(receipt_line_id)
		DO UPDATE SET quantity=excluded.quantity,stock_value=excluded.stock_value`, source, quantity, value)
	return err
}

func (a *app) postDocument(w http.ResponseWriter, r *http.Request, _ principal, auth authentication) error {
	var input posting
	if err := read(w, r, &input); err != nil {
		return err
	}
	if err := validatePosting(&input); err != nil {
		return err
	}
	return a.write(w, r, auth, "write", "inventory."+input.Type+".post", input, 201, func(ctx context.Context, tx *sql.Tx, p principal) (writeResult, error) {
		var empty writeResult
		if p.User.WarehouseID != "" && p.User.WarehouseID != input.WarehouseID {
			return empty, forbidden
		}
		now := time.Now()
		today, err := orgDate(now, p)
		if err != nil {
			return empty, err
		}
		in := input
		if in.BusinessDate == "" {
			in.BusinessDate = today
		}
		if in.BusinessDate > today || (in.DueDate != "" && in.DueDate < in.BusinessDate) {
			return empty, invalid("业务日期不能晚于今天，付款到期日不能早于业务日期")
		}
		var warehouse, supplierName string
		if err := tx.QueryRowContext(ctx, "SELECT name FROM warehouses WHERE org_id=? AND id=?", p.OrgID, in.WarehouseID).Scan(&warehouse); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return empty, invalid("所选仓库不存在")
			}
			return empty, err
		}
		if in.SupplierID != "" {
			if err := tx.QueryRowContext(ctx, "SELECT name FROM suppliers WHERE org_id=? AND id=?", p.OrgID, in.SupplierID).Scan(&supplierName); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					return empty, invalid("所选供应商不存在")
				}
				return empty, err
			}
		}
		result, err := insertStockHead(ctx, tx, p, in, supplierName, "", now)
		if err != nil {
			return empty, err
		}
		for i, item := range in.Lines {
			if err := postLine(ctx, tx, p, in, item, result.ID, i); err != nil {
				return empty, err
			}
		}
		return result, finishPosting(ctx, tx, p, in.Type, result.ID, now)
	})
}

func postLine(ctx context.Context, tx *sql.Tx, p principal, head posting, item postingLine, doc string, i int) error {
	qty, _ := parseQuantity(item.Quantity)
	price, _ := optionalPrice(item.UnitPrice)
	amount, err := lineAmount(price, qty)
	if err != nil {
		return err
	}
	line := ledgerLine{ID: orderedID(), Quantity: qty, Price: price, Amount: amount, Fields: item.CustomFields}
	if head.Type == "receipt" {
		product, _, err := scanProduct(tx.QueryRowContext(ctx, productSelect+" WHERE s.org_id=? AND s.id=?", p.OrgID, item.SKUID))
		if errors.Is(err, sql.ErrNoRows) {
			return invalid("所选商品不存在")
		}
		if err != nil {
			return err
		}
		if product.SerialLabel != "" {
			if qty != quantityScale || item.Serial == "" {
				return invalid(product.Name + " 每行须录入一个" + product.SerialLabel + "，数量为 1")
			}
			var exists bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM stock_lines l WHERE l.org_id=? AND l.serial=? AND l.serial<>'' AND l.source_line_id IS NULL
				AND NOT EXISTS(SELECT 1 FROM stock_documents d WHERE d.reverses_id=l.document_id))`,
				p.OrgID, item.Serial).Scan(&exists); err != nil {
				return err
			}
			if exists {
				return conflict("serial_exists", product.Name+" 的"+product.SerialLabel+"已入库："+item.Serial)
			}
		} else if item.Serial != "" {
			return invalid("该商品未启用按件追踪")
		}
		line.SerialLabel, line.Serial = product.SerialLabel, item.Serial
		fields, err := receiptFields(product.ReceiptFields, item.CustomFields)
		if err != nil {
			return err
		}
		line.SKU, line.Code, line.Name, line.Unit, line.Fields = product.ID, product.Code, productName(product.Name, product.Specification), product.Unit, fields
		line.After, line.Value, line.Known = qty, amount.Int64, price.Valid
		if err := saveLedgerLine(ctx, tx, p.OrgID, doc, i, line); err != nil {
			return err
		}
		return saveLot(ctx, tx, line.ID, qty, line.Value)
	}
	var before, value int64
	var receiptDate string
	err = tx.QueryRowContext(ctx, `SELECT l.sku_id,l.sku_code,l.product_name,l.unit,b.quantity,b.stock_value,l.cost_known,d.business_date,l.serial_label,l.serial
		FROM inventory_lots b JOIN stock_lines l ON l.id=b.receipt_line_id JOIN stock_documents d ON d.id=l.document_id
		WHERE d.org_id=? AND d.warehouse_id=? AND l.id=?`, p.OrgID, head.WarehouseID, item.SourceLineID).
		Scan(&line.SKU, &line.Code, &line.Name, &line.Unit, &before, &value, &line.Known, &receiptDate, &line.SerialLabel, &line.Serial)
	if errors.Is(err, sql.ErrNoRows) {
		return invalid("所选库存批次不在当前仓库")
	}
	if err != nil {
		return err
	}
	if line.Serial != "" && qty != quantityScale {
		return invalid("按件商品须整件出库，数量为 1")
	}
	if qty > before {
		return conflict("insufficient_stock", "库存批次 "+line.Name+" 的可用数量不足，整张单据未过账")
	}
	if head.BusinessDate < receiptDate {
		return invalid("出库日期不能早于对应入库批次的业务日期")
	}
	cost, _ := roundedAmount(value, qty, before)
	line.Source, line.Quantity, line.After, line.Value = item.SourceLineID, -qty, before-qty, -cost
	if err := saveLedgerLine(ctx, tx, p.OrgID, doc, i, line); err != nil {
		return err
	}
	return saveLot(ctx, tx, line.Source, line.After, value-cost)
}

func finishPosting(ctx context.Context, tx *sql.Tx, p principal, kind, doc string, now time.Time) error {
	if err := updateDocumentAmount(ctx, tx, doc); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO outbox_events(id,org_id,type,document_id,occurred_at) VALUES(?,?,?,?,?)`,
		id(), p.OrgID, "inventory."+kind+".posted", doc, timestamp(now))
	return err
}

func (a *app) reverseDocument(w http.ResponseWriter, r *http.Request, _ principal, auth authentication) error {
	target := r.PathValue("id")
	var input struct{ Note string }
	if err := read(w, r, &input); err != nil {
		return err
	}
	input.Note = strings.TrimSpace(input.Note)
	if !textValid(input.Note, 600) {
		return invalid("请输入冲销原因")
	}
	return a.write(w, r, auth, "write", "inventory.document.reverse/"+target, input, 201, func(ctx context.Context, tx *sql.Tx, p principal) (writeResult, error) {
		var empty writeResult
		original, err := documentByID(ctx, tx, p, target)
		if err != nil {
			return empty, err
		}
		if original.Type == "reversal" || original.ReversedByID != "" {
			return empty, conflict("already_reversed", "该单据已冲销或为冲销单")
		}
		if original.Paid != "0.00" {
			return empty, conflict("receipt_has_payments", "请先冲销该入库单的全部付款")
		}
		now := time.Now()
		today, err := orgDate(now, p)
		if err != nil {
			return empty, err
		}
		head := posting{Type: "reversal", WarehouseID: original.WarehouseID, SupplierID: original.SupplierID, Note: input.Note, BusinessDate: today}
		result, err := insertStockHead(ctx, tx, p, head, original.Supplier, original.ID, now)
		if err != nil {
			return empty, err
		}
		for i, l := range original.Lines {
			if err := reverseLine(ctx, tx, p.OrgID, original.Type, result.ID, i, l); err != nil {
				return empty, err
			}
		}
		return result, finishPosting(ctx, tx, p, head.Type, result.ID, now)
	})
}

func reverseLine(ctx context.Context, tx *sql.Tx, org, kind, doc string, i int, original documentLine) error {
	source := original.SourceLineID
	if kind == "receipt" {
		source = original.ID
	}
	var before, value int64
	if err := tx.QueryRowContext(ctx, "SELECT quantity,stock_value FROM inventory_lots WHERE receipt_line_id=?", source).Scan(&before, &value); err != nil {
		return err
	}
	qty, _ := parseQuantity(strings.TrimPrefix(original.Quantity, "-"))
	if kind == "receipt" {
		if before != qty {
			return conflict("receipt_in_use", "该入库批次仍关联出库，请先冲销关联的出库单")
		}
		qty = -qty
	}
	delta, err := signedMoney(original.StockValueChange)
	if err != nil {
		return err
	}
	price, _ := optionalPrice(original.UnitPrice)
	amount, _ := optionalPrice(original.Amount)
	amount.Int64 = -amount.Int64
	line := ledgerLine{ID: orderedID(), SKU: original.SKUID, Code: original.Code, Name: original.Name, Unit: original.Unit, Source: source,
		Reverses: original.ID, SerialLabel: original.SerialLabel, Serial: original.Serial, Quantity: qty, After: before + qty, Value: -delta, Known: original.CostKnown, Price: price, Amount: amount, Fields: original.CustomFields}
	if err := saveLedgerLine(ctx, tx, org, doc, i, line); err != nil {
		return err
	}
	return saveLot(ctx, tx, source, line.After, value-delta)
}

func signedMoney(value string) (int64, error) {
	amount, err := parseMoney(strings.TrimPrefix(value, "-"))
	if strings.HasPrefix(value, "-") {
		amount = -amount
	}
	return amount, err
}
