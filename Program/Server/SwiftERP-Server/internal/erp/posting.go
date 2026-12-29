package erp

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"
)

type postingLine struct {
	Serial       string        `json:"serial,omitempty"`
	SKUID        string        `json:"skuId,omitempty"`
	SourceLineID string        `json:"sourceLineId,omitempty"`
	BatchNumber  string        `json:"batchNumber,omitempty"`
	Quantity     string        `json:"quantity"`
	UnitPrice    string        `json:"unitPrice"`
	CustomFields []customField `json:"customFields"`
}

type posting struct {
	Type, WarehouseID, Note, SupplierID, BusinessDate, DueDate string
	Lines                                                      []postingLine
	ClientDocumentID                                           string             `json:"clientDocumentId,omitempty"`
	Number                                                     string             `json:"number,omitempty"`
	ClientRecordedAt                                           string             `json:"clientRecordedAt,omitempty"`
	Production                                                 *productionPosting `json:"production,omitempty"`
	productionIssue                                            string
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
	if input.ClientDocumentID != "" || input.Number != "" || input.ClientRecordedAt != "" {
		_, dateError := time.Parse(time.RFC3339, input.ClientRecordedAt)
		if !clientDocumentPattern.MatchString(input.ClientDocumentID) || !externalNumberPattern.MatchString(input.Number) ||
			!strings.HasPrefix(input.Number, stockNumberPrefix(input.Type)+"-") || dateError != nil || input.BusinessDate == "" {
			return invalid("离线单据须包含有效标识、随机单号、录入时间和业务日期")
		}
	}
	seen := make(map[string]bool)
	for i := range input.Lines {
		l := &input.Lines[i]
		l.Serial = strings.TrimSpace(l.Serial)
		l.BatchNumber = strings.ToUpper(strings.TrimSpace(l.BatchNumber))
		if l.BatchNumber != "" && (input.Type != "receipt" || !textValid(l.BatchNumber, 100)) {
			return invalid("请输入有效的入库批号")
		}
		if l.Serial != "" && !textValid(l.Serial, 120) {
			return invalid("按件码须为 1 至 120 字节")
		}
		if input.Type == "receipt" {
			if !validID(l.SKUID) || l.SourceLineID != "" {
				return invalid("请选择入库商品")
			}
		} else {
			if !documentID.MatchString(l.SourceLineID) || l.SKUID != "" || l.Serial != "" || seen[l.SourceLineID] {
				return invalid("请选择入库来源，每个来源只能添加一次")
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
	return validateProduction(input)
}

type ledgerLine struct {
	ID, SKU, Code, Name, Unit, Source, Reverses string
	SerialLabel, Serial                         string
	BatchID                                     string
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

const numberAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

var clientDocumentPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
var externalNumberPattern = regexp.MustCompile(`^(RK|CK)-[0-9A-HJKMNP-TV-Z]{4}(-[0-9A-HJKMNP-TV-Z]{4}){3}$`)

func stockNumberPrefix(kind string) string {
	switch kind {
	case "receipt":
		return "RK"
	case "shipment":
		return "CK"
	case "batch":
		return "PL"
	default:
		return "CX"
	}
}

func newStockNumber(kind string) string {
	var random [16]byte
	rand.Read(random[:])
	var result strings.Builder
	result.WriteString(stockNumberPrefix(kind))
	for i, digit := range random {
		if i%4 == 0 {
			result.WriteByte('-')
		}
		result.WriteByte(numberAlphabet[digit%32])
	}
	return result.String()
}

func insertStockHead(ctx context.Context, tx *sql.Tx, p principal, in posting, supplierName, reverses string, now time.Time) (writeResult, error) {
	result := writeResult{ID: orderedID(), Version: 1, Number: in.Number}
	data, err := json.Marshal(in)
	if err != nil {
		return result, err
	}
	for attempt := 0; ; attempt++ {
		if in.Number == "" {
			result.Number = newStockNumber(in.Type)
		}
		var taken bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM stock_documents WHERE org_id=? AND number=?)`, p.OrgID, result.Number).Scan(&taken); err != nil {
			return result, err
		}
		if !taken {
			break
		}
		if in.Number != "" || attempt == 2 {
			return result, conflict("document_number_taken", "单号已被占用，请更换后重试")
		}
	}
	var outputSKU string
	var fee int64
	if in.Production != nil {
		outputSKU = in.Production.OutputSKUID
		fee, _ = parseMoney(in.Production.ProcessingCost)
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO stock_documents(id,org_id,warehouse_id,actor_id,type,supplier_id,supplier_name,
		due_date,note,business_date,posted_at,reverses_id,number,client_document_id,client_digest,client_recorded_at,
		production_sku_id,production_issue_id,processing_cost)
		VALUES(?,?,?,?,?,NULLIF(?,''),?,?,?,?,?,NULLIF(?,''),?,NULLIF(?,''),?,?,NULLIF(?,''),NULLIF(?,''),?)`,
		result.ID, p.OrgID, in.WarehouseID, p.User.ID, in.Type, in.SupplierID, supplierName,
		in.DueDate, in.Note, in.BusinessDate, timestamp(now), reverses, result.Number, in.ClientDocumentID, tokenDigest(string(data)), in.ClientRecordedAt,
		outputSKU, in.productionIssue, fee)
	return result, err
}

func saveLedgerLine(ctx context.Context, tx *sql.Tx, org, document string, position int, l ledgerLine) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO stock_lines(id,document_id,position,org_id,sku_id,sku_code,product_name,unit,source_line_id,
		reverses_line_id,quantity,balance_after,serial_label,serial,custom_fields,unit_price,amount,value_delta,cost_known,batch_id)
		VALUES(?,?,?,?,?,?,?,?,NULLIF(?,''),NULLIF(?,''),?,?,?,?,?,?,?,?,?,NULLIF(?,''))`, l.ID, document, position, org, l.SKU, l.Code, l.Name, l.Unit,
		l.Source, l.Reverses, l.Quantity, l.After, l.SerialLabel, l.Serial, fieldsJSON(l.Fields), l.Price, l.Amount, l.Value, l.Known, l.BatchID)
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
		if in.ClientDocumentID != "" {
			var saved writeResult
			var actorID, digest string
			err := tx.QueryRowContext(ctx, `SELECT id,number,version,actor_id,client_digest FROM stock_documents
				WHERE org_id=? AND client_document_id=?`, p.OrgID, in.ClientDocumentID).Scan(&saved.ID, &saved.Number, &saved.Version, &actorID, &digest)
			if err == nil {
				data, err := json.Marshal(in)
				if err != nil {
					return empty, err
				}
				if actorID != p.User.ID || digest != tokenDigest(string(data)) {
					return empty, conflict("client_document_exists", "这张离线单据已有提交记录，请先核对结果")
				}
				if _, err := documentByID(ctx, tx, p, saved.ID); err != nil {
					return empty, err
				}
				return saved, nil
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return empty, err
			}
			if err := validateSyncHistory(ctx, tx, p.OrgID, r.Header.Get("X-SwiftERP-Sync-Cursor")); err != nil {
				return empty, err
			}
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
		if err := prepareProduction(ctx, tx, p, &in); err != nil {
			return empty, err
		}
		result, err := insertStockHead(ctx, tx, p, in, supplierName, "", now)
		if err != nil {
			return empty, err
		}
		batch := productionBatch(in, result.Number)
		for i, item := range in.Lines {
			if batch != "" {
				item.BatchNumber = batch
			}
			if err := postLine(ctx, tx, p, in, item, result.ID, i); err != nil {
				return empty, err
			}
		}
		if in.productionIssue != "" {
			if err := valueProduction(ctx, tx, result.ID); err != nil {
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
		line.BatchID, err = receiptBatch(ctx, tx, p.OrgID, line.SKU, item.BatchNumber)
		if err != nil {
			return err
		}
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
		if line.Serial != "" {
			return conflict("serial_unavailable", "按件码 "+line.Serial+" 已无可用库存，整张单据未过账")
		}
		return conflict("insufficient_stock", "库存批次 "+line.Name+" 可用 "+decimalQuantity(before)+" "+line.Unit+
			"，本单申请 "+decimalQuantity(qty)+" "+line.Unit+"，整张单据未过账")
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
		if original.ProductionOutput != "" && original.ProductionReceiptID != "" {
			return empty, conflict("production_completed", "请先冲销这张生产单的完工入库")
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
