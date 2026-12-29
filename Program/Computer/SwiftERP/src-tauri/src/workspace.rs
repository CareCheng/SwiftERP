use crate::{ApiResponse, Connection};
use reqwest::{Client, Method, Url};
use rusqlite::{Connection as Sqlite, OptionalExtension, params};
use serde::{Deserialize, Serialize};
use serde_json::{Value, json};
use std::{collections::HashMap, path::Path, time::Duration};
use time::{OffsetDateTime, format_description::well_known::Rfc3339};
use uuid::Uuid;

pub const WORKSPACE_ERROR: &str = "本地工作区读写失败，请检查设备存储";
const VAULT_ERROR: &str = "系统凭据存储不可用，请解锁后重试";

#[derive(Clone, Deserialize, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct DeviceGrant {
    pub origin: String,
    pub profile: Value,
    pub refresh_token: String,
    pub next_refresh_token: Option<String>,
    pub received_at: i64,
}

impl DeviceGrant {
    pub fn workspace(&self) -> String {
        format!(
            "{}/{}/{}",
            field(&self.profile, "instanceId"),
            field(&self.profile, "organizationId"),
            field(&self.profile["user"], "id")
        )
    }

    pub fn offline(&self) -> bool {
        let server_time = self.profile["serverTime"].as_i64().unwrap_or(0);
        (server_time - 60..self.profile["offlineUntil"].as_i64().unwrap_or(0))
            .contains(&self.server_now())
    }

    fn server_now(&self) -> i64 {
        self.profile["serverTime"].as_i64().unwrap_or(0)
            + OffsetDateTime::now_utc()
                .unix_timestamp()
                .saturating_sub(self.received_at)
    }

    fn entry(origin: &str) -> Result<keyring::Entry, String> {
        keyring::Entry::new("SwiftERP device session", origin).map_err(|_| VAULT_ERROR.into())
    }

    pub fn load(origin: &str) -> Result<Option<Self>, String> {
        match Self::entry(origin)?.get_password() {
            Ok(value) => serde_json::from_str(&value)
                .map(Some)
                .map_err(|_| VAULT_ERROR.into()),
            Err(keyring::Error::NoEntry) => Ok(None),
            Err(_) => Err(VAULT_ERROR.into()),
        }
    }

    pub fn save(&self) -> Result<(), String> {
        let value = serde_json::to_string(self).map_err(|_| VAULT_ERROR.to_string())?;
        Self::entry(&self.origin)?
            .set_password(&value)
            .map_err(|_| VAULT_ERROR.into())
    }

    pub fn clear(origin: &str) -> Result<(), String> {
        match Self::entry(origin)?.delete_credential() {
            Ok(()) | Err(keyring::Error::NoEntry) => Ok(()),
            Err(_) => Err(VAULT_ERROR.into()),
        }
    }
}

#[derive(Clone, Serialize)]
pub struct Order {
    pub id: String,
    pub number: String,
    pub state: String,
    pub note: String,
    pub draft: Value,
    #[serde(skip)]
    payload: Value,
    #[serde(skip)]
    request: String,
    #[serde(skip)]
    cursor: String,
}

fn database_error(_: rusqlite::Error) -> String {
    WORKSPACE_ERROR.into()
}

fn json_error(_: serde_json::Error) -> String {
    WORKSPACE_ERROR.into()
}

pub struct Store(Sqlite);

impl Store {
    pub fn open(path: &Path) -> Result<Self, String> {
        let db = Sqlite::open(path).map_err(database_error)?;
        db.execute_batch(
            "PRAGMA journal_mode=WAL;
            PRAGMA synchronous=FULL;
            PRAGMA busy_timeout=5000;
            CREATE TABLE IF NOT EXISTS checkpoint(workspace TEXT PRIMARY KEY,cursor TEXT NOT NULL,scope TEXT NOT NULL,synced TEXT NOT NULL);
            CREATE TABLE IF NOT EXISTS records(workspace TEXT,kind TEXT,id TEXT,data TEXT NOT NULL,PRIMARY KEY(workspace,kind,id));
            CREATE TABLE IF NOT EXISTS orders(workspace TEXT,id TEXT,number TEXT NOT NULL,state TEXT NOT NULL,note TEXT NOT NULL,
                payload TEXT NOT NULL,draft TEXT NOT NULL,request TEXT NOT NULL,cursor TEXT NOT NULL,created TEXT NOT NULL,PRIMARY KEY(workspace,id));"
        ).map_err(database_error)?;
        let schema: i32 = db
            .query_row("PRAGMA user_version", [], |row| row.get(0))
            .map_err(database_error)?;
        if schema == 0 {
            db.execute_batch("BEGIN; DELETE FROM records; DELETE FROM checkpoint; PRAGMA user_version=1; COMMIT;")
                .map_err(database_error)?;
        }
        Ok(Self(db))
    }

    pub fn checkpoint(&self, workspace: &str) -> Result<(String, String, String), String> {
        self.0
            .query_row(
                "SELECT cursor,scope,synced FROM checkpoint WHERE workspace=?",
                [workspace],
                |row| Ok((row.get(0)?, row.get(1)?, row.get(2)?)),
            )
            .optional()
            .map(Option::unwrap_or_default)
            .map_err(database_error)
    }

    pub fn reset(&mut self, workspace: &str) -> Result<(), String> {
        let tx = self.0.transaction().map_err(database_error)?;
        tx.execute("DELETE FROM records WHERE workspace=?", [workspace])
            .map_err(database_error)?;
        tx.execute("DELETE FROM checkpoint WHERE workspace=?", [workspace])
            .map_err(database_error)?;
        tx.commit().map_err(database_error)
    }

    pub fn apply(&mut self, workspace: &str, page: &Value) -> Result<(), String> {
        let records = page["records"].as_array().ok_or("服务端同步数据格式异常")?;
        let tx = self.0.transaction().map_err(database_error)?;
        if page["snapshot"] == true {
            tx.execute("DELETE FROM records WHERE workspace=?", [workspace])
                .map_err(database_error)?;
        }
        for record in records {
            let kind = field(record, "kind");
            let id = field(record, "id");
            let data = &record["data"];
            if kind.is_empty() || id.is_empty() {
                return Err("服务端同步数据格式异常".into());
            }
            if data.is_null() {
                tx.execute(
                    "DELETE FROM records WHERE workspace=? AND kind=? AND id=?",
                    params![workspace, kind, id],
                )
                .map_err(database_error)?;
                continue;
            }
            tx.execute(
                "INSERT OR REPLACE INTO records VALUES(?,?,?,?)",
                params![workspace, kind, id, data.to_string()],
            )
            .map_err(database_error)?;
            if kind == "documents"
                && let Some(local_id) = data["clientDocumentId"].as_str()
            {
                tx.execute("UPDATE orders SET state='confirmed',payload='{}',draft='{}',request='',cursor='',note='' WHERE workspace=? AND id=? AND state IN ('pending','sending','accepted','review')",
                    params![workspace, local_id]).map_err(database_error)?;
            }
        }
        let cursor = field(page, "cursor");
        let scope = field(page, "scope");
        if cursor.is_empty() || scope.is_empty() {
            return Err("服务端同步游标无效".into());
        }
        tx.execute(
            "INSERT OR REPLACE INTO checkpoint VALUES(?,?,?,?)",
            params![workspace, cursor, scope, field(page, "serverTime")],
        )
        .map_err(database_error)?;
        tx.commit().map_err(database_error)
    }

    pub fn orders(&self, workspace: &str) -> Result<Vec<Order>, String> {
        let mut statement = self
            .0
            .prepare(
                "SELECT id,number,state,note,payload,draft,request,cursor FROM orders
            WHERE workspace=? AND state<>'confirmed' ORDER BY created,id",
            )
            .map_err(database_error)?;
        let rows = statement
            .query_map([workspace], |row| {
                Ok((
                    row.get::<_, String>(0)?,
                    row.get::<_, String>(1)?,
                    row.get::<_, String>(2)?,
                    row.get::<_, String>(3)?,
                    row.get::<_, String>(4)?,
                    row.get::<_, String>(5)?,
                    row.get::<_, String>(6)?,
                    row.get::<_, String>(7)?,
                ))
            })
            .map_err(database_error)?;
        rows.map(|row| {
            let (id, number, state, note, payload, draft, request, cursor) =
                row.map_err(database_error)?;
            Ok(Order {
                id,
                number,
                state,
                note,
                payload: serde_json::from_str(&payload).map_err(json_error)?,
                draft: serde_json::from_str(&draft).map_err(json_error)?,
                request,
                cursor,
            })
        })
        .collect()
    }

    pub fn save_draft(&self, workspace: &str, id: &str, draft: &Value) -> Result<(), String> {
        self.0.execute("INSERT INTO orders VALUES(?,?,'','draft','','{}',?,'','',?)
            ON CONFLICT(workspace,id) DO UPDATE SET draft=excluded.draft WHERE orders.state IN ('draft','blocked','review')",
            params![workspace, id, draft.to_string(), now()?]).map(|_| ()).map_err(database_error)
    }

    pub fn enqueue(
        &self,
        workspace: &str,
        id: &str,
        mut payload: Value,
        draft: &Value,
    ) -> Result<String, String> {
        let confirmed = self
            .0
            .query_row(
                "SELECT number FROM orders WHERE workspace=? AND id=? AND state='confirmed'",
                params![workspace, id],
                |row| row.get::<_, String>(0),
            )
            .optional()
            .map_err(database_error)?;
        if let Some(number) = confirmed {
            return Ok(number);
        }
        let previous = self
            .orders(workspace)?
            .into_iter()
            .find(|order| order.id == id);
        if let Some(order) = &previous
            && !editable(&order.state)
        {
            return Ok(order.number.clone());
        }
        let number = previous
            .as_ref()
            .filter(|order| !order.number.is_empty() && order.note != "此单号已被占用")
            .map(|order| order.number.clone())
            .unwrap_or_else(|| random_number(field(&payload, "type")));
        let record_time = match previous
            .as_ref()
            .map(|order| field(&order.payload, "clientRecordedAt"))
        {
            Some(time) if !time.is_empty() => time.to_string(),
            _ => now()?,
        };
        let fields = payload.as_object_mut().ok_or("单据格式无效")?;
        fields.insert("clientDocumentId".into(), json!(id));
        fields.insert("number".into(), json!(number));
        fields.insert("clientRecordedAt".into(), json!(record_time));
        self.0.execute("INSERT INTO orders VALUES(?,?,?,'pending','',?,?,?,?,?)
            ON CONFLICT(workspace,id) DO UPDATE SET number=excluded.number,state='pending',note='',payload=excluded.payload,
              draft=excluded.draft,request=excluded.request,cursor=excluded.cursor WHERE orders.state IN ('draft','blocked','review')",
            params![workspace, id, number, payload.to_string(), draft.to_string(), Uuid::new_v4().to_string(),
                self.checkpoint(workspace)?.0, now()?]).map_err(database_error)?;
        Ok(number)
    }

    fn status(&self, workspace: &str, id: &str, state: &str, note: &str) -> Result<(), String> {
        self.0
            .execute(
                "UPDATE orders SET state=?,note=? WHERE workspace=? AND id=? AND state<>'confirmed'",
                params![state, note, workspace, id],
            )
            .map(|_| ())
            .map_err(database_error)
    }

    fn hold(&self, workspace: &str) -> Result<(), String> {
        self.0
            .execute(
                "UPDATE orders SET state='review',note='服务端历史已变更，请核对实物和原单再提交'
            WHERE workspace=? AND state IN ('pending','sending','accepted')",
                [workspace],
            )
            .map(|_| ())
            .map_err(database_error)
    }

    pub fn discard(&self, workspace: &str, id: &str) -> Result<(), String> {
        self.0.execute("DELETE FROM orders WHERE workspace=? AND id=? AND state IN ('draft','blocked','review')",
            params![workspace, id]).map(|_| ()).map_err(database_error)
    }

    pub fn items(&self, workspace: &str, kind: &str) -> Result<Vec<Value>, String> {
        let mut statement = self
            .0
            .prepare("SELECT data FROM records WHERE workspace=? AND kind=? ORDER BY id DESC")
            .map_err(database_error)?;
        let rows = statement
            .query_map(params![workspace, kind], |row| row.get::<_, String>(0))
            .map_err(database_error)?;
        rows.map(|text| serde_json::from_str(&text.map_err(database_error)?).map_err(json_error))
            .collect()
    }

    pub fn cached(
        &self,
        grant: &DeviceGrant,
        path: &str,
        query: Option<&str>,
    ) -> Result<Option<Value>, String> {
        if path == "/clock" {
            let estimate = OffsetDateTime::from_unix_timestamp(grant.server_now())
                .map_err(|_| "设备时间无效")?;
            let clock = estimate.format(&Rfc3339).map_err(|_| "设备时间无效")?;
            return Ok(Some(
                json!({ "serverTime": clock, "timezone": grant.profile["timezone"] }),
            ));
        }
        let mut parts = path.trim_start_matches('/').split('/');
        let kind = parts.next().unwrap_or_default();
        let detail = parts.next();
        if ![
            "warehouses",
            "suppliers",
            "products",
            "inventory",
            "documents",
        ]
        .contains(&kind)
            || parts.next().is_some()
            || self.checkpoint(&grant.workspace())?.0.is_empty()
        {
            return Ok(None);
        }
        let items = self.items(&grant.workspace(), kind)?;
        if let Some(id) = detail {
            return Ok(items
                .into_iter()
                .find(|row| kind == "documents" && field(row, "id") == id));
        }
        Ok(Some(listing(items, kind, query)))
    }
}

pub fn field<'a>(value: &'a Value, name: &str) -> &'a str {
    value[name].as_str().unwrap_or_default()
}

pub fn now() -> Result<String, String> {
    OffsetDateTime::now_utc()
        .format(&Rfc3339)
        .map_err(|_| "本机时间无效".into())
}

pub fn editable(state: &str) -> bool {
    ["draft", "blocked", "review"].contains(&state)
}

pub fn random_secret() -> String {
    format!("{}{}", Uuid::new_v4().simple(), Uuid::new_v4().simple())
}

fn random_number(kind: &str) -> String {
    let mut value = if kind == "receipt" {
        "RK".to_string()
    } else {
        "CK".to_string()
    };
    let alphabet = b"0123456789ABCDEFGHJKMNPQRSTVWXYZ";
    for digits in Uuid::new_v4().as_bytes().chunks_exact(4) {
        value.push('-');
        for digit in digits {
            value.push(alphabet[usize::from(digit & 31)] as char);
        }
    }
    value
}

fn document_filter(
    row: &Value,
    register: &str,
    status: &str,
    batch: &str,
    sku: &str,
    number: &str,
) -> bool {
    let kind = field(row, "type");
    let production = !field(row, "productionOutputSkuId").is_empty()
        || !field(row, "productionIssueId").is_empty();
    let reversed = !field(row, "reversedById").is_empty();
    let in_register = match register {
        "" => true,
        "production" => production,
        _ => kind == register && !production,
    };
    let has_status = match status {
        "" => true,
        "posted" => !reversed,
        "reversed" => reversed,
        _ => false,
    };
    let matches_batch = (batch.is_empty() && number.is_empty())
        || row["lines"].as_array().is_some_and(|lines| {
            lines.iter().any(|line| {
                let line_batch = field(line, "batchId");
                if !batch.is_empty() && !line_batch.is_empty() {
                    line_batch == batch
                } else {
                    !number.is_empty()
                        && field(line, "skuId") == sku
                        && field(line, "batchNumber") == number
                }
            })
        });
    in_register && has_status && matches_batch
}

fn listing(items: Vec<Value>, kind: &str, query: Option<&str>) -> Value {
    let params: HashMap<_, _> =
        url::form_urlencoded::parse(query.unwrap_or_default().as_bytes()).collect();
    let filter = |key: &str| {
        params
            .get(key)
            .map(|value| value.as_ref())
            .unwrap_or_default()
    };
    let limit = filter("limit").parse::<usize>().unwrap_or(25).clamp(1, 100);
    let search = filter("q").to_lowercase();
    let grouped = kind == "inventory" && filter("view") == "batches";
    let selected = items.into_iter().filter(|row| {
        let id = field(row, "id");
        let day = field(row, "businessDate");
        let warehouse = filter("warehouseId");
        let barcode = filter("barcode");
        (grouped || filter("after").is_empty() || id < filter("after"))
            && (warehouse.is_empty()
                || ["products", "suppliers"].contains(&kind)
                || if kind == "warehouses" {
                    id == warehouse
                } else {
                    field(row, "warehouseId") == warehouse
                })
            && (barcode.is_empty()
                || field(row, "barcode") == barcode
                || field(row, "productBarcode") == barcode)
            && (kind != "documents"
                || document_filter(
                    row,
                    filter("register"),
                    filter("status"),
                    filter("batchId"),
                    filter("skuId"),
                    filter("batchNumber"),
                ))
            && (kind != "inventory"
                || filter("valuation").is_empty()
                || row["priced"].as_bool().unwrap_or(false) == (filter("valuation") == "priced"))
            && ["type", "supplierId"]
                .into_iter()
                .all(|key| filter(key).is_empty() || field(row, key) == filter(key))
            && (kind == "documents"
                || ["skuId", "batchId"]
                    .into_iter()
                    .all(|key| filter(key).is_empty() || field(row, key) == filter(key)))
            && (filter("itemKind").is_empty()
                || field(
                    row,
                    if kind == "products" {
                        "kind"
                    } else {
                        "itemKind"
                    },
                ) == filter("itemKind"))
            && (filter("from").is_empty() || day >= filter("from"))
            && (filter("to").is_empty() || day <= filter("to"))
            && (filter("withSupplier") != "true" || !field(row, "supplierId").is_empty())
            && (filter("outstanding") != "true"
                || field(row, "outstanding")
                    .trim_matches(['0', '.'])
                    .chars()
                    .next()
                    .is_some_and(|value| value != '-'))
            && (search.is_empty() || row.to_string().to_lowercase().contains(&search))
    });
    let mut items: Vec<_> = if grouped {
        inventory_batches(selected)
            .into_iter()
            .filter(|row| filter("after").is_empty() || field(row, "id") < filter("after"))
            .take(limit + 1)
            .collect()
    } else {
        selected.take(limit + 1).collect()
    };
    let cursor = if items.len() > limit {
        field(&items[limit - 1], "id").to_owned()
    } else {
        String::new()
    };
    items.truncate(limit);
    json!({ "items": items, "nextCursor": cursor })
}

fn inventory_batches(items: impl Iterator<Item = Value>) -> Vec<Value> {
    use std::collections::{BTreeMap, HashSet};
    let mut groups: BTreeMap<String, Vec<Value>> = BTreeMap::new();
    for row in items {
        let batch = field(&row, "batchId");
        if !batch.is_empty() {
            let id = format!("{}{}", batch, field(&row, "warehouseId"));
            groups.entry(id).or_default().push(row);
        }
    }
    groups
        .into_iter()
        .rev()
        .map(|(id, members)| {
            let first = &members[0];
            let receipts: HashSet<_> = members.iter().map(|row| field(row, "receiptId")).collect();
            let quantity = members
                .iter()
                .map(|row| decimal_units(field(row, "quantity"), 3))
                .sum::<i128>();
            let value = members
                .iter()
                .map(|row| decimal_units(field(row, "stockValue"), 2))
                .sum::<i128>();
            let mut group = first.clone();
            group["id"] = json!(id);
            let quantity = format!("{}.{:03}", quantity / 1000, quantity % 1000);
            group["quantity"] = json!(quantity.trim_end_matches('0').trim_end_matches('.'));
            group["stockValue"] = json!(format!("{}.{:02}", value / 100, value % 100));
            group["priced"] = json!(members.iter().all(|row| row["priced"] == true));
            group["sourceCount"] = json!(members.len());
            group["receiptCount"] = json!(receipts.len());
            group["businessDate"] =
                json!(members.iter().map(|row| field(row, "businessDate")).max());
            group["supplierId"] = json!("");
            group["serial"] = json!("");
            group["serialLabel"] = json!("");
            if receipts.len() != 1 {
                group["receiptId"] = json!("");
                group["receiptNumber"] = json!("");
            }
            if members
                .iter()
                .any(|row| row["supplier"] != first["supplier"])
            {
                group["supplier"] = json!("");
            }
            if members
                .iter()
                .any(|row| row["productionIssueId"] != first["productionIssueId"])
            {
                if let Some(object) = group.as_object_mut() {
                    object.remove("productionIssueId");
                    object.remove("productionIssueNumber");
                }
            }
            group
        })
        .collect()
}

fn decimal_units(value: &str, scale: usize) -> i128 {
    let (whole, fraction) = value.split_once('.').unwrap_or((value, ""));
    let digits = format!("{whole}{fraction:0<scale$}");
    digits.parse().unwrap_or_default()
}

pub struct Request<'a> {
    pub method: Method,
    pub path: &'a str,
    pub query: Option<&'a str>,
    pub body: Option<&'a Value>,
    pub key: Option<&'a str>,
    pub version: Option<u32>,
    pub cursor: Option<&'a str>,
}

impl<'a> Request<'a> {
    pub fn get(path: &'a str) -> Self {
        Self {
            method: Method::GET,
            path,
            query: None,
            body: None,
            key: None,
            version: None,
            cursor: None,
        }
    }
}

pub async fn exchange(
    client: &Client,
    origin: &Url,
    access: Option<&str>,
    request: &Request<'_>,
) -> Result<ApiResponse, String> {
    let mut url = origin.clone();
    url.set_path(&format!("/api/v1{}", request.path));
    url.set_query(request.query);
    let seconds = match request.path {
        "/health" => 3,
        "/sync" => 60,
        _ => 8,
    };
    let mut builder = client
        .request(request.method.clone(), url)
        .header("Accept", "application/json")
        .header("X-SwiftERP-Device-Session", "1")
        .timeout(Duration::from_secs(seconds));
    if let Some(value) = access {
        builder = builder.bearer_auth(value);
    }
    if let Some(value) = request.key {
        builder = builder.header("Idempotency-Key", value);
    }
    if let Some(value) = request.cursor {
        builder = builder.header("X-SwiftERP-Sync-Cursor", value);
    }
    if let Some(value) = request.version {
        builder = builder.header("If-Match", format!("\"{value}\""));
    }
    if let Some(body) = request.body {
        builder = builder.json(body);
    }
    let response = builder.send().await.map_err(crate::connectivity_error)?;
    let status = response.status().as_u16();
    let body = if status == 204 {
        Value::Null
    } else {
        response.json().await.map_err(crate::connectivity_error)?
    };
    Ok(ApiResponse { status, body })
}

impl Connection {
    pub fn clear(&mut self) {
        self.token = None;
        self.grant = None;
        self.access_until = 0;
        self.online = false;
    }

    pub fn accept(&mut self, response: &mut Value) -> Result<(), String> {
        let fields = response.as_object_mut().ok_or("服务端会话无效")?;
        let token = fields
            .remove("token")
            .and_then(|value| value.as_str().map(str::to_owned))
            .ok_or("服务端会话无效")?;
        if let Some(secret) = fields
            .remove("refreshToken")
            .and_then(|value| value.as_str().map(str::to_owned))
        {
            let origin = self
                .origin
                .as_ref()
                .ok_or("请先配置服务端")?
                .origin()
                .ascii_serialization();
            let grant = DeviceGrant {
                origin,
                profile: response.clone(),
                refresh_token: secret,
                next_refresh_token: None,
                received_at: OffsetDateTime::now_utc().unix_timestamp(),
            };
            self.access_until = grant.profile["accessUntil"]
                .as_i64()
                .ok_or("服务端会话有效期无效")?;
            grant.save()?;
            self.grant = Some(grant);
        }
        self.token = Some(token);
        Ok(())
    }

    pub async fn probe(&mut self, client: &Client) -> Result<(), String> {
        let Some(grant) = self.grant.clone() else {
            return Ok(());
        };
        let health = exchange(
            client,
            self.origin.as_ref().ok_or("请先配置服务端")?,
            None,
            &Request::get("/health"),
        )
        .await?;
        if health.status != 200
            || field(&health.body, "instanceId") != field(&grant.profile, "instanceId")
        {
            if health.status == 200 {
                DeviceGrant::clear(&grant.origin)?;
                self.clear();
                return Err("服务端实例已变化，原工作区已锁定".into());
            }
            return Err("服务端暂不可访问".into());
        }
        super::validate_health(&health.body)
    }

    pub async fn restore(&mut self, client: &Client) -> Result<ApiResponse, String> {
        let origin = self
            .origin
            .as_ref()
            .ok_or("请先配置服务端")?
            .origin()
            .ascii_serialization();
        if self.grant.is_none() && self.token.is_none() {
            self.grant = DeviceGrant::load(&origin)?;
        }
        if self.token.is_none() && self.grant.is_none() {
            return Ok(ApiResponse::unauthorized());
        }
        match self.network(client, &Request::get("/session")).await {
            Ok(response) => Ok(response),
            Err(error) => match &self.grant {
                Some(grant) if grant.offline() => Ok(ApiResponse {
                    status: 200,
                    body: grant.profile.clone(),
                }),
                _ => Err(error),
            },
        }
    }

    async fn renew(&mut self, client: &Client, force: bool) -> Result<Option<ApiResponse>, String> {
        let Some(mut grant) = self.grant.clone() else {
            return Ok(None);
        };
        if !force && self.token.is_some() && grant.server_now() < self.access_until - 5 {
            return Ok(None);
        }
        self.probe(client).await?;
        let next = grant
            .next_refresh_token
            .clone()
            .unwrap_or_else(random_secret);
        grant.next_refresh_token = Some(next.clone());
        grant.save()?;
        self.grant = Some(grant.clone());
        let payload = json!({ "deviceId": grant.profile["deviceId"], "refreshToken": grant.refresh_token, "nextRefreshToken": next });
        let request = Request {
            method: Method::POST,
            path: "/session/refresh",
            body: Some(&payload),
            ..Request::get("/session/refresh")
        };
        let response = exchange(
            client,
            self.origin.as_ref().ok_or("请先配置服务端")?,
            None,
            &request,
        )
        .await?;
        if response.status != 200 {
            if response.status == 401 {
                DeviceGrant::clear(&grant.origin)?;
                self.clear();
            }
            return Ok(Some(response));
        }
        if response.body["instanceId"] != grant.profile["instanceId"] {
            return Err("服务端实例校验失败".into());
        }
        if response.body["user"]["role"] != grant.profile["user"]["role"]
            || response.body["user"]["warehouseId"] != grant.profile["user"]["warehouseId"]
        {
            self.store.reset(&grant.workspace())?;
        }
        let mut body = response.body;
        self.token = body
            .as_object_mut()
            .and_then(|fields| fields.remove("token"))
            .and_then(|value| value.as_str().map(str::to_owned));
        if self.token.is_none() {
            return Err("服务端会话无效".into());
        }
        self.access_until = body["accessUntil"].as_i64().ok_or("服务端会话有效期无效")?;
        grant.profile = body;
        grant.received_at = OffsetDateTime::now_utc().unix_timestamp();
        grant.refresh_token = next;
        grant.next_refresh_token = None;
        grant.save()?;
        self.grant = Some(grant);
        Ok(None)
    }

    pub async fn network(
        &mut self,
        client: &Client,
        request: &Request<'_>,
    ) -> Result<ApiResponse, String> {
        if let Some(error) = self.renew(client, false).await? {
            return Ok(error);
        }
        if self.token.is_none() {
            return Ok(ApiResponse::unauthorized());
        }
        let response = exchange(
            client,
            self.origin.as_ref().ok_or("请先配置服务端")?,
            self.token.as_deref(),
            request,
        )
        .await?;
        if response.status != 401 {
            return Ok(response);
        }
        if self.grant.is_none() {
            self.clear();
            return Ok(response);
        }
        if let Some(error) = self.renew(client, true).await? {
            return Ok(error);
        }
        exchange(
            client,
            self.origin.as_ref().ok_or("请先配置服务端")?,
            self.token.as_deref(),
            request,
        )
        .await
    }

    pub async fn synchronize(&mut self, client: &Client) -> Result<(), String> {
        if self.grant.is_none() {
            return Ok(());
        }
        self.probe(client).await?;
        let current = self.network(client, &Request::get("/session")).await?;
        if current.status != 200 {
            return Err(message(&current));
        }
        let mut grant = self.grant.clone().ok_or("请重新登录")?;
        if current.body["user"]["role"] != grant.profile["user"]["role"]
            || current.body["user"]["warehouseId"] != grant.profile["user"]["warehouseId"]
        {
            self.store.reset(&grant.workspace())?;
        }
        if grant.profile["user"] != current.body["user"] {
            grant.profile["user"] = current.body["user"].clone();
            grant.save()?;
            self.grant = Some(grant.clone());
        }
        let workspace = grant.workspace();
        self.pull(client, &grant).await?;
        let mut pending = self.store.orders(&workspace)?;
        pending.retain(|order| matches!(order.state.as_str(), "pending" | "sending"));
        pending.sort_by_key(|order| !field(&order.payload["production"], "issueId").is_empty());
        for order in pending {
            let scope = field(&current.body["user"], "warehouseId");
            if field(&current.body["user"], "role") == "viewer"
                || !scope.is_empty() && field(&order.payload, "warehouseId") != scope
            {
                self.store.status(
                    &workspace,
                    &order.id,
                    "blocked",
                    "当前账号没有此仓库的过账权限",
                )?;
                continue;
            }
            self.store.status(&workspace, &order.id, "sending", "")?;
            let cursor = if order.cursor.is_empty() {
                self.store.checkpoint(&workspace)?.0
            } else {
                order.cursor
            };
            let request = Request {
                method: Method::POST,
                path: "/documents",
                body: Some(&order.payload),
                key: Some(&order.request),
                cursor: Some(&cursor),
                ..Request::get("/documents")
            };
            let response = self.network(client, &request).await?;
            match response.status {
                200..=299 => self.store.status(&workspace, &order.id, "accepted", "")?,
                400 | 403 | 404 | 409 | 412 | 422 => {
                    let code = field(&response.body, "code");
                    let note = if code == "document_number_taken" {
                        "此单号已被占用".into()
                    } else {
                        message(&response)
                    };
                    let state = if code == "sync_history_changed" {
                        "review"
                    } else {
                        "blocked"
                    };
                    self.store.status(&workspace, &order.id, state, &note)?;
                }
                _ => return Err(message(&response)),
            }
        }
        self.pull(client, &grant).await?;
        self.online = true;
        Ok(())
    }

    async fn pull(&mut self, client: &Client, grant: &DeviceGrant) -> Result<(), String> {
        let workspace = grant.workspace();
        loop {
            let (after, scope, _) = self.store.checkpoint(&workspace)?;
            let query = url::form_urlencoded::Serializer::new(String::new())
                .append_pair("after", &after)
                .append_pair("scope", &scope)
                .finish();
            let request = Request {
                query: (!after.is_empty()).then_some(&query),
                ..Request::get("/sync")
            };
            let mut response = self.network(client, &request).await?;
            let code = field(&response.body, "code");
            if matches!(code, "sync_history_changed" | "sync_scope_changed") {
                if code == "sync_history_changed" {
                    self.store.hold(&workspace)?;
                }
                self.store.reset(&workspace)?;
                response = self.network(client, &Request::get("/sync")).await?;
            }
            if response.status != 200 {
                return Err(message(&response));
            }
            if response.body["instanceId"] != grant.profile["instanceId"] {
                return Err("同步实例不一致".into());
            }
            self.store.apply(&workspace, &response.body)?;
            if response.body["more"] != true {
                return Ok(());
            }
        }
    }
}

pub fn message(response: &ApiResponse) -> String {
    response.body["message"]
        .as_str()
        .unwrap_or("服务端暂时无法处理请求")
        .to_owned()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn inventory_groups_sources_by_batch_and_warehouse() {
        let stock = [
            json!({"batchId":"batch","warehouseId":"north","receiptId":"first","receiptNumber":"RK-1","quantity":"0.125","stockValue":"10.50","priced":true}),
            json!({"batchId":"batch","warehouseId":"north","receiptId":"second","receiptNumber":"RK-2","quantity":"2.875","stockValue":"0.00","priced":false}),
            json!({"batchId":"batch","warehouseId":"south","receiptId":"third","receiptNumber":"RK-3","quantity":"1","stockValue":"4.00","priced":true}),
        ];
        let groups = inventory_batches(stock.into_iter());
        assert_eq!(groups.len(), 2);
        assert_eq!(groups[0]["id"], "batchsouth");
        assert_eq!(groups[0]["receiptNumber"], "RK-3");
        assert_eq!(groups[1]["id"], "batchnorth");
        assert_eq!(groups[1]["quantity"], "3");
        assert_eq!(groups[1]["stockValue"], "10.50");
        assert_eq!(groups[1]["receiptCount"], 2);
        assert_eq!(groups[1]["receiptNumber"], "");
        assert_eq!(groups[1]["priced"], false);
    }

    #[test]
    fn offline_register_matches_status_and_legacy_batch_lines() {
        let documents = vec![
            json!({"id":"4","type":"reversal","warehouseId":"north",
                "lines":[{"batchId":"a","skuId":"sku","batchNumber":"RAW-A"}]}),
            json!({"id":"3","type":"shipment","warehouseId":"north","reversedById":"4",
                "lines":[{"skuId":"sku","batchNumber":"RAW-A"}]}),
            json!({"id":"2","type":"shipment","warehouseId":"north","productionOutputSkuId":"output",
                "lines":[{"batchId":"a","skuId":"sku","batchNumber":"RAW-A"}]}),
            json!({"id":"1","type":"shipment","warehouseId":"south",
                "lines":[{"batchId":"a","skuId":"sku","batchNumber":"RAW-A"}]}),
        ];
        let history = listing(
            documents.clone(),
            "documents",
            Some("warehouseId=north&batchId=a&skuId=sku&batchNumber=RAW-A&limit=2"),
        );
        assert_eq!(history["items"][0]["id"], "4");
        assert_eq!(history["items"][1]["id"], "3");
        assert_eq!(history["nextCursor"], "3");
        let shipments = listing(
            documents.clone(),
            "documents",
            Some("warehouseId=north&register=shipment&status=reversed"),
        );
        assert_eq!(shipments["items"].as_array().unwrap().len(), 1);
        assert_eq!(shipments["items"][0]["id"], "3");
        let production = listing(
            documents,
            "documents",
            Some("register=production&status=posted"),
        );
        assert_eq!(production["items"].as_array().unwrap().len(), 1);
        assert_eq!(production["items"][0]["id"], "2");
    }

    #[test]
    fn queued_document_is_immutable_until_the_server_confirms() {
        let directory = std::env::temp_dir().join(format!("swifterp-{}", Uuid::new_v4()));
        std::fs::create_dir(&directory).unwrap();
        let path = directory.join("test.sqlite3");
        let id = Uuid::new_v4().to_string();
        let workspace = "instance/organization/user";
        let base = json!({"records":[],"snapshot":true,"cursor":"old","scope":"admin/","serverTime":"now"});
        let payload =
            json!({"type":"receipt","warehouseId":"warehouse","businessDate":"2026-12-28"});
        let form = json!({"kind":"receipt"});
        let number;
        let request;
        {
            let mut store = Store::open(&path).unwrap();
            store.apply(workspace, &base).unwrap();
            store.save_draft(workspace, &id, &form).unwrap();
            number = store
                .enqueue(workspace, &id, payload.clone(), &form)
                .unwrap();
            let order = store.orders(workspace).unwrap().pop().unwrap();
            assert_eq!(order.cursor, "old");
            request = order.request;
            store.status(workspace, &id, "sending", "").unwrap();
        }
        {
            let mut store = Store::open(&path).unwrap();
            let changed =
                json!({"type":"receipt","warehouseId":"other","businessDate":"2026-12-28"});
            assert_eq!(
                store.enqueue(workspace, &id, changed, &form).unwrap(),
                number
            );
            let original = store.orders(workspace).unwrap().pop().unwrap();
            assert_eq!(original.request, request);
            assert_eq!(original.payload["warehouseId"], "warehouse");
            assert!(
                store
                    .orders("instance/organization/other-user")
                    .unwrap()
                    .is_empty()
            );
            let bad = json!({"records":[{"kind":"documents","id":"server","data":{"clientDocumentId":id}}],
                "scope":"admin/","serverTime":"now"});
            assert!(store.apply(workspace, &bad).is_err());
            assert_eq!(store.checkpoint(workspace).unwrap().0, "old");
            assert_eq!(store.orders(workspace).unwrap().len(), 1);
            let mut committed = bad;
            committed["cursor"] = json!("new");
            store.apply(workspace, &committed).unwrap();
            assert_eq!(store.checkpoint(workspace).unwrap().0, "new");
            assert!(store.orders(workspace).unwrap().is_empty());
            store.save_draft(workspace, &id, &form).unwrap();
            assert_eq!(
                store.enqueue(workspace, &id, payload, &form).unwrap(),
                number
            );
            assert!(store.orders(workspace).unwrap().is_empty());
        }
        std::fs::remove_dir_all(directory).unwrap();
    }
}
