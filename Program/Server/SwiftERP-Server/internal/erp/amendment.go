package erp

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

type amendmentLine struct {
	ID           string
	UnitPrice    string
	CustomFields []customField
}

func (a *app) amendDocument(w http.ResponseWriter, r *http.Request, _ principal, auth authentication) error {
	target, tag := r.PathValue("id"), r.Header.Get("If-Match")
	if tag == "" {
		return problem{428, "version_required", "缺少单据版本，请重新打开单据"}
	}
	var input struct {
		Note, DueDate, Reason string
		Lines                 []amendmentLine
	}
	if err := read(w, r, &input); err != nil {
		return err
	}
	input.Note, input.Reason = strings.TrimSpace(input.Note), strings.TrimSpace(input.Reason)
	if !noteValid(input.Note) || !textValid(input.Reason, 240) || (input.DueDate != "" && !dateValid(input.DueDate)) ||
		len(input.Lines) < 1 || len(input.Lines) > maxDocumentLines {
		return invalid("请输入有效的修改原因、备注和付款到期日")
	}
	newLines := make(map[string]amendmentLine, len(input.Lines))
	for i := range input.Lines {
		l := &input.Lines[i]
		if _, exists := newLines[l.ID]; exists {
			return invalid("明细不能重复")
		}
		price, err := optionalPrice(l.UnitPrice)
		if err != nil {
			return err
		}
		l.UnitPrice = nullableMoney(price)
		if err := normalizeFields(l.CustomFields); err != nil {
			return err
		}
		newLines[l.ID] = *l
	}
	return a.write(w, r, auth, "write", "inventory.document.amend/"+target, struct {
		Body any
		Tag  string
	}{input, tag}, 200,
		func(ctx context.Context, tx *sql.Tx, p principal) (writeResult, error) {
			var result writeResult
			doc, err := documentByID(ctx, tx, p, target)
			if err != nil {
				return result, err
			}
			if tag != versionTag(doc.Version) {
				return result, problem{412, "version_conflict", "单据已被修改，请重新打开"}
			}
			if doc.Type == "reversal" || doc.ReversedByID != "" {
				return result, conflict("already_reversed", "已冲销单据和冲销记录不能修改")
			}
			if len(doc.Lines) != len(newLines) {
				return result, invalid("请提交此单的全部明细")
			}
			if input.DueDate != "" && (doc.SupplierID == "" || input.DueDate < doc.BusinessDate) {
				return result, invalid("付款到期日须用于有供应商的入库单，且不早于入库业务日")
			}
			repriced := false
			for _, old := range doc.Lines {
				line, ok := newLines[old.ID]
				if !ok {
					return result, invalid("单据明细与原单不符")
				}
				if old.UnitPrice != line.UnitPrice && doc.Paid != "0.00" {
					return result, conflict("receipt_has_payments", "修改入库价格前，请先冲销该单据的付款")
				}
				if old.UnitPrice != line.UnitPrice && (doc.ProductionOutput != "" || doc.ProductionIssueID != "") {
					return result, conflict("production_price_managed", "生产成本由实际领料和加工费结转")
				}
				if err := amendLine(ctx, tx, doc.Type, old, line); err != nil {
					return result, err
				}
				repriced = repriced || old.UnitPrice != line.UnitPrice
			}
			if repriced && doc.Type == "receipt" {
				if err := revalueProductionFrom(ctx, tx, target); err != nil {
					return result, err
				}
			}
			if err := updateDocumentAmount(ctx, tx, target); err != nil {
				return result, err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE stock_documents SET note=?,due_date=?,version=version+1 WHERE id=?`, input.Note, input.DueDate, target); err != nil {
				return result, err
			}
			before, err := json.Marshal(doc)
			if err != nil {
				return result, err
			}
			_, err = tx.ExecContext(ctx, `INSERT INTO document_amendments VALUES(?,?,?,?,?,?,?)`, id(), target, doc.Version+1, p.User.ID, input.Reason, string(before), timestamp(time.Now()))
			return writeResult{ID: target, Number: doc.Number, Version: doc.Version + 1}, err
		})
}

func amendLine(ctx context.Context, tx *sql.Tx, kind string, old documentLine, line amendmentLine) error {
	price, _ := optionalPrice(line.UnitPrice)
	qty, _ := parseQuantity(strings.TrimPrefix(old.Quantity, "-"))
	amount, err := lineAmount(price, qty)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE stock_lines SET custom_fields=?,unit_price=?,amount=? WHERE id=?`,
		fieldsJSON(line.CustomFields), price, amount, line.ID); err != nil {
		return err
	}
	if kind == "receipt" && old.UnitPrice != line.UnitPrice {
		return revalueLot(ctx, tx, line.ID, qty, amount)
	}
	return nil
}

// Replays one receipt's cost allocations in posting order. Sales amounts stay
// independent of cost, and a shipment reversal restores that shipment's cents.
func revalueLot(ctx context.Context, tx *sql.Tx, source string, quantity int64, amount sql.NullInt64) error {
	rows, err := tx.QueryContext(ctx, `SELECT l.id,l.quantity,COALESCE(l.reverses_line_id,'') FROM stock_lines l
		JOIN stock_documents d ON d.id=l.document_id WHERE l.source_line_id=? ORDER BY d.seq,l.position`, source)
	if err != nil {
		return err
	}
	defer rows.Close()
	type movement struct {
		id, reverses string
		quantity     int64
	}
	var movements []movement
	for rows.Next() {
		var m movement
		if err := rows.Scan(&m.id, &m.quantity, &m.reverses); err != nil {
			return err
		}
		movements = append(movements, m)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	value := amount.Int64
	costs := make(map[string]int64, len(movements))
	if _, err := tx.ExecContext(ctx, "UPDATE stock_lines SET value_delta=?,cost_known=? WHERE id=?", value, amount.Valid, source); err != nil {
		return err
	}
	for _, m := range movements {
		var delta int64
		switch {
		case m.reverses != "":
			cost, found := costs[m.reverses]
			if !found {
				return conflict("valuation_conflict", "无法匹配库存冲销的来源明细")
			}
			delta = -cost
		case m.quantity < 0 && quantity >= -m.quantity:
			cost, _ := roundedAmount(value, -m.quantity, quantity)
			delta = -cost
		default:
			return conflict("valuation_conflict", "库存批次余额与出库流水不一致")
		}
		quantity += m.quantity
		value += delta
		costs[m.id] = delta
		if _, err := tx.ExecContext(ctx, "UPDATE stock_lines SET value_delta=?,cost_known=? WHERE id=?", delta, amount.Valid, m.id); err != nil {
			return err
		}
	}
	return saveLot(ctx, tx, source, quantity, value)
}
