package erp

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
)

type customField struct {
	Name    string   `json:"name"`
	Type    string   `json:"type"`
	Value   string   `json:"value"`
	Options []string `json:"options,omitempty"`
	Scan    bool     `json:"scan,omitempty"`
}

func normalizeFields(fields []customField) error {
	if len(fields) > 16 {
		return invalid("最多可添加 16 个自定义字段")
	}
	for i := range fields {
		f := &fields[i]
		f.Name, f.Value = strings.TrimSpace(f.Name), strings.TrimSpace(f.Value)
		duplicate := slices.ContainsFunc(fields[:i], func(prior customField) bool { return strings.EqualFold(prior.Name, f.Name) })
		if !textValid(f.Name, 96) || len(f.Value) > 600 || strings.ContainsRune(f.Value, 0) || duplicate {
			return invalid("自定义字段名称须有效且不重复，内容最多 600 字节")
		}
		if f.Type != "select" && len(f.Options) != 0 {
			return invalid("只有下拉字段可以配置选项")
		}
		if f.Type != "text" && f.Scan {
			return invalid("只有文本字段可以启用扫码录入")
		}
		switch f.Type {
		case "text":
		case "switch":
			if f.Value != "" && f.Value != "true" && f.Value != "false" {
				return invalid("开关请选择开启或关闭")
			}
		case "date":
			if f.Value != "" && !dateValid(f.Value) {
				return invalid("请输入有效的自定义日期")
			}
		case "select":
			if len(f.Options) < 1 || len(f.Options) > 20 {
				return invalid("下拉字段须设置 1 至 20 个选项")
			}
			for j, option := range f.Options {
				option = strings.TrimSpace(option)
				if !textValid(option, 96) || slices.Contains(f.Options[:j], option) {
					return invalid("下拉选项须有效且不重复")
				}
				f.Options[j] = option
			}
			if f.Value != "" && !slices.Contains(f.Options, f.Value) {
				return invalid("自定义字段值不在下拉选项中")
			}
		default:
			return invalid("自定义字段类型无效")
		}
	}
	return nil
}

func fieldsJSON(fields []customField) string {
	if len(fields) == 0 {
		return "[]"
	}
	data, _ := json.Marshal(fields)
	return string(data)
}

func receiptFields(template, fields []customField) ([]customField, error) {
	result := slices.Clone(template)
	for _, field := range fields {
		index := slices.IndexFunc(template, func(rule customField) bool { return strings.EqualFold(rule.Name, field.Name) })
		if index < 0 {
			result = append(result, field)
		} else {
			if template[index].Type != field.Type || !slices.Equal(template[index].Options, field.Options) {
				return nil, conflict("receipt_fields_changed", "商品的入库字段已更新，请重新选择商品")
			}
			result[index].Value = field.Value
		}
	}
	return result, normalizeFields(result)
}

type product struct {
	ID             string        `json:"id"`
	ProductID      string        `json:"productId"`
	Code           string        `json:"code"`
	Name           string        `json:"name"`
	Kind           string        `json:"kind"`
	Unit           string        `json:"unit"`
	Specification  string        `json:"specification"`
	Barcode        string        `json:"barcode"`
	ProductBarcode string        `json:"productBarcode"`
	CustomFields   []customField `json:"customFields"`
	ReceiptFields  []customField `json:"receiptFields"`
	SerialLabel    string        `json:"serialLabel"`
	Version        int           `json:"version"`
}

const productSelect = `SELECT s.id,p.id,s.code,p.name,p.unit,p.custom_fields,p.receipt_fields,p.serial_label,p.version,s.specification,
	COALESCE(b.code,''),COALESCE(common.code,''),p.kind
	FROM skus s JOIN products p ON p.id=s.product_id
	LEFT JOIN catalog_barcodes b ON b.sku_id=s.id
	LEFT JOIN catalog_barcodes common ON common.product_id=p.id AND common.sku_id IS NULL`

func productName(name, specification string) string {
	if specification == "" {
		return name
	}
	return name + "（" + specification + "）"
}

func scanProduct(s rowScanner) (product, string, error) {
	var row product
	var fields, receipt string
	err := s.Scan(&row.ID, &row.ProductID, &row.Code, &row.Name, &row.Unit, &fields, &receipt, &row.SerialLabel, &row.Version,
		&row.Specification, &row.Barcode, &row.ProductBarcode, &row.Kind)
	if err == nil {
		err = json.Unmarshal([]byte(fields), &row.CustomFields)
	}
	if err == nil {
		err = json.Unmarshal([]byte(receipt), &row.ReceiptFields)
	}
	return row, row.ID, err
}

func (a *app) products(w http.ResponseWriter, r *http.Request, _ principal, auth authentication) error {
	barcode := strings.TrimSpace(r.URL.Query().Get("barcode"))
	kind := r.URL.Query().Get("itemKind")
	if barcode != "" && !textValid(barcode, 100) {
		return invalid("条码格式无效")
	}
	if kind != "" && !itemKind(kind) {
		return invalid("商品用途无效")
	}
	return readPage(a, w, r, auth, "", productSelect+` WHERE s.org_id=?
		AND (?='' OR b.code=? OR common.code=?) AND (?='' OR p.kind=?)
		AND s.id<? AND (s.code||' '||p.name||' '||s.specification||' '||COALESCE(b.code,'')||' '||COALESCE(common.code,'')||' '||p.custom_fields)
		LIKE ? ESCAPE '\' ORDER BY s.id DESC LIMIT ?`,
		scanProduct, func(p principal, _ listQuery) []any { return []any{p.OrgID, barcode, barcode, barcode, kind, kind} })
}

type variantInput struct {
	ID            string `json:"id,omitempty"`
	Specification string `json:"specification"`
	Barcode       string `json:"barcode"`
}

type productInput struct {
	Name, Unit, SerialLabel, ProductBarcode string
	CustomFields, ReceiptFields             []customField
	Variants                                []variantInput
	Kind                                    string `json:"kind,omitempty"`
}

func (i *productInput) validate() error {
	if i.Kind != "" && !itemKind(i.Kind) {
		return invalid("请选择普通商品、原材料或成品")
	}
	i.Name, i.Unit, i.SerialLabel = strings.TrimSpace(i.Name), strings.TrimSpace(i.Unit), strings.TrimSpace(i.SerialLabel)
	i.ProductBarcode = strings.TrimSpace(i.ProductBarcode)
	if !textValid(i.Name, 240) || !textValid(i.Unit, 48) || (i.SerialLabel != "" && !textValid(i.SerialLabel, 96)) ||
		(i.ProductBarcode != "" && !textValid(i.ProductBarcode, 100)) {
		return invalid("请输入有效的商品名称、单位、条码及按件码名称")
	}
	if len(i.Variants) < 1 || len(i.Variants) > 50 {
		return invalid("商品须有 1 至 50 个规格")
	}
	names, codes, ids := map[string]bool{}, map[string]bool{}, map[string]bool{}
	if i.ProductBarcode != "" {
		codes[i.ProductBarcode] = true
	}
	for k := range i.Variants {
		v := &i.Variants[k]
		v.Specification, v.Barcode = strings.TrimSpace(v.Specification), strings.TrimSpace(v.Barcode)
		name := strings.ToLower(v.Specification)
		if ((len(i.Variants) > 1 || name != "") && !textValid(v.Specification, 180)) || names[name] {
			return invalid("请填写有效且不重复的规格名称")
		}
		if v.Barcode != "" && (!textValid(v.Barcode, 100) || codes[v.Barcode]) {
			return invalid("规格条码须有效且不可与其他规格或通用码相同")
		}
		if v.ID != "" && (!validID(v.ID) || ids[v.ID]) {
			return invalid("规格编号无效或重复")
		}
		names[name], ids[v.ID] = true, true
		if v.Barcode != "" {
			codes[v.Barcode] = true
		}
	}
	if err := normalizeFields(i.CustomFields); err != nil {
		return err
	}
	return normalizeFields(i.ReceiptFields)
}

func nextCatalogCode(ctx context.Context, tx *sql.Tx, p principal, kind string) (string, error) {
	today, err := orgDate(time.Now(), p)
	if err != nil {
		return "", err
	}
	var sequence int
	err = tx.QueryRowContext(ctx, `INSERT INTO catalog_daily_sequences VALUES(?,?,?,1)
		ON CONFLICT(org_id,business_date,kind) DO UPDATE SET last_number=last_number+1 WHERE last_number<9999
		RETURNING last_number`, p.OrgID, today, kind).Scan(&sequence)
	if errors.Is(err, sql.ErrNoRows) {
		return "", conflict("catalog_limit", "当日该类档案编码已用完")
	}
	prefix := map[string]string{"sku": "", "warehouse": "WH", "supplier": "SUP"}[kind]
	return fmt.Sprintf("%s%s%04d", prefix, strings.ReplaceAll(today, "-", ""), sequence), err
}

func (a *app) productDetails(w http.ResponseWriter, r *http.Request, p principal, _ authentication) error {
	target := r.PathValue("id")
	if !validID(target) {
		return notFound
	}
	tx, err := a.db.BeginTx(r.Context(), nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	ctx := r.Context()
	item, _, err := scanProduct(tx.QueryRowContext(ctx, productSelect+" WHERE s.org_id=? AND s.id=?", p.OrgID, target))
	if errors.Is(err, sql.ErrNoRows) {
		return notFound
	}
	if err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT s.id,s.code,s.specification,COALESCE(b.code,'') FROM skus s
		LEFT JOIN catalog_barcodes b ON b.sku_id=s.id WHERE s.product_id=? ORDER BY s.code`, item.ProductID)
	if err != nil {
		return err
	}
	defer rows.Close()
	type variant struct {
		variantInput
		Code string `json:"code"`
	}
	variants := []variant{}
	for rows.Next() {
		var row variant
		if err := rows.Scan(&row.ID, &row.Code, &row.Specification, &row.Barcode); err != nil {
			return err
		}
		variants = append(variants, row)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	send(w, 200, struct {
		Item     product   `json:"item"`
		Variants []variant `json:"variants"`
	}{item, variants})
	return nil
}

func (a *app) saveProduct(w http.ResponseWriter, r *http.Request, _ principal, auth authentication) error {
	var input productInput
	if err := read(w, r, &input); err != nil {
		return err
	}
	if err := input.validate(); err != nil {
		return err
	}
	target, tag := r.PathValue("id"), r.Header.Get("If-Match")
	status, operation := 201, "catalog.sku.create"
	if r.Method == "PUT" {
		if !validID(target) {
			return notFound
		}
		if tag == "" {
			return problem{428, "version_required", "缺少商品版本，请重新加载"}
		}
		status, operation = 200, "catalog.sku.update/"+target
	}
	return a.write(w, r, auth, "admin", operation, struct {
		Fields productInput
		Tag    string
	}{input, tag}, status, func(ctx context.Context, tx *sql.Tx, p principal) (writeResult, error) {
		var result writeResult
		productID := id()
		kind := input.Kind
		result.Version = 1
		known := map[string]string{}
		if target != "" {
			old, _, err := scanProduct(tx.QueryRowContext(ctx, productSelect+" WHERE s.org_id=? AND s.id=?", p.OrgID, target))
			if errors.Is(err, sql.ErrNoRows) {
				return result, notFound
			}
			if err != nil {
				return result, err
			}
			if tag != versionTag(old.Version) {
				return result, problem{412, "version_conflict", "商品已被修改，请重新加载"}
			}
			productID, result.Version = old.ProductID, old.Version+1
			if kind == "" {
				kind = old.Kind
			}
			known, err = prepareVariants(ctx, tx, old, input)
			if err != nil {
				return result, err
			}
		}
		if kind == "" {
			kind = "goods"
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO products(id,org_id,name,custom_fields,receipt_fields,serial_label,unit,version,kind)
			VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET name=excluded.name,custom_fields=excluded.custom_fields,
			receipt_fields=excluded.receipt_fields,serial_label=excluded.serial_label,unit=excluded.unit,version=excluded.version,kind=excluded.kind`,
			productID, p.OrgID, input.Name, fieldsJSON(input.CustomFields), fieldsJSON(input.ReceiptFields), input.SerialLabel, input.Unit, result.Version, kind)
		if err != nil {
			return result, err
		}
		if err := addBarcode(ctx, tx, p.OrgID, productID, "", input.ProductBarcode); err != nil {
			return result, err
		}
		for _, variant := range input.Variants {
			sku, code := variant.ID, known[variant.ID]
			if sku == "" {
				sku = id()
				code, err = nextCatalogCode(ctx, tx, p, "sku")
				if err != nil {
					return result, err
				}
				_, err = tx.ExecContext(ctx, "INSERT INTO skus(id,org_id,product_id,code,specification) VALUES(?,?,?,?,?)", sku, p.OrgID, productID, code, variant.Specification)
			} else if code == "" {
				return result, invalid("所选规格不属于当前商品")
			} else {
				_, err = tx.ExecContext(ctx, "UPDATE skus SET specification=? WHERE id=?", variant.Specification, sku)
			}
			if err != nil {
				return result, err
			}
			if result.ID == "" || sku == target {
				result.ID, result.Number = sku, code
			}
			if err := addBarcode(ctx, tx, p.OrgID, productID, sku, variant.Barcode); err != nil {
				return result, err
			}
		}
		return result, nil
	})
}

func itemKind(kind string) bool {
	return kind == "goods" || kind == "material" || kind == "finished"
}

func addBarcode(ctx context.Context, tx *sql.Tx, org, productID, sku, barcode string) error {
	if barcode == "" {
		return nil
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO catalog_barcodes VALUES(?,?,NULLIF(?,''),?) ON CONFLICT(org_id,code) DO NOTHING`, org, productID, sku, barcode)
	return created(result, err, "商品条码已存在")
}

func prepareVariants(ctx context.Context, tx *sql.Tx, old product, input productInput) (map[string]string, error) {
	kept := map[string]bool{}
	for _, variant := range input.Variants {
		kept[variant.ID] = true
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,code,EXISTS(SELECT 1 FROM stock_lines WHERE sku_id=skus.id)
		OR EXISTS(SELECT 1 FROM stock_documents WHERE production_sku_id=skus.id)
		FROM skus WHERE product_id=?`, old.ProductID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	known := map[string]string{}
	for rows.Next() {
		var sku, code string
		var posted bool
		if err := rows.Scan(&sku, &code, &posted); err != nil {
			return nil, err
		}
		if posted && (!kept[sku] || input.Unit != old.Unit || (input.SerialLabel == "") != (old.SerialLabel == "")) {
			return nil, conflict("sku_in_use", "已有库存流水的规格须保留，同一商品须保留基本单位及 SN 录入规则")
		}
		known[sku] = code
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM catalog_barcodes WHERE product_id=?", old.ProductID); err != nil {
		return nil, err
	}
	// Temporary names permit swaps without leaving transitional values in the committed catalog.
	if _, err := tx.ExecContext(ctx, "UPDATE skus SET specification=char(0)||id WHERE product_id=?", old.ProductID); err != nil {
		return nil, err
	}
	for sku := range known {
		if kept[sku] {
			continue
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM skus WHERE id=?", sku); err != nil {
			return nil, err
		}
		delete(known, sku)
	}
	return known, nil
}
