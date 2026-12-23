package erp

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const currency = "CNY"
const maxAmount int64 = 1_000_000_000_000

var moneyPattern = regexp.MustCompile(`^[0-9]{1,11}(\.[0-9]{1,2})?$`)

func parseMoney(value string) (int64, error) {
	if !moneyPattern.MatchString(value) {
		return 0, invalid("金额须为非负数，最多两位小数")
	}
	whole, fraction, _ := strings.Cut(value, ".")
	units, _ := strconv.ParseInt(whole, 10, 64)
	minor, _ := strconv.ParseInt((fraction + "00")[:2], 10, 64)
	amount := units*100 + minor
	if amount > maxAmount {
		return 0, invalid("金额超出单据上限")
	}
	return amount, nil
}

func decimalMoney(value int64) string {
	if value < 0 {
		return "-" + decimalMoney(-value)
	}
	return fmt.Sprintf("%d.%02d", value/100, value%100)
}

func nullableMoney(value sql.NullInt64) string {
	if !value.Valid {
		return ""
	}
	return decimalMoney(value.Int64)
}

func optionalPrice(value string) (sql.NullInt64, error) {
	if value == "" {
		return sql.NullInt64{}, nil
	}
	amount, err := parseMoney(value)
	return sql.NullInt64{Int64: amount, Valid: err == nil}, err
}

func roundedAmount(amount, quantity, divisor int64) (int64, bool) {
	product := new(big.Int).Mul(big.NewInt(amount), big.NewInt(quantity))
	product.Add(product, big.NewInt(divisor/2))
	product.Quo(product, big.NewInt(divisor))
	return product.Int64(), product.IsInt64()
}

func orgDate(now time.Time, p principal) (string, error) {
	zone, err := time.LoadLocation(p.Timezone)
	if err != nil {
		return "", err
	}
	return now.In(zone).Format(time.DateOnly), nil
}

func dateValid(value string) bool {
	parsed, err := time.Parse(time.DateOnly, value)
	return err == nil && parsed.Year() >= 1 && parsed.Format(time.DateOnly) == value
}

func dateRange(r *http.Request) (from, to string, err error) {
	from, to = r.URL.Query().Get("from"), r.URL.Query().Get("to")
	if (from != "" && !dateValid(from)) || (to != "" && !dateValid(to)) || (from != "" && to != "" && from > to) {
		err = invalid("日期范围无效，请使用 YYYY-MM-DD")
	}
	return
}

type supplierInput struct {
	Name, Contact, Phone, Note string
	CustomFields               []customField
	ReceivingAccounts          []receivingAccount
}

func (i *supplierInput) validate() error {
	i.Name = strings.TrimSpace(i.Name)
	i.Contact, i.Phone, i.Note = strings.TrimSpace(i.Contact), strings.TrimSpace(i.Phone), strings.TrimSpace(i.Note)
	if !textValid(i.Name, 240) ||
		(i.Contact != "" && !textValid(i.Contact, 120)) || (i.Phone != "" && !textValid(i.Phone, 80)) ||
		len(i.Note) > 600 || strings.ContainsRune(i.Note, 0) {
		return invalid("请输入有效的供应商名称，并检查联系人、电话和备注")
	}
	if err := validateReceivingAccounts(i.ReceivingAccounts); err != nil {
		return err
	}
	return normalizeFields(i.CustomFields)
}

type supplier struct {
	ID           string        `json:"id"`
	Code         string        `json:"code"`
	Name         string        `json:"name"`
	Contact      string        `json:"contact"`
	Phone        string        `json:"phone"`
	Note         string        `json:"note"`
	Version      int           `json:"version"`
	Outstanding  string        `json:"outstanding"`
	CustomFields []customField `json:"customFields"`
}

const payableCondition = `d.type='receipt' AND d.supplier_id IS NOT NULL
	AND NOT EXISTS(SELECT 1 FROM stock_documents reversal WHERE reversal.reverses_id=d.id)`
const paidAmount = `COALESCE((SELECT SUM(sp.amount) FROM supplier_payments sp WHERE sp.document_id=d.id),0)`
const outstandingAmount = `COALESCE(d.amount,0)-(` + paidAmount + `)`

func (a *app) suppliers(w http.ResponseWriter, r *http.Request, _ principal, auth authentication) error {
	from, to, err := dateRange(r)
	if err != nil {
		return err
	}
	return readPage(a, w, r, auth, "", `WITH filter(org_id,warehouse_id,date_from,date_to) AS (VALUES(?,?,?,?))
		SELECT s.id,s.code,s.name,s.contact,s.phone,s.note,s.version,s.custom_fields,
		COALESCE((SELECT SUM(`+outstandingAmount+`) FROM stock_documents d WHERE d.org_id=s.org_id AND d.supplier_id=s.id
			AND (f.warehouse_id='' OR d.warehouse_id=f.warehouse_id) AND `+payableCondition+`),0)
		FROM suppliers s JOIN filter f ON f.org_id=s.org_id
		WHERE ((f.date_from='' AND f.date_to='') OR EXISTS(SELECT 1 FROM stock_documents d
			WHERE d.org_id=s.org_id AND d.supplier_id=s.id AND d.type='receipt'
			AND (f.warehouse_id='' OR d.warehouse_id=f.warehouse_id)
			AND (f.date_from='' OR d.business_date>=f.date_from) AND (f.date_to='' OR d.business_date<=f.date_to)))
		AND s.id<? AND (s.code||' '||s.name||' '||s.contact||' '||s.phone||' '||s.custom_fields) LIKE ? ESCAPE '\'
		ORDER BY s.id DESC LIMIT ?`, func(s rowScanner) (supplier, string, error) {
		var row supplier
		var outstanding int64
		var fields string
		err := s.Scan(&row.ID, &row.Code, &row.Name, &row.Contact, &row.Phone, &row.Note, &row.Version, &fields, &outstanding)
		if err == nil {
			err = json.Unmarshal([]byte(fields), &row.CustomFields)
		}
		row.Outstanding = decimalMoney(outstanding)
		return row, row.ID, err
	}, func(p principal, q listQuery) []any { return []any{p.OrgID, q.warehouse, from, to} })
}

func (a *app) saveSupplier(w http.ResponseWriter, r *http.Request, _ principal, auth authentication) error {
	target, tag := r.PathValue("id"), r.Header.Get("If-Match")
	var input supplierInput
	if err := read(w, r, &input); err != nil {
		return err
	}
	if err := input.validate(); err != nil {
		return err
	}
	if r.Method == "POST" {
		return a.write(w, r, auth, "admin", "supplier.create", input, 201, func(ctx context.Context, tx *sql.Tx, p principal) (writeResult, error) {
			result := writeResult{ID: id(), Version: 1}
			code, err := nextCatalogCode(ctx, tx, p, "supplier")
			if err != nil {
				return result, err
			}
			result.Number = code
			_, err = tx.ExecContext(ctx, `INSERT INTO suppliers(id,org_id,code,name,contact,phone,note,custom_fields,receiving_accounts)
				VALUES(?,?,?,?,?,?,?,?,?)`, result.ID, p.OrgID, code, input.Name, input.Contact, input.Phone, input.Note,
				fieldsJSON(input.CustomFields), receivingJSON(input.ReceivingAccounts))
			return result, err
		})
	}
	if !validID(target) {
		return notFound
	}
	if tag == "" {
		return problem{428, "version_required", "缺少供应商版本，请重新加载"}
	}
	return a.write(w, r, auth, "admin", "supplier.update/"+target, struct {
		Fields supplierInput
		Tag    string
	}{input, tag}, 200, func(ctx context.Context, tx *sql.Tx, p principal) (writeResult, error) {
		var result writeResult
		var version int
		err := tx.QueryRowContext(ctx, "SELECT version FROM suppliers WHERE org_id=? AND id=?", p.OrgID, target).Scan(&version)
		if errors.Is(err, sql.ErrNoRows) {
			return result, notFound
		}
		if err != nil {
			return result, err
		}
		if tag != versionTag(version) {
			return result, problem{412, "version_conflict", "供应商已被修改，请重新加载"}
		}
		_, err = tx.ExecContext(ctx, `UPDATE suppliers SET name=?,contact=?,phone=?,note=?,custom_fields=?,receiving_accounts=?,version=version+1
			WHERE org_id=? AND id=?`, input.Name, input.Contact, input.Phone, input.Note, fieldsJSON(input.CustomFields),
			receivingJSON(input.ReceivingAccounts), p.OrgID, target)
		return writeResult{ID: target, Version: version + 1}, err
	})
}

type payment struct {
	ID               string `json:"id"`
	Amount           string `json:"amount"`
	Method           string `json:"method"`
	Reference        string `json:"reference"`
	Note             string `json:"note"`
	BusinessDate     string `json:"businessDate"`
	SettlementNumber string `json:"settlementNumber"`
	ReceivingName    string `json:"receivingName"`
	ReceivingTail    string `json:"receivingTail"`
	PostedAt         string `json:"postedAt"`
	ReversesID       string `json:"reversesId"`
	ReversedByID     string `json:"reversedById"`
}

func (a *app) payments(w http.ResponseWriter, r *http.Request, _ principal, auth authentication) error {
	target := r.PathValue("id")
	return readPage(a, w, r, auth, "", `SELECT sp.id,sp.amount,sp.method,sp.reference,sp.note,sp.business_date,sp.posted_at,printf('PAY-%06d', st.seq),st.receiving_name,st.receiving_tail,
		COALESCE(sp.reverses_id,''),COALESCE((SELECT rev.id FROM supplier_payments rev WHERE rev.reverses_id=sp.id),'')
		FROM supplier_payments sp JOIN stock_documents d ON d.id=sp.document_id JOIN supplier_settlements st ON st.id=sp.settlement_id
		WHERE d.org_id=? AND (?='' OR d.warehouse_id=?) AND d.id=? AND sp.id<?
		AND (sp.reference||' '||sp.note) LIKE ? ESCAPE '\' ORDER BY sp.id DESC LIMIT ?`, func(s rowScanner) (payment, string, error) {
		var row payment
		var amount int64
		err := s.Scan(&row.ID, &amount, &row.Method, &row.Reference, &row.Note, &row.BusinessDate, &row.PostedAt, &row.SettlementNumber, &row.ReceivingName, &row.ReceivingTail, &row.ReversesID, &row.ReversedByID)
		row.Amount = decimalMoney(amount)
		return row, row.ID, err
	}, func(p principal, q listQuery) []any { return append(warehouseScope(p, q), target) })
}

type paymentInput struct {
	Amount, Method, Reference, Note, BusinessDate string
}

func (a *app) postPayment(w http.ResponseWriter, r *http.Request, _ principal, auth authentication) error {
	target := r.PathValue("id")
	if !documentID.MatchString(target) {
		return notFound
	}
	var input paymentInput
	if err := read(w, r, &input); err != nil {
		return err
	}
	amount, err := parseMoney(input.Amount)
	if err != nil || amount == 0 {
		return invalid("付款金额须大于零，最多两位小数且不超过单据上限")
	}
	input.Amount = decimalMoney(amount)
	if !validPaymentMethod(input.Method) {
		return invalid("请选择付款方式")
	}
	input.Reference, input.Note = strings.TrimSpace(input.Reference), strings.TrimSpace(input.Note)
	if len(input.Reference) > 120 || len(input.Note) > 600 || strings.ContainsRune(input.Reference+input.Note, 0) ||
		(input.BusinessDate != "" && !dateValid(input.BusinessDate)) {
		return invalid("付款日期、付款编号或备注无效")
	}
	return a.write(w, r, auth, "admin", "supplier.payment.post/"+target, input, 201,
		func(ctx context.Context, tx *sql.Tx, p principal) (writeResult, error) {
			var result writeResult
			doc, err := documentByID(ctx, tx, p, target)
			if err != nil {
				return result, err
			}
			remaining, _ := parseMoney(doc.Outstanding)
			if doc.Type != "receipt" || doc.SupplierID == "" || doc.ReversedByID != "" || amount > remaining {
				return result, conflict("payment_exceeds_outstanding", "付款金额超过此入库单未付金额")
			}
			now := time.Now()
			today, err := orgDate(now, p)
			if err != nil {
				return result, err
			}
			date := input.BusinessDate
			if date == "" {
				date = today
			}
			if date < doc.BusinessDate || date > today {
				return result, invalid("付款日期须介于入库业务日与今天之间")
			}
			var lastDate string
			err = tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(business_date),'') FROM supplier_payments WHERE document_id=?`, target).Scan(&lastDate)
			if err != nil {
				return result, err
			}
			if date < lastDate {
				return result, invalid("付款日期不能早于该单据最近的结算记录")
			}
			head := settlementHead{supplier: doc.SupplierID, amount: amount, method: input.Method, reference: input.Reference, date: date}
			settlement, err := insertSettlement(ctx, tx, p, head, now)
			if err != nil {
				return result, err
			}
			return insertPayment(ctx, tx, p.User.ID, target, amount, input.Method, input.Reference, input.Note, date, now, "", settlement.ID)
		})
}

func (a *app) reversePayment(w http.ResponseWriter, r *http.Request, _ principal, auth authentication) error {
	target, original := r.PathValue("id"), r.PathValue("payment")
	if !documentID.MatchString(target) || !documentID.MatchString(original) {
		return notFound
	}
	var input struct{ Note string }
	if err := read(w, r, &input); err != nil {
		return err
	}
	input.Note = strings.TrimSpace(input.Note)
	if !textValid(input.Note, 600) {
		return invalid("请输入付款冲销原因")
	}
	return a.write(w, r, auth, "admin", "supplier.payment.reverse/"+target+"/"+original, input, 201,
		func(ctx context.Context, tx *sql.Tx, p principal) (writeResult, error) {
			var result writeResult
			if _, err := documentByID(ctx, tx, p, target); err != nil {
				return result, err
			}
			var amount int64
			var method, reference, settlement string
			var reversed bool
			err := tx.QueryRowContext(ctx, `SELECT sp.amount,sp.method,sp.reference,sp.settlement_id,
				EXISTS(SELECT 1 FROM supplier_payments WHERE reverses_id=sp.id)
				FROM supplier_payments sp WHERE id=? AND document_id=?`, original, target).Scan(&amount, &method, &reference, &settlement, &reversed)
			if errors.Is(err, sql.ErrNoRows) {
				return result, notFound
			}
			if err != nil {
				return result, err
			}
			if reversed || amount < 0 {
				return result, conflict("already_reversed", "该付款已冲销或为冲销记录")
			}
			now := time.Now()
			date, err := orgDate(now, p)
			if err != nil {
				return result, err
			}
			return insertPayment(ctx, tx, p.User.ID, target, -amount, method, reference, input.Note, date, now, original, settlement)
		})
}

func insertPayment(ctx context.Context, tx *sql.Tx, actor, document string, amount int64, method, reference, note, date string, now time.Time, reverses, settlement string) (writeResult, error) {
	result := writeResult{ID: orderedID()}
	_, err := tx.ExecContext(ctx, `INSERT INTO supplier_payments(id,document_id,actor_id,amount,method,reference,note,business_date,posted_at,reverses_id,settlement_id)
		VALUES(?,?,?,?,?,?,?,?,?,NULLIF(?,''),?)`, result.ID, document, actor, amount, method, reference, note, date, timestamp(now), reverses, settlement)
	return result, err
}
