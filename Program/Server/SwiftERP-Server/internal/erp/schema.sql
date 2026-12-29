CREATE TABLE organizations (
  id TEXT PRIMARY KEY, name TEXT NOT NULL, timezone TEXT NOT NULL
) STRICT;
CREATE TABLE warehouses (
  id TEXT PRIMARY KEY, org_id TEXT NOT NULL REFERENCES organizations(id), code TEXT NOT NULL,
  name TEXT NOT NULL, address TEXT NOT NULL, version INTEGER NOT NULL DEFAULT 1,
  UNIQUE (org_id, code), UNIQUE (org_id, id)
) STRICT;
CREATE TABLE locations (
  id TEXT PRIMARY KEY, org_id TEXT NOT NULL, warehouse_id TEXT NOT NULL,
  code TEXT NOT NULL, UNIQUE (warehouse_id, code),
  FOREIGN KEY (org_id, warehouse_id) REFERENCES warehouses(org_id, id)
) STRICT;
CREATE TABLE users (
  id TEXT PRIMARY KEY, org_id TEXT NOT NULL REFERENCES organizations(id), username TEXT NOT NULL UNIQUE,
  name TEXT NOT NULL, password TEXT NOT NULL, role TEXT NOT NULL CHECK (role IN ('admin','operator','viewer')),
  warehouse_id TEXT, active INTEGER NOT NULL DEFAULT 1 CHECK (active IN (0,1)),
  mfa_required INTEGER NOT NULL DEFAULT 0 CHECK (mfa_required IN (0,1)),
  security_version INTEGER NOT NULL DEFAULT 1,
  version INTEGER NOT NULL DEFAULT 1, CHECK (role <> 'admin' OR warehouse_id IS NULL),
  FOREIGN KEY (org_id, warehouse_id) REFERENCES warehouses(org_id, id)
) STRICT;
CREATE TABLE sessions (
  token_hash TEXT PRIMARY KEY, user_id TEXT NOT NULL REFERENCES users(id),
  expires_at INTEGER NOT NULL, client TEXT NOT NULL CHECK(client IN ('web','app')),
  verified_at INTEGER NOT NULL
) STRICT;
CREATE INDEX sessions_user ON sessions(user_id);
CREATE INDEX sessions_expiry ON sessions(expires_at);
CREATE TABLE account_totp (
  user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
  secret BLOB NOT NULL, last_step INTEGER NOT NULL
) STRICT;
CREATE TABLE account_passkeys (
  credential_id TEXT PRIMARY KEY, user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  label TEXT NOT NULL, credential TEXT NOT NULL CHECK(json_valid(credential)),
  created_at INTEGER NOT NULL, used_at INTEGER NOT NULL DEFAULT 0
) STRICT;
CREATE INDEX account_passkeys_user ON account_passkeys(user_id);
CREATE TABLE account_recovery_codes (
  user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  code_hash TEXT NOT NULL, PRIMARY KEY(user_id,code_hash)
) STRICT;
CREATE TABLE auth_requests (
  token_hash TEXT PRIMARY KEY,
  purpose TEXT NOT NULL CHECK(purpose IN ('second','totp','passkey','bridge')),
  user_id TEXT REFERENCES users(id) ON DELETE CASCADE,
  security_version INTEGER NOT NULL,
  client TEXT NOT NULL CHECK(client IN ('web','app')),
  session_hash TEXT NOT NULL,
  expires_at INTEGER NOT NULL,
  data TEXT NOT NULL CHECK(json_valid(data))
) STRICT;
CREATE INDEX auth_requests_expiry ON auth_requests(expires_at);
CREATE TABLE products (
  id TEXT PRIMARY KEY, org_id TEXT NOT NULL REFERENCES organizations(id), name TEXT NOT NULL,
  custom_fields TEXT NOT NULL CHECK (json_valid(custom_fields)), receipt_fields TEXT NOT NULL CHECK (json_valid(receipt_fields)),
  serial_label TEXT NOT NULL, unit TEXT NOT NULL,
  version INTEGER NOT NULL DEFAULT 1, UNIQUE (org_id,id)
) STRICT;
CREATE TABLE skus (
  id TEXT PRIMARY KEY, org_id TEXT NOT NULL, product_id TEXT NOT NULL,
  code TEXT NOT NULL CHECK(length(code)=12 AND code NOT GLOB '*[^0-9]*'), specification TEXT NOT NULL, UNIQUE (org_id,code), UNIQUE (org_id,id), UNIQUE (product_id,specification),
  FOREIGN KEY (org_id,product_id) REFERENCES products(org_id,id)
) STRICT;
CREATE TABLE catalog_daily_sequences (
  org_id TEXT NOT NULL REFERENCES organizations(id), business_date TEXT NOT NULL, kind TEXT NOT NULL CHECK(kind IN ('sku','supplier','warehouse')),
  last_number INTEGER NOT NULL CHECK(last_number BETWEEN 1 AND 9999),
  PRIMARY KEY(org_id,business_date,kind)
) STRICT;
CREATE TABLE catalog_barcodes (
  org_id TEXT NOT NULL, product_id TEXT NOT NULL, sku_id TEXT, code TEXT NOT NULL,
  PRIMARY KEY(org_id,code),
  FOREIGN KEY(org_id,product_id) REFERENCES products(org_id,id),
  FOREIGN KEY(org_id,sku_id) REFERENCES skus(org_id,id)
) STRICT;
CREATE UNIQUE INDEX catalog_barcodes_sku ON catalog_barcodes(sku_id) WHERE sku_id IS NOT NULL;
CREATE UNIQUE INDEX catalog_barcodes_product ON catalog_barcodes(product_id) WHERE sku_id IS NULL;
CREATE TABLE suppliers (
  id TEXT PRIMARY KEY, org_id TEXT NOT NULL REFERENCES organizations(id),
  code TEXT NOT NULL, name TEXT NOT NULL, contact TEXT NOT NULL, phone TEXT NOT NULL,
  note TEXT NOT NULL, custom_fields TEXT NOT NULL CHECK (json_valid(custom_fields)),
  receiving_accounts TEXT NOT NULL CHECK(json_valid(receiving_accounts)), version INTEGER NOT NULL DEFAULT 1,
  UNIQUE(org_id,id), UNIQUE(org_id,code)
) STRICT;
CREATE TABLE stock_documents (
  seq INTEGER PRIMARY KEY, id TEXT NOT NULL UNIQUE, org_id TEXT NOT NULL REFERENCES organizations(id),
  warehouse_id TEXT NOT NULL, actor_id TEXT NOT NULL REFERENCES users(id),
  type TEXT NOT NULL CHECK (type IN ('receipt','shipment','reversal')),
  supplier_id TEXT, supplier_name TEXT NOT NULL, due_date TEXT NOT NULL,
  note TEXT NOT NULL, business_date TEXT NOT NULL, posted_at TEXT NOT NULL, version INTEGER NOT NULL DEFAULT 1,
  amount INTEGER CHECK(amount BETWEEN -1000000000000 AND 1000000000000),
  reverses_id TEXT UNIQUE REFERENCES stock_documents(id),
  CHECK ((type='reversal') = (reverses_id IS NOT NULL)),
  CHECK (type<>'shipment' OR supplier_id IS NULL),
  FOREIGN KEY (org_id,warehouse_id) REFERENCES warehouses(org_id,id),
  FOREIGN KEY (org_id,supplier_id) REFERENCES suppliers(org_id,id)
) STRICT;
CREATE INDEX documents_scope ON stock_documents(org_id,warehouse_id,id);
CREATE INDEX documents_business_date ON stock_documents(org_id,business_date,warehouse_id);
CREATE INDEX documents_supplier_date ON stock_documents(org_id,supplier_id,business_date,warehouse_id);
CREATE TABLE stock_lines (
  id TEXT PRIMARY KEY, document_id TEXT NOT NULL REFERENCES stock_documents(id), position INTEGER NOT NULL,
  org_id TEXT NOT NULL, sku_id TEXT NOT NULL, sku_code TEXT NOT NULL, product_name TEXT NOT NULL, unit TEXT NOT NULL,
  source_line_id TEXT REFERENCES stock_lines(id), reverses_line_id TEXT UNIQUE REFERENCES stock_lines(id),
  quantity INTEGER NOT NULL CHECK (quantity BETWEEN -1000000000000 AND 1000000000000 AND quantity <> 0),
  balance_after INTEGER NOT NULL CHECK (balance_after >= 0),
  serial_label TEXT NOT NULL, serial TEXT NOT NULL,
  custom_fields TEXT NOT NULL CHECK (json_valid(custom_fields)),
  unit_price INTEGER CHECK (unit_price BETWEEN 0 AND 1000000000000),
  amount INTEGER CHECK(amount BETWEEN -1000000000000 AND 1000000000000),
  value_delta INTEGER NOT NULL CHECK(value_delta BETWEEN -1000000000000 AND 1000000000000),
  cost_known INTEGER NOT NULL CHECK(cost_known IN (0,1)),
  CHECK ((serial_label='' AND serial='') OR (serial_label<>'' AND serial<>'' AND abs(quantity)=1000)),
  UNIQUE(document_id,position),
  FOREIGN KEY (org_id,sku_id) REFERENCES skus(org_id,id)
) STRICT;
CREATE INDEX stock_lines_source ON stock_lines(source_line_id);
CREATE INDEX stock_lines_sku ON stock_lines(org_id,sku_id);
CREATE INDEX stock_lines_serial ON stock_lines(org_id,serial)
  WHERE serial<>'' AND source_line_id IS NULL;
CREATE TABLE inventory_lots (
  receipt_line_id TEXT PRIMARY KEY REFERENCES stock_lines(id),
  quantity INTEGER NOT NULL CHECK(quantity BETWEEN 0 AND 1000000000000),
  stock_value INTEGER NOT NULL CHECK(stock_value BETWEEN 0 AND 1000000000000 AND (quantity>0 OR stock_value=0))
) STRICT;
CREATE TABLE supplier_settlements (
  seq INTEGER PRIMARY KEY, id TEXT NOT NULL UNIQUE, org_id TEXT NOT NULL REFERENCES organizations(id),
  supplier_id TEXT NOT NULL, actor_id TEXT NOT NULL REFERENCES users(id),
  amount INTEGER NOT NULL CHECK(amount > 0), method TEXT NOT NULL,
  receiving_name TEXT NOT NULL, receiving_tail TEXT NOT NULL, receiving_version INTEGER,
  reference TEXT NOT NULL, business_date TEXT NOT NULL, posted_at TEXT NOT NULL,
  FOREIGN KEY (org_id,supplier_id) REFERENCES suppliers(org_id,id)
) STRICT;
CREATE UNIQUE INDEX settlement_reference ON supplier_settlements(org_id,method,reference) WHERE reference<>'';
CREATE TABLE supplier_payments (
  id TEXT PRIMARY KEY, document_id TEXT NOT NULL REFERENCES stock_documents(id),
  actor_id TEXT NOT NULL REFERENCES users(id), amount INTEGER NOT NULL CHECK (amount <> 0),
  method TEXT NOT NULL CHECK(method IN ('bank','wechat','alipay','unionpay','cash','other')),
  settlement_id TEXT NOT NULL REFERENCES supplier_settlements(id),
  reference TEXT NOT NULL, note TEXT NOT NULL, business_date TEXT NOT NULL, posted_at TEXT NOT NULL,
  reverses_id TEXT UNIQUE REFERENCES supplier_payments(id),
  CHECK ((amount < 0) = (reverses_id IS NOT NULL))
) STRICT;
CREATE INDEX payments_document ON supplier_payments(document_id,id);
CREATE TABLE document_amendments (
  id TEXT PRIMARY KEY, document_id TEXT NOT NULL REFERENCES stock_documents(id), version INTEGER NOT NULL,
  actor_id TEXT NOT NULL REFERENCES users(id), reason TEXT NOT NULL, before_json TEXT NOT NULL CHECK(json_valid(before_json)),
  amended_at TEXT NOT NULL, UNIQUE(document_id,version)
) STRICT;
CREATE TABLE idempotency_keys (
  org_id TEXT NOT NULL REFERENCES organizations(id), actor_id TEXT NOT NULL REFERENCES users(id),
  operation TEXT NOT NULL, key TEXT NOT NULL, digest TEXT NOT NULL, result TEXT NOT NULL,
  PRIMARY KEY (org_id, actor_id, operation, key)
) STRICT;
CREATE TABLE audit_events (
  id TEXT PRIMARY KEY, org_id TEXT REFERENCES organizations(id), actor_id TEXT REFERENCES users(id),
  action TEXT NOT NULL, target_id TEXT NOT NULL, request_id TEXT NOT NULL, outcome TEXT NOT NULL,
  occurred_at TEXT NOT NULL
) STRICT;
CREATE INDEX audit_scope ON audit_events(org_id,id);
CREATE TABLE outbox_events (
  id TEXT PRIMARY KEY, org_id TEXT NOT NULL REFERENCES organizations(id), type TEXT NOT NULL,
  document_id TEXT NOT NULL REFERENCES stock_documents(id), occurred_at TEXT NOT NULL, delivered_at TEXT
) STRICT;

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
