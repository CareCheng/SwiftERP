#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

mod passkey;
mod updates;
mod workspace;

use reqwest::{Client, Method, redirect::Policy};
use serde::{Deserialize, Serialize};
use serde_json::{Value, json};
use std::{fs, path::PathBuf, time::Duration};
use tauri::{Manager, State};
use tokio::sync::Mutex;
use url::{Host, Url};
use workspace::{DeviceGrant, Request, Store, exchange};

struct Connection {
    origin: Option<Url>,
    token: Option<String>,
    grant: Option<DeviceGrant>,
    access_until: i64,
    store: Store,
    online: bool,
}
struct App {
    configuration: PathBuf,
    connection: Mutex<Connection>,
    client: Client,
}

fn validate_health(body: &Value) -> Result<(), String> {
    if body["service"] != "SwiftERP" || body["apiVersion"] != 1 {
        return Err("该地址未运行兼容的 SwiftERP 服务".into());
    }
    if body["syncVersion"].as_u64().unwrap_or(0) < 2 {
        return Err("请先升级 SwiftERP 服务端以使用批次与生产作业".into());
    }
    Ok(())
}

fn address(raw: &str) -> Result<Url, String> {
    let origin = Url::parse(raw.trim()).map_err(|_| "请输入完整的服务端地址")?;
    let loopback = matches!(origin.host(), Some(Host::Domain("localhost")))
        || matches!(origin.host(), Some(Host::Ipv4(ip)) if ip.is_loopback())
        || matches!(origin.host(), Some(Host::Ipv6(ip)) if ip.is_loopback());
    let allowed = origin.scheme() == "https"
        || (cfg!(debug_assertions) && origin.scheme() == "http" && loopback);
    if !allowed
        || origin.host().is_none()
        || !origin.username().is_empty()
        || origin.password().is_some()
        || origin.path() != "/"
        || origin.query().is_some()
        || origin.fragment().is_some()
    {
        return Err("请输入 HTTPS 服务端地址，地址只包含协议、主机和端口".into());
    }
    Ok(origin)
}

fn connectivity_error(_: reqwest::Error) -> String {
    "无法连接服务端，请核对地址、证书及网络".into()
}

#[tauri::command]
async fn configured_address(app: State<'_, App>) -> Result<Option<String>, String> {
    Ok(app
        .connection
        .lock()
        .await
        .origin
        .as_ref()
        .map(|url| url.origin().ascii_serialization()))
}

#[tauri::command]
async fn configure_server(app: State<'_, App>, address: String) -> Result<String, String> {
    let origin = self::address(&address)?;
    let endpoint = origin
        .join("/api/v1/health")
        .map_err(|_| "服务端地址无效")?;
    let response = app
        .client
        .get(endpoint)
        .send()
        .await
        .map_err(connectivity_error)?;
    if !response.status().is_success() {
        return Err("无法验证 SwiftERP 服务".into());
    }
    let body: Value = response.json().await.map_err(connectivity_error)?;
    validate_health(&body)?;
    let canonical = origin.origin().ascii_serialization();
    let mut connection = app.connection.lock().await;
    if connection.origin.as_ref() == Some(&origin) {
        return Ok(canonical);
    }
    let temporary = app.configuration.with_extension("tmp");
    fs::write(&temporary, &canonical).map_err(|_| "无法保存服务端地址")?;
    fs::rename(&temporary, &app.configuration).map_err(|_| "无法保存服务端地址")?;
    connection.origin = Some(origin);
    connection.clear();
    Ok(canonical)
}

#[derive(Deserialize)]
struct ApiRequest {
    path: String,
    method: String,
    body: Option<Value>,
    key: Option<String>,
    version: Option<u32>,
    draft_id: Option<String>,
    draft: Option<Value>,
}

#[derive(Serialize)]
struct ApiResponse {
    status: u16,
    body: Value,
}

impl ApiResponse {
    fn unauthorized() -> Self {
        Self {
            status: 401,
            body: json!({ "message": "请登录后继续" }),
        }
    }
}

fn valid_route(method: &Method, path: &str) -> bool {
    let segments: Vec<&str> = path.split('/').collect();
    let identifier = |value: &str| {
        (value.len() == 32 || value.len() == 51) && value.bytes().all(|c| c.is_ascii_hexdigit())
    };
    match (method.as_str(), segments.as_slice()) {
        (
            "GET",
            [
                "",
                "session" | "summary" | "warehouses" | "products" | "inventory" | "documents"
                | "suppliers" | "finance" | "clock" | "account" | "passkeys",
            ],
        ) => true,
        (
            "POST",
            [
                "",
                "session" | "warehouses" | "products" | "documents" | "suppliers",
            ],
        ) => true,
        ("PUT", ["", "account"])
        | ("POST", ["", "account", "verify" | "totp" | "security"])
        | ("POST", ["", "session", "verify"])
        | ("POST", ["", "passkeys", "start" | "finish" | "bridge"])
        | ("POST", ["", "passkeys", "bridge", "result"])
        | ("DELETE", ["", "session"])
        | (
            "GET",
            [
                "",
                "finance",
                "receipt-statement" | "movements" | "payments",
            ],
        )
        | ("POST", ["", "finance", "settlements"]) => true,
        ("GET", ["", "documents" | "products", id])
        | ("GET", ["", "suppliers", id, "receiving-accounts"])
        | ("POST", ["", "documents", id, "reverse"])
        | ("GET", ["", "documents", id, "print" | "payments"])
        | ("POST", ["", "documents", id, "payments"])
        | (
            "PUT",
            [
                "",
                "products" | "suppliers" | "warehouses" | "documents",
                id,
            ],
        ) => identifier(id),
        ("POST", ["", "documents", id, "payments", payment, "reverse"]) => {
            identifier(id) && identifier(payment)
        }
        _ => false,
    }
}

#[tauri::command]
async fn api_request(
    app: State<'_, App>,
    window: tauri::WebviewWindow,
    mut request: ApiRequest,
) -> Result<ApiResponse, String> {
    let method = Method::from_bytes(request.method.as_bytes()).map_err(|_| "请求方法无效")?;
    let (path, query) = request
        .path
        .split_once('?')
        .map_or((request.path.as_str(), None), |(p, q)| (p, Some(q)));
    if !valid_route(&method, path) || query.is_some_and(|q| q.len() > 1400) {
        return Err("请求路径无效".into());
    }
    let login = method == Method::POST && path == "/session";
    let session_result = login
        || matches!(
            path,
            "/session/verify" | "/passkeys/finish" | "/passkeys/bridge/result"
        );
    let public =
        session_result || matches!(path, "/passkeys" | "/passkeys/start" | "/passkeys/bridge");
    let mut connection = app.connection.lock().await;
    let origin = connection.origin.clone().ok_or("请先配置服务端")?;
    if method == Method::GET && path == "/session" {
        return connection.restore(&app.client).await;
    }
    if login {
        request
            .body
            .as_mut()
            .and_then(Value::as_object_mut)
            .ok_or("登录请求无效")?
            .insert("client".into(), json!("app"));
    }
    if method == Method::POST
        && path == "/documents"
        && let Some(grant) = connection.grant.clone()
    {
        if !grant.offline() && connection.token.is_none() {
            return Ok(ApiResponse::unauthorized());
        }
        let draft_id = request
            .draft_id
            .as_deref()
            .filter(|id| uuid::Uuid::parse_str(id).is_ok())
            .ok_or("本机单据标识无效")?;
        let workspace = grant.workspace();
        let number = connection.store.enqueue(
            &workspace,
            draft_id,
            request.body.ok_or("单据内容不能为空")?,
            &request.draft.unwrap_or(Value::Null),
        )?;
        if connection.synchronize(&app.client).await.is_err() {
            connection.online = false;
        }
        let posted = connection
            .store
            .items(&workspace, "documents")?
            .into_iter()
            .find(|item| item["clientDocumentId"] == draft_id);
        let issue = connection
            .store
            .orders(&workspace)?
            .into_iter()
            .find(|order| order.id == draft_id)
            .map(|order| order.note)
            .unwrap_or_default();
        return Ok(ApiResponse {
            status: 201,
            body: posted.unwrap_or_else(
                || json!({"id":draft_id,"number":number,"pending":true,"issue":issue}),
            ),
        });
    }
    let wire = Request {
        method: method.clone(),
        path,
        query,
        body: request.body.as_ref(),
        key: request.key.as_deref(),
        version: request.version,
        cursor: None,
    };
    let mut response = if public {
        exchange(&app.client, &origin, connection.token.as_deref(), &wire).await?
    } else {
        let result = connection.network(&app.client, &wire).await;
        if method == Method::DELETE && path == "/session" {
            if result
                .as_ref()
                .is_ok_and(|response| ![204, 401].contains(&response.status))
            {
                return result;
            }
            if connection.grant.is_some() {
                DeviceGrant::clear(&origin.origin().ascii_serialization())?;
            }
            connection.clear();
            return Ok(ApiResponse {
                status: 204,
                body: Value::Null,
            });
        }
        match result {
            Ok(response) if method != Method::GET || !(502..=504).contains(&response.status) => {
                response
            }
            other => {
                if method == Method::GET
                    && let Some(grant) = &connection.grant
                {
                    if !grant.offline() {
                        connection.clear();
                        return Ok(ApiResponse::unauthorized());
                    }
                    if let Some(body) = connection.store.cached(grant, path, query)? {
                        return Ok(ApiResponse { status: 200, body });
                    }
                }
                other?
            }
        }
    };
    if session_result && response.status == 200 && response.body.get("token").is_some() {
        connection.accept(&mut response.body)?;
    }
    if path == "/passkeys/bridge/result" && matches!(response.status, 200 | 204) {
        let _ = window.set_focus();
    }
    Ok(response)
}

#[tauri::command]
async fn workspace_action(
    app: State<'_, App>,
    action: String,
    id: Option<String>,
    draft: Option<Value>,
) -> Result<Value, String> {
    let mut connection = app.connection.lock().await;
    let mut error = String::new();
    match action.as_str() {
        "sync" => {
            if let Err(issue) = connection.synchronize(&app.client).await {
                connection.online = false;
                if connection
                    .grant
                    .as_ref()
                    .is_some_and(|grant| !grant.offline())
                {
                    connection.clear();
                }
                error = issue;
            }
        }
        "save" | "discard" => {
            if let Some(grant) = &connection.grant {
                let id = id
                    .as_deref()
                    .filter(|id| uuid::Uuid::parse_str(id).is_ok())
                    .ok_or("本机单据标识无效")?;
                if action == "save" {
                    connection.store.save_draft(
                        &grant.workspace(),
                        id,
                        &draft.ok_or("草稿内容不能为空")?,
                    )?;
                } else {
                    connection.store.discard(&grant.workspace(), id)?;
                }
            }
        }
        "status" => {}
        _ => return Err("同步操作无效".into()),
    }
    let (cursor, time, orders) = match &connection.grant {
        Some(grant) => {
            let (cursor, _, time) = connection.store.checkpoint(&grant.workspace())?;
            (cursor, time, connection.store.orders(&grant.workspace())?)
        }
        None => (String::new(), String::new(), Vec::new()),
    };
    Ok(json!({
        "online": connection.online, "time": time, "cursor": cursor, "orders": orders, "issue": error,
        "signedIn": connection.token.is_some() || connection.grant.is_some(),
        "user": connection.grant.as_ref().map(|grant| &grant.profile["user"]),
    }))
}

#[tauri::command]
fn print_document(window: tauri::WebviewWindow) -> Result<(), String> {
    #[cfg(target_os = "macos")]
    let result = window.print();
    #[cfg(not(target_os = "macos"))]
    let result = window.eval("window.print()");
    result.map_err(|_| "无法打开系统打印界面".into())
}

fn main() {
    tauri::Builder::default()
        .setup(|app| {
            let directory = app.path().app_config_dir()?;
            fs::create_dir_all(&directory)?;
            #[cfg(unix)]
            {
                use std::os::unix::fs::PermissionsExt;
                fs::set_permissions(&directory, fs::Permissions::from_mode(0o700))?;
            }
            let store = Store::open(&directory.join("workspaces.sqlite3"))
                .map_err(std::io::Error::other)?;
            let configuration = directory.join("server-url");
            let origin = fs::read_to_string(&configuration)
                .ok()
                .and_then(|value| address(&value).ok());
            let client = Client::builder()
                .timeout(Duration::from_secs(15))
                .redirect(Policy::none())
                .build()?;
            app.manage(App {
                configuration,
                connection: Mutex::new(Connection {
                    origin,
                    token: None,
                    grant: None,
                    access_until: 0,
                    store,
                    online: false,
                }),
                client,
            });
            Ok(())
        })
        .invoke_handler(tauri::generate_handler![
            configured_address,
            configure_server,
            api_request,
            workspace_action,
            print_document,
            updates::desktop_update_check,
            passkey::native_passkey_available,
            passkey::native_passkey,
            passkey::open_passkey_browser
        ])
        .run(tauri::generate_context!())
        .expect("SwiftERP desktop could not start");
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn account_routes_exclude_system_management() {
        assert!(valid_route(&Method::GET, "/account"));
        assert!(valid_route(&Method::PUT, "/account"));
        assert!(valid_route(&Method::POST, "/session/verify"));
        assert!(valid_route(&Method::POST, "/passkeys/bridge/result"));
        assert!(!valid_route(&Method::GET, "/users"));
        assert!(!valid_route(&Method::POST, "/users"));
        assert!(!valid_route(&Method::GET, "/audit"));
        assert!(!valid_route(&Method::GET, "/server/settings"));
    }

    #[test]
    fn stock_workflow_routes() {
        let document = format!("/documents/{}", "a".repeat(51));
        assert!(valid_route(&Method::GET, "/clock"));
        assert!(!valid_route(&Method::POST, "/clock"));
        assert!(valid_route(&Method::GET, "/finance/receipt-statement"));
        assert!(!valid_route(&Method::POST, "/finance/receipt-statement"));
        for ledger in ["/finance/movements", "/finance/payments"] {
            assert!(valid_route(&Method::GET, ledger));
            assert!(!valid_route(&Method::POST, ledger));
        }
        assert!(valid_route(&Method::POST, "/finance/settlements"));
        assert!(!valid_route(&Method::GET, "/finance/settlements"));
        let id = "abcdef0123456789abcdef0123456789";
        assert!(valid_route(&Method::GET, &format!("/products/{id}")));
        assert!(valid_route(
            &Method::GET,
            &format!("/suppliers/{id}/receiving-accounts")
        ));
        assert!(valid_route(&Method::PUT, &format!("/warehouses/{id}")));
        assert!(valid_route(&Method::PUT, &document));
        assert!(!valid_route(&Method::PUT, "/documents/unknown"));
    }
}
