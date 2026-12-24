use serde::{Deserialize, Serialize};
use std::time::Duration;
use tauri::AppHandle;

const UPDATE_FEED: &str = "https://raw.githubusercontent.com/CareCheng/SwiftERP/update-feed";

#[derive(Deserialize)]
struct ClientUpdateManifest {
    version: String,
    #[serde(default)]
    notes: String,
}

#[derive(Serialize)]
pub struct UpdateStatus {
    available: bool,
    current: String,
    version: Option<String>,
    notes: Option<String>,
    #[serde(rename = "releaseUrl")]
    release_url: Option<String>,
}

fn version_key(value: &str) -> Option<(u64, u64, u64, bool, u64)> {
    let (base, candidate) = value
        .split_once("-rc.")
        .map_or((value, None), |(base, number)| (base, Some(number)));
    let mut parts = base.split('.');
    let major = parts.next()?.parse().ok()?;
    let minor = parts.next()?.parse().ok()?;
    let patch = parts.next()?.parse().ok()?;
    if parts.next().is_some() {
        return None;
    }
    let candidate_number = candidate.map_or(Some(0), |number| number.parse().ok())?;
    Some((major, minor, patch, candidate.is_none(), candidate_number))
}

#[tauri::command]
pub async fn desktop_update_check(
    app: AppHandle,
    candidate: Option<bool>,
) -> Result<UpdateStatus, String> {
    let current = app.package_info().version.to_string();
    let include_candidates = candidate.unwrap_or_else(|| current.contains("-rc."));
    let channel = if include_candidates { "rc" } else { "stable" };
    let address = format!("{UPDATE_FEED}/{channel}/client-updates.json");
    let manifest = reqwest::Client::builder()
        .timeout(Duration::from_secs(15))
        .build()
        .map_err(|_| "更新检查配置无效")?
        .get(address)
        .header("User-Agent", "SwiftERP")
        .send()
        .await
        .map_err(|error| {
            eprintln!("SwiftERP desktop update check: {error}");
            "暂时无法检查应用更新"
        })?
        .error_for_status()
        .map_err(|error| {
            eprintln!("SwiftERP desktop update feed: {error}");
            "暂时无法读取官方版本信息"
        })?
        .json::<ClientUpdateManifest>()
        .await
        .map_err(|error| {
            eprintln!("SwiftERP desktop update manifest: {error}");
            "官方版本信息格式无效"
        })?;
    let latest = manifest
        .version
        .strip_prefix('v')
        .ok_or("官方版本标签无效")?;
    let latest_key = version_key(latest).ok_or("官方版本号无效")?;
    let current_key = version_key(&current).ok_or("当前版本号无效")?;
    if !include_candidates && latest.contains("-rc.") {
        return Err("稳定更新渠道返回了候选版本".into());
    }
    let newer = latest_key > current_key;
    Ok(UpdateStatus {
        available: true,
        current,
        version: newer.then(|| latest.to_owned()),
        notes: newer.then_some(manifest.notes),
        release_url: newer.then(|| {
            format!(
                "https://github.com/CareCheng/SwiftERP/releases/tag/{}",
                manifest.version
            )
        }),
    })
}
