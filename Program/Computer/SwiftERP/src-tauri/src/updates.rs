use semver::Version;
use serde::{Deserialize, Serialize};
use std::{sync::Mutex, time::Duration};
use tauri::{AppHandle, State};
use tauri_plugin_updater::{Update, UpdaterExt};

const RELEASES: &str = "https://github.com/CareCheng/SwiftERP/releases";
const API: &str = "https://api.github.com/repos/CareCheng/SwiftERP/releases?per_page=20";

#[derive(Default)]
pub struct PendingUpdate(Mutex<Option<Update>>);

#[derive(Serialize)]
pub struct UpdateStatus {
    available: bool,
    current: String,
    version: Option<String>,
    notes: Option<String>,
}

#[derive(Deserialize)]
struct Release {
    tag_name: String,
    draft: bool,
}

async fn endpoint(candidate: bool) -> Result<String, String> {
    if !candidate {
        return Ok(format!("{RELEASES}/latest/download/desktop-update.json"));
    }
    let releases = reqwest::Client::builder()
        .user_agent("SwiftERP")
        .timeout(Duration::from_secs(10))
        .redirect(reqwest::redirect::Policy::none())
        .build()
        .map_err(|_| "无法初始化更新检查")?
        .get(API)
        .send()
        .await
        .and_then(|response| response.error_for_status())
        .map_err(|_| "暂时无法读取官方候选版本")?
        .json::<Vec<Release>>()
        .await
        .map_err(|_| "官方候选版本信息无效")?;
    let tag = releases
        .iter()
        .filter(|entry| !entry.draft)
        .filter_map(|entry| {
            let version = Version::parse(entry.tag_name.strip_prefix('v')?).ok()?;
            if !version.build.is_empty()
                || !version.pre.is_empty() && !version.pre.as_str().starts_with("rc.")
            {
                return None;
            }
            Some((version, &entry.tag_name))
        })
        .max_by(|left, right| left.0.cmp(&right.0));
    match tag {
        Some((_, tag)) => Ok(format!("{RELEASES}/download/{tag}/desktop-update.json")),
        None => Err("当前没有桌面发布候选".into()),
    }
}

#[tauri::command]
pub async fn desktop_update_check(
    app: AppHandle,
    pending: State<'_, PendingUpdate>,
    candidate: Option<bool>,
) -> Result<UpdateStatus, String> {
    let version = &app.package_info().version;
    let available = app
        .config()
        .plugins
        .0
        .get("updater")
        .and_then(|value| value.get("pubkey"))
        .and_then(|value| value.as_str())
        .is_some_and(|key| !key.is_empty());
    let mut status = UpdateStatus {
        available,
        current: version.to_string(),
        version: None,
        notes: None,
    };
    if !available {
        return Ok(status);
    }
    let address = endpoint(candidate.unwrap_or_else(|| !version.pre.is_empty())).await?;
    let mut update = app
        .updater_builder()
        .endpoints(vec![address.parse().map_err(|_| "更新地址无效")?])
        .map_err(|_| "更新地址无效")?
        .timeout(Duration::from_secs(15))
        .build()
        .map_err(|_| "桌面更新配置无效")?
        .check()
        .await
        .map_err(|error| {
            eprintln!("SwiftERP desktop update check: {error}");
            "暂时无法检查桌面应用更新"
        })?;
    if let Some(ref mut next) = update {
        let prefix = format!(
            "/CareCheng/SwiftERP/releases/download/v{}/SwiftERP-update-",
            next.version
        );
        if next.download_url.scheme() != "https"
            || next.download_url.host_str() != Some("github.com")
            || next.download_url.username() != ""
            || !next.download_url.path().starts_with(&prefix)
        {
            return Err("桌面更新附件地址无效".into());
        }
        next.timeout = Some(Duration::from_secs(600));
        status.version = Some(next.version.clone());
        status.notes = next.body.clone();
    }
    *pending.0.lock().map_err(|_| "更新状态不可用")? = update;
    Ok(status)
}

#[tauri::command]
pub async fn desktop_update_install(
    app: AppHandle,
    pending: State<'_, PendingUpdate>,
    version: String,
) -> Result<(), String> {
    let update = {
        let mut slot = pending.0.lock().map_err(|_| "更新状态不可用")?;
        if slot.as_ref().is_none_or(|next| next.version != version) {
            return Err("更新计划已失效，请重新检查".into());
        }
        slot.take().unwrap()
    };
    if let Err(error) = update.download_and_install(|_, _| {}, || {}).await {
        eprintln!("SwiftERP desktop update install: {error}");
        *pending.0.lock().map_err(|_| "更新状态不可用")? = Some(update);
        return Err("安装更新失败，请检查网络、签名及系统安装权限".into());
    }
    app.restart()
}
