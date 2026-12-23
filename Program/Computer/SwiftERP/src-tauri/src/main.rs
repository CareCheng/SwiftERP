#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

mod passkey;
mod updates;

use reqwest::{Client, Method, redirect::Policy};
use serde::{Deserialize, Serialize};
use serde_json::{Value, json};
use std::{fs, path::PathBuf, sync::Mutex, time::Duration};
use tauri::{Manager, State};
use url::{Host, Url};

struct Connection {
    origin: Option<Url>,
    token: Option<String>,
    revision: u64,
}
struct App {
    configuration: PathBuf,
    connection: Mutex<Connection>,
    client: Client,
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
fn configured_address(app: State<'_, App>) -> Option<String> {
    app.connection
        .lock()
        .unwrap()
        .origin
        .as_ref()
        .map(|url| url.origin().ascii_serialization())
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
    if body["service"] != "SwiftERP" || body["apiVersion"] != 1 {
        return Err("该地址未运行兼容的 SwiftERP 服务".into());
    }
    let canonical = origin.origin().ascii_serialization();
    let mut connection = app.connection.lock().unwrap();
    if connection.origin.as_ref() == Some(&origin) {
        return Ok(canonical);
    }
    let temporary = app.configuration.with_extension("tmp");
    fs::write(&temporary, &canonical).map_err(|_| "无法保存服务端地址")?;
    fs::rename(&temporary, &app.configuration).map_err(|_| "无法保存服务端地址")?;
    connection.origin = Some(origin);
    connection.token = None;
    connection.revision += 1;
    Ok(canonical)
}

#[derive(Deserialize)]
struct ApiRequest {
    path: String,
    method: String,
    body: Option<Value>,
    key: Option<String>,
    version: Option<u32>,
}

#[derive(Serialize)]
struct ApiResponse {
    status: u16,
    body: Value,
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
        | ("GET", ["", "finance", "receipt-statement"])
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
    request: ApiRequest,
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
    let logout = method == Method::DELETE && path == "/session";
    let (mut url, token, revision) = {
        let connection = app.connection.lock().unwrap();
        let origin = connection.origin.clone().ok_or("请先配置服务端")?;
        (origin, connection.token.clone(), connection.revision)
    };
    if !public && token.is_none() {
        return Ok(ApiResponse {
            status: 401,
            body: json!({ "message": "请登录后继续" }),
        });
    }
    url.set_path(&format!("/api/v1{path}"));
    url.set_query(query);
    let mut builder = app.client.request(method, url);
    if let Some(ref token) = token {
        builder = builder.bearer_auth(token);
    }
    if let Some(key) = request.key {
        builder = builder.header("Idempotency-Key", key);
    }
    if let Some(version) = request.version {
        builder = builder.header("If-Match", format!("\"{version}\""));
    }
    if let Some(mut body) = request.body {
        if login {
            body.as_object_mut()
                .ok_or("登录请求无效")?
                .insert("client".into(), json!("app"));
        }
        builder = builder.json(&body);
    }
    let response = builder.send().await.map_err(connectivity_error)?;
    let status = response.status().as_u16();
    let mut body = if status == 204 {
        Value::Null
    } else {
        response.json().await.map_err(connectivity_error)?
    };
    let mut connection = app.connection.lock().unwrap();
    if connection.revision != revision || connection.token != token {
        return Err("当前会话已切换，请重新打开页面".into());
    }
    if logout || (status == 401 && !public) {
        connection.token = None;
        connection.revision += 1;
    }
    if session_result && status == 200 {
        let next = body
            .as_object_mut()
            .and_then(|object| object.remove("token"));
        let token = next
            .and_then(|value| value.as_str().filter(|s| s.len() == 64).map(str::to_owned))
            .ok_or("服务端会话无效")?;
        connection.token = Some(token);
        connection.revision += 1;
    }
    if path == "/passkeys/bridge/result" && matches!(status, 200 | 204) {
        let _ = window.set_focus();
    }
    Ok(ApiResponse { status, body })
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
        .plugin(tauri_plugin_updater::Builder::new().build())
        .manage(updates::PendingUpdate::default())
        .setup(|app| {
            let directory = app.path().app_config_dir()?;
            fs::create_dir_all(&directory)?;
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
                    revision: 0,
                }),
                client,
            });
            Ok(())
        })
        .invoke_handler(tauri::generate_handler![
            configured_address,
            configure_server,
            api_request,
            print_document,
            updates::desktop_update_check,
            updates::desktop_update_install,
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
