use base64::{Engine, engine::general_purpose::URL_SAFE_NO_PAD};
use serde::Deserialize;
use serde_json::{Value, json};
use std::ffi::c_void;
use std::ptr;

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct Options {
    challenge: String,
    rp: Option<RP>,
    rp_id: Option<String>,
    user: Option<User>,
    #[serde(default)]
    pub_key_cred_params: Vec<Algorithm>,
    #[serde(default)]
    exclude_credentials: Vec<Credential>,
    #[serde(default)]
    allow_credentials: Vec<Credential>,
}

#[derive(Deserialize)]
struct RP {
    id: String,
    name: String,
}
#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct User {
    id: String,
    name: String,
    display_name: String,
}
#[derive(Deserialize)]
struct Algorithm {
    alg: i32,
}
#[derive(Deserialize)]
struct Credential {
    id: String,
}

#[repr(C)]
struct Bytes {
    data: *const u8,
    size: u32,
}

impl Bytes {
    fn new(data: &[u8]) -> Self {
        Self {
            data: data.as_ptr(),
            size: data.len() as u32,
        }
    }
    fn encode(self) -> String {
        if self.data.is_null() || self.size == 0 {
            String::new()
        } else {
            URL_SAFE_NO_PAD
                .encode(unsafe { std::slice::from_raw_parts(self.data, self.size as usize) })
        }
    }
}

#[repr(C)]
struct Request {
    parent: *mut c_void,
    create: bool,
    rp_id: *const u16,
    rp_name: *const u16,
    user_id: Bytes,
    username: *const u16,
    display_name: *const u16,
    client_data: Bytes,
    algorithms: *const i32,
    algorithm_count: u32,
    credentials: *const Bytes,
    credential_count: u32,
}

#[repr(C)]
struct Response {
    id: Bytes,
    authenticator: Bytes,
    signature: Bytes,
    user: Bytes,
    attestation: Bytes,
}

unsafe extern "C" {
    fn swifterp_windows_passkey(
        request: *const Request,
        context: *mut c_void,
        complete: extern "C" fn(*mut c_void, *mut Response),
    ) -> i32;
}

pub async fn call(
    window: tauri::WebviewWindow,
    origin: String,
    create: bool,
    options: Value,
) -> Result<Value, String> {
    let parent = window.hwnd().map_err(|_| "窗口尚未准备好")?.0 as usize;
    tauri::async_runtime::spawn_blocking(move || perform(parent, &origin, create, options))
        .await
        .map_err(|_| "Windows Passkey 窗口不可用")?
}

fn wide(value: &str) -> Vec<u16> {
    value.encode_utf16().chain([0]).collect()
}

fn perform(parent: usize, origin: &str, create: bool, options: Value) -> Result<Value, String> {
    let options: Options = serde_json::from_value(options).map_err(|_| "Passkey 参数无效")?;
    let rp_id = wide(
        options
            .rp_id
            .as_deref()
            .or(options.rp.as_ref().map(|rp| rp.id.as_str()))
            .ok_or("缺少 Passkey 域名")?,
    );
    let rp_name = wide(
        options
            .rp
            .as_ref()
            .map(|rp| rp.name.as_str())
            .unwrap_or("SwiftERP"),
    );
    let (user_id, username, display_name) = if let Some(user) = options.user {
        (
            URL_SAFE_NO_PAD
                .decode(user.id)
                .map_err(|_| "账户标识无效")?,
            wide(&user.name),
            wide(&user.display_name),
        )
    } else {
        (Vec::new(), wide(""), wide(""))
    };
    let source = if create {
        options.exclude_credentials
    } else {
        options.allow_credentials
    };
    let decoded = source
        .into_iter()
        .map(|item| URL_SAFE_NO_PAD.decode(item.id))
        .collect::<Result<Vec<_>, _>>()
        .map_err(|_| "凭据标识无效")?;
    let credentials: Vec<_> = decoded.iter().map(|item| Bytes::new(item)).collect();
    let algorithms: Vec<_> = options
        .pub_key_cred_params
        .iter()
        .map(|item| item.alg)
        .collect();
    let client_data = json!({"type": if create { "webauthn.create" } else { "webauthn.get" },
        "origin": origin, "challenge": options.challenge, "crossOrigin": false})
    .to_string();
    let request = Request {
        parent: parent as *mut c_void,
        create,
        rp_id: rp_id.as_ptr(),
        rp_name: rp_name.as_ptr(),
        user_id: Bytes::new(&user_id),
        username: username.as_ptr(),
        display_name: display_name.as_ptr(),
        client_data: Bytes::new(client_data.as_bytes()),
        algorithms: algorithms.as_ptr(),
        algorithm_count: algorithms.len() as u32,
        credentials: credentials.as_ptr(),
        credential_count: credentials.len() as u32,
    };
    extern "C" fn complete(context: *mut c_void, response: *mut Response) {
        let result = unsafe { &mut *context.cast::<Option<(String, Value)>>() };
        let response = unsafe { ptr::read(response) };
        let id = response.id.encode();
        *result = Some((
            id,
            json!({"authenticatorData":response.authenticator.encode(), "signature":response.signature.encode(),
            "userHandle":response.user.encode(), "attestationObject":response.attestation.encode()}),
        ));
    }
    let mut result: Option<(String, Value)> = None;
    let status = unsafe {
        swifterp_windows_passkey(
            &request,
            (&mut result as *mut Option<(String, Value)>).cast(),
            complete,
        )
    };
    let (id, mut response) = result.ok_or_else(|| {
        format!(
            "Windows Passkey 验证未完成（0x{:08X}）。可重试或使用系统浏览器。",
            status as u32
        )
    })?;
    response["clientDataJSON"] = json!(URL_SAFE_NO_PAD.encode(client_data.as_bytes()));
    if create {
        response
            .as_object_mut()
            .unwrap()
            .retain(|key, _| key == "clientDataJSON" || key == "attestationObject");
    } else {
        response
            .as_object_mut()
            .unwrap()
            .remove("attestationObject");
    }
    Ok(
        json!({"id":id,"rawId":id,"type":"public-key","response":response,"clientExtensionResults":{}}),
    )
}
