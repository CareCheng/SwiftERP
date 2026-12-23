use crate::App;
use serde_json::Value;
#[cfg(not(target_os = "windows"))]
use std::process::Command;
use tauri::State;

#[tauri::command]
pub fn open_passkey_browser(app: State<'_, App>, ticket: String) -> Result<(), String> {
    if ticket.len() != 64 || !ticket.bytes().all(|value| value.is_ascii_hexdigit()) {
        return Err("浏览器验证请求无效".into());
    }
    let mut origin = app
        .connection
        .lock()
        .unwrap()
        .origin
        .clone()
        .ok_or("请先配置服务端")?;
    origin.set_path("/passkey");
    origin.set_fragment(Some(&format!("ticket={ticket}")));
    #[cfg(target_os = "windows")]
    {
        // The Windows shell uses the registered handler. No shell parses the URL.
        #[link(name = "shell32")]
        unsafe extern "system" {
            fn ShellExecuteW(
                hwnd: usize,
                operation: *const u16,
                file: *const u16,
                parameters: *const u16,
                directory: *const u16,
                show: i32,
            ) -> usize;
        }
        let operation: Vec<u16> = "open".encode_utf16().chain([0]).collect();
        let target: Vec<u16> = origin.as_str().encode_utf16().chain([0]).collect();
        let result = unsafe {
            ShellExecuteW(
                0,
                operation.as_ptr(),
                target.as_ptr(),
                std::ptr::null(),
                std::ptr::null(),
                1,
            )
        };
        if result <= 32 {
            return Err("无法打开系统浏览器".into());
        }
    }
    #[cfg(not(target_os = "windows"))]
    {
        #[cfg(target_os = "macos")]
        let launcher = "open";
        #[cfg(not(target_os = "macos"))]
        let launcher = "xdg-open";
        let mut child = Command::new(launcher)
            .arg(origin.as_str())
            .spawn()
            .map_err(|_| "无法打开系统浏览器")?;
        std::thread::spawn(move || {
            let _ = child.wait();
        });
    }
    Ok(())
}

#[tauri::command]
pub fn native_passkey_available() -> bool {
    #[cfg(any(target_os = "windows", target_os = "macos"))]
    unsafe {
        return platform::swifterp_passkey_available();
    }
    #[cfg(not(any(target_os = "windows", target_os = "macos")))]
    false
}

#[tauri::command]
pub async fn native_passkey(
    window: tauri::WebviewWindow,
    app: State<'_, App>,
    mode: String,
    options: Value,
) -> Result<Option<Value>, String> {
    if !matches!(mode.as_str(), "login" | "second" | "register" | "reauth") {
        return Err("Passkey 操作无效".into());
    }
    let origin = app
        .connection
        .lock()
        .unwrap()
        .origin
        .clone()
        .ok_or("请先配置服务端")?;
    let rp = options
        .get("rpId")
        .or_else(|| options.pointer("/rp/id"))
        .and_then(Value::as_str);
    if origin.scheme() != "https" || rp.is_none() || rp != origin.host_str() {
        return Ok(None);
    }
    #[cfg(target_os = "windows")]
    return platform::windows(
        window,
        origin.origin().ascii_serialization(),
        mode == "register",
        options,
    )
    .await
    .map(Some);
    #[cfg(target_os = "macos")]
    return platform::macos(window, mode == "register", options)
        .await
        .map(Some);
    #[cfg(not(any(target_os = "windows", target_os = "macos")))]
    {
        let _ = window;
        Ok(None)
    }
}

#[cfg(any(target_os = "windows", target_os = "macos"))]
mod platform {
    use serde_json::Value;

    unsafe extern "C" {
        pub fn swifterp_passkey_available() -> bool;
    }

    #[cfg(target_os = "windows")]
    mod windows;
    #[cfg(target_os = "windows")]
    pub use windows::call as windows;

    #[cfg(target_os = "macos")]
    pub async fn macos(
        window: tauri::WebviewWindow,
        create: bool,
        options: Value,
    ) -> Result<Value, String> {
        use std::ffi::{CStr, CString, c_char, c_void};
        type Reply = std::sync::mpsc::Sender<Result<Value, String>>;
        unsafe extern "C" {
            fn swifterp_macos_passkey(
                window: *mut c_void,
                options: *const c_char,
                create: bool,
                context: *mut c_void,
                complete: extern "C" fn(*mut c_void, *const c_char, *const c_char),
            );
        }
        extern "C" fn complete(ctx: *mut c_void, json: *const c_char, error: *const c_char) {
            let reply = unsafe { Box::from_raw(ctx.cast::<Reply>()) };
            let parsed = unsafe {
                if !json.is_null() {
                    serde_json::from_slice(CStr::from_ptr(json).to_bytes())
                        .map_err(|_| "Passkey 响应无效".into())
                } else if !error.is_null() {
                    Err(CStr::from_ptr(error).to_string_lossy().into_owned())
                } else {
                    Err("没有取得 Passkey".into())
                }
            };
            let _ = reply.send(parsed);
        }
        let data = CString::new(options.to_string()).map_err(|_| "Passkey 参数无效")?;
        let parent = window.ns_window().map_err(|_| "窗口尚未准备好")? as usize;
        let (send, receive) = std::sync::mpsc::channel();
        window
            .run_on_main_thread(move || unsafe {
                swifterp_macos_passkey(
                    parent as *mut c_void,
                    data.as_ptr(),
                    create,
                    Box::into_raw(Box::new(send)).cast(),
                    complete,
                );
            })
            .map_err(|_| "无法打开系统 Passkey 窗口")?;
        tauri::async_runtime::spawn_blocking(move || {
            receive
                .recv()
                .map_err(|_| "系统 Passkey 窗口已关闭".to_string())?
        })
        .await
        .map_err(|_| "系统 Passkey 窗口不可用")?
    }
}
