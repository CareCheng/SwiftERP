package erp

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

type productionPosting struct {
	OutputSKUID    string `json:"outputSkuId,omitempty"`
	IssueID        string `json:"issueId,omitempty"`
	ProcessingCost string `json:"processingCost,omitempty"`
}

func validateProduction(in *posting) error {
	work := in.Production
	if work == nil {
		return nil
	}
	if in.Type == "shipment" {
		if !validID(work.OutputSKUID) || work.IssueID != "" || work.ProcessingCost != "" {
			return invalid("请选择生产单的成品 SKU")
		}
	} else {
		if work.OutputSKUID != "" || (!documentID.MatchString(work.IssueID) && !clientDocumentPattern.MatchString(work.IssueID)) || in.SupplierID != "" {
			return invalid("请选择完工入库关联的生产单")
		}
		fee, err := optionalPrice(work.ProcessingCost)
		if err != nil {
			return err
		}
		work.ProcessingCost = nullableMoney(fee)
	}
	var batch string
	for _, line := range in.Lines {
		if line.UnitPrice != "" {
			return invalid("生产单的入库成本由实际领料和加工费计算")
		}
		if line.BatchNumber != "" {
			if batch != "" && batch != line.BatchNumber {
				return invalid("一次完工只允许登记一个成品批次")
			}
			batch = line.BatchNumber
		}
	}
	return nil
}

func prepareProduction(ctx context.Context, tx *sql.Tx, p principal, in *posting) error {
	work := in.Production
	if work == nil {
		return nil
	}
	if in.Type == "shipment" {
		var valid bool
		err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM skus s JOIN products p ON p.id=s.product_id
			WHERE s.org_id=? AND s.id=? AND p.kind='finished')`, p.OrgID, work.OutputSKUID).Scan(&valid)
		if err == nil && !valid {
			return invalid("请选择档案用途为成品的规格")
		}
		return err
	}
	var outputSKU, issueDate string
	var completed bool
	err := tx.QueryRowContext(ctx, `SELECT d.id,d.production_sku_id,d.business_date,
		EXISTS(SELECT 1 FROM stock_documents f WHERE f.production_issue_id=d.id AND NOT EXISTS(SELECT 1 FROM stock_documents r WHERE r.reverses_id=f.id))
		FROM stock_documents d WHERE d.org_id=? AND (d.id=? OR d.client_document_id=?) AND d.production_sku_id IS NOT NULL
		AND (?='' OR d.warehouse_id=?) AND NOT EXISTS(SELECT 1 FROM stock_documents r WHERE r.reverses_id=d.id)`,
		p.OrgID, work.IssueID, work.IssueID, p.User.WarehouseID, p.User.WarehouseID).Scan(&in.productionIssue, &outputSKU, &issueDate, &completed)
	if errors.Is(err, sql.ErrNoRows) {
		return conflict("production_issue_unavailable", "生产领料尚未过账、已冲销或不在授权仓库")
	}
	if err != nil {
		return err
	}
	if completed {
		return conflict("production_completed", "该生产单已有完工入库")
	}
	if in.BusinessDate < issueDate {
		return invalid("完工入库日期不能早于生产领料")
	}
	for _, line := range in.Lines {
		if line.SKUID != outputSKU {
			return invalid("完工商品须匹配生产单的成品 SKU")
		}
	}
	return nil
}

func productionBatch(in posting, number string) string {
	if in.productionIssue == "" {
		return ""
	}
	for _, line := range in.Lines {
		if line.BatchNumber != "" {
			return line.BatchNumber
		}
	}
	return "PL-" + strings.TrimPrefix(number, "RK-")
}

func receiptBatch(ctx context.Context, tx *sql.Tx, org, sku, number string) (string, error) {
	if number == "" {
		number = newStockNumber("batch")
	}
	var batchID string
	err := tx.QueryRowContext(ctx, `INSERT INTO batches(id,org_id,sku_id,number) VALUES(?,?,?,?)
		ON CONFLICT(org_id,sku_id,number) DO NOTHING RETURNING id`, id(), org, sku, number).Scan(&batchID)
	if errors.Is(err, sql.ErrNoRows) {
		err = tx.QueryRowContext(ctx, `SELECT id FROM batches WHERE org_id=? AND sku_id=? AND number=?`, org, sku, number).Scan(&batchID)
	}
	return batchID, err
}

// The production issue is the source of the consumed cents. The finished
// receipt owns the allocated cents and reuses each receipt's movement replay.
func valueProduction(ctx context.Context, tx *sql.Tx, receipt string) error {
	var value, quantity int64
	var known bool
	err := tx.QueryRowContext(ctx, `SELECT -SUM(l.value_delta)+d.processing_cost,MIN(l.cost_known),
		(SELECT SUM(quantity) FROM stock_lines WHERE document_id=d.id)
		FROM stock_documents d JOIN stock_lines l ON l.document_id=d.production_issue_id WHERE d.id=? GROUP BY d.id`,
		receipt).Scan(&value, &known, &quantity)
	if err != nil {
		return err
	}
	if value < 0 || value > maxAmount {
		return invalid("生产单的总成本超出单据金额上限")
	}
	if !known {
		value = 0
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,quantity FROM stock_lines WHERE document_id=? ORDER BY position`, receipt)
	if err != nil {
		return err
	}
	defer rows.Close()
	type output struct {
		id  string
		qty int64
	}
	var outputs []output
	for rows.Next() {
		var line output
		if err := rows.Scan(&line.id, &line.qty); err != nil {
			return err
		}
		outputs = append(outputs, line)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, line := range outputs {
		allocated, _ := roundedAmount(value, line.qty, quantity)
		if err := revalueLot(ctx, tx, line.id, line.qty, sql.NullInt64{Int64: allocated, Valid: known}); err != nil {
			return err
		}
		quantity -= line.qty
		value -= allocated
	}
	return nil
}

// Every edge points from a receipt to a later production receipt, via its
// material issue. Revalue all affected receipts in server posting order.
func revalueProductionFrom(ctx context.Context, tx *sql.Tx, source string) error {
	rows, err := tx.QueryContext(ctx, `WITH RECURSIVE affected(id) AS (
		SELECT ?
		UNION
		SELECT produced.id FROM affected
		JOIN stock_lines material ON material.document_id=affected.id
		JOIN stock_lines consumption ON consumption.source_line_id=material.id
		JOIN stock_documents produced ON produced.production_issue_id=consumption.document_id
	) SELECT d.id FROM affected JOIN stock_documents d ON d.id=affected.id WHERE d.id<>? ORDER BY d.seq`, source, source)
	if err != nil {
		return err
	}
	defer rows.Close()
	var receipts []string
	for rows.Next() {
		var receipt string
		if err := rows.Scan(&receipt); err != nil {
			return err
		}
		receipts = append(receipts, receipt)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, receipt := range receipts {
		if err := valueProduction(ctx, tx, receipt); err != nil {
			return err
		}
	}
	return nil
}
