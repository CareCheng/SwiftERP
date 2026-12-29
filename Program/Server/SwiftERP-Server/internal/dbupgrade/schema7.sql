CREATE TABLE session_policy (
  singleton INTEGER PRIMARY KEY CHECK(singleton=1),
  access_minutes INTEGER NOT NULL DEFAULT 30 CHECK(access_minutes BETWEEN 1 AND 720),
  idle_days INTEGER NOT NULL DEFAULT 30 CHECK(idle_days BETWEEN 1 AND 365),
  offline_hours INTEGER NOT NULL DEFAULT 168 CHECK(offline_hours BETWEEN 1 AND 8760),
  version INTEGER NOT NULL DEFAULT 1
) STRICT;
INSERT INTO session_policy(singleton) VALUES(1);
CREATE TABLE device_sessions (
  id TEXT PRIMARY KEY, user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  security_version INTEGER NOT NULL, verified_at INTEGER NOT NULL, renewed_at INTEGER NOT NULL,
  refresh_hash TEXT NOT NULL, previous_hash TEXT NOT NULL DEFAULT ''
) STRICT;
CREATE INDEX device_sessions_user ON device_sessions(user_id);
ALTER TABLE sessions ADD COLUMN device_id TEXT REFERENCES device_sessions(id) ON DELETE CASCADE;
ALTER TABLE sessions ADD COLUMN issued_at INTEGER NOT NULL DEFAULT 0;
CREATE UNIQUE INDEX sessions_device ON sessions(device_id) WHERE device_id IS NOT NULL;

ALTER TABLE stock_documents ADD COLUMN number TEXT NOT NULL DEFAULT '';
ALTER TABLE stock_documents ADD COLUMN client_document_id TEXT;
ALTER TABLE stock_documents ADD COLUMN client_digest TEXT;
ALTER TABLE stock_documents ADD COLUMN client_recorded_at TEXT NOT NULL DEFAULT '';
UPDATE stock_documents SET number=printf('ST-%06d',seq);
CREATE UNIQUE INDEX documents_number ON stock_documents(org_id,number);
CREATE UNIQUE INDEX documents_client ON stock_documents(org_id,client_document_id) WHERE client_document_id IS NOT NULL;

CREATE TABLE sync_identity (
  singleton INTEGER PRIMARY KEY CHECK(singleton=1), instance_id TEXT NOT NULL, generation TEXT NOT NULL
) STRICT;
INSERT INTO sync_identity VALUES(1,lower(hex(randomblob(16))),lower(hex(randomblob(16))));
CREATE TABLE sync_commits (
  seq INTEGER PRIMARY KEY AUTOINCREMENT, marker TEXT NOT NULL, org_id TEXT NOT NULL REFERENCES organizations(id),
  records TEXT NOT NULL CHECK(json_valid(records))
) STRICT;
CREATE INDEX sync_commits_org ON sync_commits(org_id,seq);
CREATE TABLE sync_touches (
  org_id TEXT NOT NULL, kind TEXT NOT NULL, resource_id TEXT NOT NULL, warehouse_id TEXT NOT NULL,
  PRIMARY KEY (org_id,kind,resource_id)
) STRICT;
CREATE TRIGGER sync_warehouse_insert AFTER INSERT ON warehouses BEGIN
  INSERT INTO sync_touches VALUES(new.org_id,'warehouses',new.id,new.id) ON CONFLICT DO NOTHING;
END;
CREATE TRIGGER sync_supplier_insert AFTER INSERT ON suppliers BEGIN
  INSERT INTO sync_touches VALUES(new.org_id,'suppliers',new.id,'') ON CONFLICT DO NOTHING;
END;
CREATE TRIGGER sync_sku_insert AFTER INSERT ON skus BEGIN
  INSERT INTO sync_touches VALUES(new.org_id,'products',new.id,'') ON CONFLICT DO NOTHING;
END;
CREATE TRIGGER sync_warehouse_update AFTER UPDATE ON warehouses BEGIN
  INSERT INTO sync_touches VALUES(new.org_id,'warehouses',new.id,new.id) ON CONFLICT DO NOTHING;
  INSERT INTO sync_touches SELECT d.org_id,'documents',d.id,d.warehouse_id FROM stock_documents d WHERE d.warehouse_id=new.id ON CONFLICT DO NOTHING;
  INSERT INTO sync_touches SELECT d.org_id,'inventory',b.receipt_line_id,d.warehouse_id FROM inventory_lots b JOIN stock_lines l ON l.id=b.receipt_line_id JOIN stock_documents d ON d.id=l.document_id WHERE d.warehouse_id=new.id AND b.quantity>0 ON CONFLICT DO NOTHING;
END;
CREATE TRIGGER sync_supplier_update AFTER UPDATE ON suppliers BEGIN
  INSERT INTO sync_touches VALUES(new.org_id,'suppliers',new.id,'') ON CONFLICT DO NOTHING;
END;
CREATE TRIGGER sync_sku_update AFTER UPDATE ON skus BEGIN
  INSERT INTO sync_touches VALUES(new.org_id,'products',new.id,'') ON CONFLICT DO NOTHING;
END;
CREATE TRIGGER sync_warehouse_delete AFTER DELETE ON warehouses BEGIN
  INSERT INTO sync_touches VALUES(old.org_id,'warehouses',old.id,old.id) ON CONFLICT DO NOTHING;
END;
CREATE TRIGGER sync_supplier_delete AFTER DELETE ON suppliers BEGIN
  INSERT INTO sync_touches VALUES(old.org_id,'suppliers',old.id,'') ON CONFLICT DO NOTHING;
END;
CREATE TRIGGER sync_sku_delete AFTER DELETE ON skus BEGIN
  INSERT INTO sync_touches VALUES(old.org_id,'products',old.id,'') ON CONFLICT DO NOTHING;
END;
CREATE TRIGGER sync_product_update AFTER UPDATE ON products BEGIN
  INSERT INTO sync_touches SELECT s.org_id,'products',s.id,'' FROM skus s WHERE s.product_id=new.id ON CONFLICT DO NOTHING;
  INSERT INTO sync_touches SELECT d.org_id,'inventory',b.receipt_line_id,d.warehouse_id FROM skus s JOIN stock_lines l ON l.sku_id=s.id JOIN inventory_lots b ON b.receipt_line_id=l.id JOIN stock_documents d ON d.id=l.document_id WHERE s.product_id=new.id AND b.quantity>0 ON CONFLICT DO NOTHING;
END;
CREATE TRIGGER sync_barcode_insert AFTER INSERT ON catalog_barcodes BEGIN
  INSERT INTO sync_touches SELECT s.org_id,'products',s.id,'' FROM skus s WHERE s.product_id=new.product_id AND (new.sku_id IS NULL OR s.id=new.sku_id) ON CONFLICT DO NOTHING;
END;
CREATE TRIGGER sync_barcode_delete AFTER DELETE ON catalog_barcodes BEGIN
  INSERT INTO sync_touches SELECT s.org_id,'products',s.id,'' FROM skus s WHERE s.product_id=old.product_id AND (old.sku_id IS NULL OR s.id=old.sku_id) ON CONFLICT DO NOTHING;
END;
CREATE TRIGGER sync_document_insert AFTER INSERT ON stock_documents BEGIN
  INSERT INTO sync_touches VALUES(new.org_id,'documents',new.id,new.warehouse_id) ON CONFLICT DO NOTHING;
  INSERT INTO sync_touches SELECT d.org_id,'documents',d.id,d.warehouse_id FROM stock_documents d WHERE d.id=new.reverses_id ON CONFLICT DO NOTHING;
END;
CREATE TRIGGER sync_document_update AFTER UPDATE ON stock_documents BEGIN
  INSERT INTO sync_touches VALUES(new.org_id,'documents',new.id,new.warehouse_id) ON CONFLICT DO NOTHING;
END;
CREATE TRIGGER sync_line_insert AFTER INSERT ON stock_lines BEGIN
  INSERT INTO sync_touches SELECT d.org_id,'documents',d.id,d.warehouse_id FROM stock_documents d WHERE d.id=new.document_id ON CONFLICT DO NOTHING;
  INSERT INTO sync_touches SELECT d.org_id,'documents',d.id,d.warehouse_id FROM stock_lines src JOIN stock_documents d ON d.id=src.document_id WHERE src.id=new.source_line_id ON CONFLICT DO NOTHING;
END;
CREATE TRIGGER sync_lot_insert AFTER INSERT ON inventory_lots BEGIN
  INSERT INTO sync_touches SELECT d.org_id,'inventory',new.receipt_line_id,d.warehouse_id FROM stock_lines l JOIN stock_documents d ON d.id=l.document_id WHERE l.id=new.receipt_line_id ON CONFLICT DO NOTHING;
END;
CREATE TRIGGER sync_line_update AFTER UPDATE ON stock_lines BEGIN
  INSERT INTO sync_touches SELECT d.org_id,'documents',d.id,d.warehouse_id FROM stock_documents d WHERE d.id=new.document_id ON CONFLICT DO NOTHING;
  INSERT INTO sync_touches SELECT d.org_id,'documents',d.id,d.warehouse_id FROM stock_lines src JOIN stock_documents d ON d.id=src.document_id WHERE src.id=new.source_line_id ON CONFLICT DO NOTHING;
END;
CREATE TRIGGER sync_lot_update AFTER UPDATE ON inventory_lots BEGIN
  INSERT INTO sync_touches SELECT d.org_id,'inventory',new.receipt_line_id,d.warehouse_id FROM stock_lines l JOIN stock_documents d ON d.id=l.document_id WHERE l.id=new.receipt_line_id ON CONFLICT DO NOTHING;
END;
CREATE TRIGGER sync_payment_insert AFTER INSERT ON supplier_payments BEGIN
  INSERT INTO sync_touches SELECT d.org_id,'documents',d.id,d.warehouse_id FROM stock_documents d WHERE d.id=new.document_id ON CONFLICT DO NOTHING;
END;
