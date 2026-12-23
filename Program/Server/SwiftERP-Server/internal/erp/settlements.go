package erp

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"
)

type receivingAccount struct {
	Method   string `json:"method"`
	Name     string `json:"name"`
	Account  string `json:"account"`
	Bank     string `json:"bank"`
	QR       string `json:"qr"`
	Default  bool   `json:"default"`
	Disabled bool   `json:"disabled"`
}

func validPaymentMethod(method string) bool {
	switch method {
	case "bank", "wechat", "alipay", "unionpay", "cash", "other":
		return true
	}
	return false
}

func validateReceivingAccounts(accounts []receivingAccount) error {
	if len(accounts) > 12 {
		return invalid("最多设置 12 条收款方式")
	}
	defaults := 0
	for i := range accounts {
		row := &accounts[i]
		row.Name = strings.TrimSpace(row.Name)
		row.Account = strings.TrimSpace(row.Account)
		row.Bank = strings.TrimSpace(row.Bank)
		if !validPaymentMethod(row.Method) || row.Method == "cash" || row.Method == "other" ||
			!textValid(row.Name, 180) || (row.Account != "" && !textValid(row.Account, 180)) ||
			(row.Bank != "" && (row.Method != "bank" || !textValid(row.Bank, 240))) {
			return invalid("请填写有效的收款渠道、户名及账号资料")
		}
		if (row.Account == "" && row.QR == "") || (row.Method == "bank" && (row.QR != "" || row.Account == "")) {
			return invalid("请填写账号或导入收款码，银行卡方式须填写账号")
		}
		if row.QR != "" && (len(row.QR) > 1024 || strings.TrimSpace(row.QR) != row.QR ||
			strings.ContainsFunc(row.QR, unicode.IsControl)) {
			return invalid("收款码内容无效或过长，请重新导入官方收款码")
		}
		if row.Disabled && row.Default {
			return invalid("停用的收款方式不能设为默认项")
		}
		if row.Default {
			defaults++
		}
	}
	if defaults > 1 {
		return invalid("只能选择一条默认收款方式")
	}
	return nil
}

func receivingJSON(accounts []receivingAccount) string {
	if len(accounts) == 0 {
		return "[]"
	}
	value, _ := json.Marshal(accounts)
	return string(value)
}

type receivingDetails struct {
	Version  int                `json:"version"`
	Accounts []receivingAccount `json:"accounts"`
}

func readReceiving(ctx context.Context, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, org, supplier string) (receivingDetails, error) {
	var result receivingDetails
	var data string
	err := db.QueryRowContext(ctx, "SELECT version,receiving_accounts FROM suppliers WHERE org_id=? AND id=?", org, supplier).Scan(&result.Version, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return result, notFound
	}
	if err != nil {
		return result, err
	}
	err = json.Unmarshal([]byte(data), &result.Accounts)
	return result, err
}

func (a *app) receivingAccounts(w http.ResponseWriter, r *http.Request, p principal, _ authentication) error {
	accounts, err := readReceiving(r.Context(), a.db, p.OrgID, r.PathValue("id"))
	if err == nil {
		send(w, 200, accounts)
	}
	return err
}

type settlementInput struct {
	SupplierID, WarehouseID string
	DocumentIDs             []string
	Amount, Method          string
	Reference, Note         string
	AccountIndex            *int
	SupplierVersion         int
}

type settlementReceipt struct {
	id, date string
	sequence int64
	balance  int64
}

func (a *app) postSettlement(w http.ResponseWriter, r *http.Request, _ principal, auth authentication) error {
	var input settlementInput
	if err := read(w, r, &input); err != nil {
		return err
	}
	amount, err := parseMoney(input.Amount)
	if err != nil || amount <= 0 || !validPaymentMethod(input.Method) || !validID(input.SupplierID) ||
		(input.WarehouseID != "" && !validID(input.WarehouseID)) || len(input.DocumentIDs) < 1 || len(input.DocumentIDs) > 50 {
		return invalid("请选择同一供应商的 1 至 50 张入库单，并填写有效的付款金额及方式")
	}
	slices.Sort(input.DocumentIDs)
	for i, target := range input.DocumentIDs {
		if !documentID.MatchString(target) || (i > 0 && input.DocumentIDs[i-1] == target) {
			return invalid("入库单编号无效或重复")
		}
	}
	input.Amount = decimalMoney(amount)
	input.Reference, input.Note = strings.TrimSpace(input.Reference), strings.TrimSpace(input.Note)
	if (input.Reference != "" && !textValid(input.Reference, 120)) || len(input.Note) > 600 || strings.ContainsRune(input.Note, 0) {
		return invalid("付款流水号或备注无效")
	}
	return a.write(w, r, auth, "admin", "supplier.settlement.post", input, 201, func(ctx context.Context, tx *sql.Tx, p principal) (writeResult, error) {
		var result writeResult
		now := time.Now()
		date, err := orgDate(now, p)
		if err != nil {
			return result, err
		}
		accounts, err := readReceiving(ctx, tx, p.OrgID, input.SupplierID)
		if err != nil {
			return result, err
		}
		var name, tail string
		var version int
		if input.AccountIndex != nil {
			index := *input.AccountIndex
			if accounts.Version != input.SupplierVersion || index < 0 || index >= len(accounts.Accounts) ||
				accounts.Accounts[index].Method != input.Method || accounts.Accounts[index].Disabled {
				return result, conflict("receiving_account_changed", "收款资料已更新，请先核对原付款或重新选择收款方式")
			}
			account := accounts.Accounts[index]
			name, version = account.Name, accounts.Version
			runes := []rune(account.Account)
			if len(runes) > 4 {
				tail = string(runes[len(runes)-4:])
			}
		}
		receipts := make([]settlementReceipt, 0, len(input.DocumentIDs))
		var total int64
		for _, target := range input.DocumentIDs {
			var entry settlementReceipt
			entry.id = target
			err := tx.QueryRowContext(ctx, `SELECT d.business_date,d.seq,`+outstandingAmount+`
				FROM stock_documents d WHERE d.id=? AND d.org_id=? AND d.supplier_id=? AND d.type='receipt' AND d.amount IS NOT NULL
				AND (?='' OR d.warehouse_id=?) AND (?='' OR d.warehouse_id=?)
				AND NOT EXISTS(SELECT 1 FROM stock_documents r WHERE r.reverses_id=d.id)`,
				target, p.OrgID, input.SupplierID, input.WarehouseID, input.WarehouseID, p.User.WarehouseID, p.User.WarehouseID).
				Scan(&entry.date, &entry.sequence, &entry.balance)
			if errors.Is(err, sql.ErrNoRows) || (err == nil && (entry.balance <= 0 || entry.date > date)) {
				return result, conflict("settlement_changed", "待付款入库单已变更，请重新查询")
			}
			if err != nil {
				return result, err
			}
			total += entry.balance
			receipts = append(receipts, entry)
		}
		if amount > total {
			return result, conflict("payment_exceeds_outstanding", "付款金额超过所选入库单的未付余额")
		}
		slices.SortFunc(receipts, func(a, b settlementReceipt) int {
			if byDate := cmp.Compare(a.date, b.date); byDate != 0 {
				return byDate
			}
			return cmp.Compare(a.sequence, b.sequence)
		})
		head := settlementHead{supplier: input.SupplierID, amount: amount, method: input.Method, reference: input.Reference,
			date: date, name: name, tail: tail, version: version}
		result, err = insertSettlement(ctx, tx, p, head, now)
		if err != nil {
			return result, err
		}
		for _, entry := range receipts {
			portion := min(amount, entry.balance)
			if _, err := insertPayment(ctx, tx, p.User.ID, entry.id, portion, input.Method, input.Reference, input.Note, date, now, "", result.ID); err != nil {
				return result, err
			}
			amount -= portion
			if amount == 0 {
				break
			}
		}
		return result, nil
	})
}

type settlementHead struct {
	supplier, method, reference, date string
	amount                            int64
	name, tail                        string
	version                           int
}

func insertSettlement(ctx context.Context, tx *sql.Tx, p principal, head settlementHead, now time.Time) (writeResult, error) {
	result := writeResult{ID: orderedID()}
	record, err := tx.ExecContext(ctx, `INSERT INTO supplier_settlements(id,org_id,supplier_id,actor_id,
		amount,method,receiving_name,receiving_tail,receiving_version,reference,business_date,posted_at)
		VALUES(?,?,?,?,?,?,?,?,NULLIF(?,0),?,?,?) ON CONFLICT DO NOTHING`,
		result.ID, p.OrgID, head.supplier, p.User.ID, head.amount, head.method, head.name, head.tail, head.version,
		head.reference, head.date, timestamp(now))
	if err := created(record, err, "该渠道的付款流水号已登记"); err != nil {
		return result, err
	}
	seq, err := record.LastInsertId()
	if err != nil {
		return result, err
	}
	result.Number = fmt.Sprintf("PAY-%06d", seq)
	return result, nil
}
