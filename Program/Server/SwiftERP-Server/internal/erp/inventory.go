package erp

import (
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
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

func absQuantity(quantity int64) int64 {
	if quantity < 0 {
		return -quantity
	}
	return quantity
}

const inventoryValuation = ` AND (?='' OR l.cost_known=(?='priced'))`

type balance struct {
	ID                    string `json:"id"`
	WarehouseID           string `json:"warehouseId"`
	Warehouse             string `json:"warehouse"`
	SKUID                 string `json:"skuId"`
	BatchID               string `json:"batchId"`
	BatchNumber           string `json:"batchNumber"`
	ItemKind              string `json:"itemKind"`
	SourceCount           int    `json:"sourceCount"`
	ReceiptCount          int    `json:"receiptCount"`
	ProductionIssueID     string `json:"productionIssueId,omitempty"`
	ProductionIssueNumber string `json:"productionIssueNumber,omitempty"`
	Code                  string `json:"code"`
	Name                  string `json:"name"`
	Specification         string `json:"specification"`
	Unit                  string `json:"unit"`
	Quantity              string `json:"quantity"`
	StockValue            string `json:"stockValue"`
	Priced                bool   `json:"priced"`
	SerialLabel           string `json:"serialLabel"`
	Serial                string `json:"serial"`
	Supplier              string `json:"supplier"`
	SupplierID            string `json:"supplierId"`
	ReceiptID             string `json:"receiptId"`
	ReceiptNumber         string `json:"receiptNumber"`
	BusinessDate          string `json:"businessDate"`
	Barcode               string `json:"barcode"`
	ProductBarcode        string `json:"productBarcode"`
}

const inventoryFrom = ` FROM inventory_lots b JOIN stock_lines l ON l.id=b.receipt_line_id JOIN stock_documents d ON d.id=l.document_id
	JOIN warehouses w ON w.id=d.warehouse_id JOIN skus s ON s.id=l.sku_id JOIN products p ON p.id=s.product_id
	JOIN batches batch ON batch.id=l.batch_id
	LEFT JOIN stock_documents production ON production.id=d.production_issue_id
	LEFT JOIN catalog_barcodes sc ON sc.sku_id=s.id
	LEFT JOIN catalog_barcodes pc ON pc.product_id=p.id AND pc.sku_id IS NULL`

const inventorySelect = `SELECT l.id,d.warehouse_id,w.name,s.id,s.code,p.name,p.unit,s.specification,b.quantity,b.stock_value,
	l.cost_known,l.serial_label,l.serial,d.supplier_name,COALESCE(d.supplier_id,''),d.id,d.number,d.business_date,COALESCE(sc.code,''),COALESCE(pc.code,''),
	batch.id,batch.number,p.kind,1,1,COALESCE(production.id,''),COALESCE(production.number,'')` + inventoryFrom

const inventoryScope = ` WHERE d.org_id=? AND (?='' OR w.id=?) AND (?='' OR d.supplier_id=?) AND (?='' OR s.id=?)
	AND (?='' OR batch.id=?) AND (?='' OR p.kind=?) AND b.quantity>0`

const inventorySearch = ` AND (s.code||' '||p.name||' '||s.specification||' '||p.custom_fields||' '||d.supplier_name||' '||w.name||' '||
	batch.number||' '||d.number||' '||COALESCE(production.number,'')||' '||l.serial||' '||COALESCE(sc.code,'')||' '||COALESCE(pc.code,'')||' '||l.custom_fields) LIKE ? ESCAPE '\'`

const inventoryGroup = `SELECT batch.id||w.id,w.id,w.name,s.id,s.code,p.name,p.unit,s.specification,SUM(b.quantity),SUM(b.stock_value),
	MIN(l.cost_known),'','',
	CASE WHEN COUNT(DISTINCT d.supplier_name)=1 THEN MIN(d.supplier_name) ELSE '' END,'',
	CASE WHEN COUNT(DISTINCT d.id)=1 THEN MIN(d.id) ELSE '' END,
	CASE WHEN COUNT(DISTINCT d.id)=1 THEN MIN(d.number) ELSE '' END,
	MAX(d.business_date),COALESCE(sc.code,''),COALESCE(pc.code,''),
	batch.id,batch.number,p.kind,COUNT(*),COUNT(DISTINCT d.id),
	CASE WHEN COUNT(DISTINCT COALESCE(production.id,''))=1 THEN COALESCE(MIN(production.id),'') ELSE '' END,
	CASE WHEN COUNT(DISTINCT COALESCE(production.id,''))=1 THEN COALESCE(MIN(production.number),'') ELSE '' END`

func scanBalance(s rowScanner) (balance, string, error) {
	var row balance
	var qty, value int64
	err := s.Scan(&row.ID, &row.WarehouseID, &row.Warehouse, &row.SKUID, &row.Code, &row.Name, &row.Unit, &row.Specification, &qty, &value,
		&row.Priced, &row.SerialLabel, &row.Serial, &row.Supplier, &row.SupplierID, &row.ReceiptID, &row.ReceiptNumber, &row.BusinessDate, &row.Barcode, &row.ProductBarcode,
		&row.BatchID, &row.BatchNumber, &row.ItemKind, &row.SourceCount, &row.ReceiptCount, &row.ProductionIssueID, &row.ProductionIssueNumber)
	row.Quantity, row.StockValue = decimalQuantity(qty), decimalMoney(value)
	return row, row.ID, err
}

func (a *app) inventory(w http.ResponseWriter, r *http.Request, _ principal, auth authentication) error {
	query := r.URL.Query()
	supplier, sku, batch, kind := query.Get("supplierId"), query.Get("skuId"), query.Get("batchId"), query.Get("itemKind")
	if (supplier != "" && !validID(supplier)) || (sku != "" && !validID(sku)) || (batch != "" && !validID(batch)) || (kind != "" && !itemKind(kind)) {
		return invalid("库存筛选参数无效")
	}
	valuation := query.Get("valuation")
	if valuation != "" && valuation != "priced" && valuation != "pending" {
		return invalid("库存计价筛选无效")
	}
	var statement string
	switch query.Get("view") {
	case "", "sources":
		statement = inventorySelect + inventoryScope + inventoryValuation + " AND l.id<?" + inventorySearch + " ORDER BY l.id DESC LIMIT ?"
	case "batches":
		statement = inventoryGroup + inventoryFrom + inventoryScope + inventoryValuation + " AND batch.id||w.id<?" + inventorySearch +
			" GROUP BY batch.id,w.id ORDER BY batch.id||w.id DESC LIMIT ?"
	default:
		return invalid("库存视图无效")
	}
	return readPage(a, w, r, auth, "", statement, scanBalance, func(p principal, q listQuery) []any {
		return append(warehouseScope(p, q), supplier, supplier, sku, sku, batch, batch, kind, kind, valuation, valuation)
	})
}
