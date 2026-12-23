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
