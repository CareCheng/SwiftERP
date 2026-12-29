ALTER TABLE products ADD COLUMN kind TEXT NOT NULL DEFAULT 'goods' CHECK(kind IN ('goods','material','finished'));
CREATE TABLE batches (
  id TEXT PRIMARY KEY, org_id TEXT NOT NULL, sku_id TEXT NOT NULL, number TEXT NOT NULL,
  FOREIGN KEY(org_id,sku_id) REFERENCES skus(org_id,id),
  UNIQUE(org_id,sku_id,number)
) STRICT;
ALTER TABLE stock_lines ADD COLUMN batch_id TEXT REFERENCES batches(id);
INSERT INTO batches (id,org_id,sku_id,number)
  SELECT lower(hex(randomblob(16))),l.org_id,l.sku_id,printf('PL-%06d-%02d',d.seq,l.position+1)
  FROM stock_lines l JOIN stock_documents d ON d.id=l.document_id WHERE d.type='receipt';
UPDATE stock_lines AS l SET batch_id=(SELECT b.id FROM batches b JOIN stock_documents d ON d.id=l.document_id
  WHERE b.org_id=l.org_id AND b.sku_id=l.sku_id AND b.number=printf('PL-%06d-%02d',d.seq,l.position+1))
  WHERE l.source_line_id IS NULL;
DELETE FROM sync_touches;
CREATE INDEX stock_lines_batch ON stock_lines(batch_id) WHERE batch_id IS NOT NULL;
CREATE TRIGGER receipt_batch_scope BEFORE INSERT ON stock_lines WHEN new.source_line_id IS NULL
  AND NOT EXISTS (SELECT 1 FROM batches WHERE id=new.batch_id AND org_id=new.org_id AND sku_id=new.sku_id)
BEGIN SELECT RAISE(ABORT,'receipt batch does not match the SKU'); END;
ALTER TABLE stock_documents ADD COLUMN production_sku_id TEXT REFERENCES skus(id)
  CHECK(production_sku_id IS NULL OR type='shipment');
ALTER TABLE stock_documents ADD COLUMN production_issue_id TEXT REFERENCES stock_documents(id)
  CHECK(production_issue_id IS NULL OR (type='receipt' AND supplier_id IS NULL));
ALTER TABLE stock_documents ADD COLUMN processing_cost INTEGER NOT NULL DEFAULT 0
  CHECK(processing_cost BETWEEN 0 AND 1000000000000 AND (processing_cost=0 OR production_issue_id IS NOT NULL));
CREATE INDEX documents_production_issue ON stock_documents(production_issue_id) WHERE production_issue_id IS NOT NULL;
CREATE INDEX documents_production_sku ON stock_documents(production_sku_id) WHERE production_sku_id IS NOT NULL;
CREATE TRIGGER sync_production_completion AFTER INSERT ON stock_documents BEGIN
  INSERT INTO sync_touches SELECT root.org_id,'documents',root.id,root.warehouse_id FROM stock_documents root
    WHERE root.id=COALESCE(new.production_issue_id,(SELECT production_issue_id FROM stock_documents WHERE id=new.reverses_id))
    ON CONFLICT DO NOTHING;
END;
