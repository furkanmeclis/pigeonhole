//! In-app updates. Checks the release feed (`latest.json` on GitHub Releases, signed with the
//! updater key in tauri.conf.json) 20 seconds after start and then every 6 hours, and on demand
//! from the Updates page. A found update is only shown: the owner reads its notes and installs
//! it from the Updates page (or the menu-bar panel's link to it); nothing installs on its own.
//!
//! Install: download (the signature is checked by tauri-plugin-updater), stop the sidecar so the
//! WhatsApp session and the database close cleanly, install, restart.
//!
//! The state lives behind its own mutex, which is never held across an await or a tauri call.

use std::sync::Mutex;
use std::time::{Duration, SystemTime, UNIX_EPOCH};

use serde::Serialize;
use tauri::{AppHandle, Emitter, Manager};
use tauri_plugin_updater::UpdaterExt;

const FIRST_CHECK: Duration = Duration::from_secs(20);
const INTERVAL: Duration = Duration::from_secs(6 * 60 * 60);
/// Event sent to every window when the state changes.
const EVENT: &str = "update-state";

#[derive(Clone, Serialize)]
pub struct Available {
    pub version: String,
    /// Release highlights from latest.json (Markdown bullets).
    pub notes: String,
    /// Release date, Unix seconds.
    pub date: Option<i64>,
}

#[derive(Clone, Serialize)]
pub struct UpdateState {
    pub current: String,
    pub available: Option<Available>,
    pub checking: bool,
    /// Last finished check, Unix seconds.
    pub last_checked: Option<i64>,
    /// "idle", "downloading" or "installing".
    pub phase: &'static str,
    pub downloaded: u64,
    pub total: Option<u64>,
    /// The last check or install error, in English (the page shows its own text).
    pub error: Option<String>,
}

pub struct Updates(Mutex<UpdateState>);

impl Updates {
    pub fn new(current: String) -> Self {
        Self(Mutex::new(UpdateState {
            current,
            available: None,
            checking: false,
            last_checked: None,
            phase: "idle",
            downloaded: 0,
            total: None,
            error: None,
        }))
    }

    fn snapshot(&self) -> UpdateState {
        self.0.lock().unwrap_or_else(|e| e.into_inner()).clone()
    }

    fn edit(&self, f: impl FnOnce(&mut UpdateState)) -> UpdateState {
        let mut s = self.0.lock().unwrap_or_else(|e| e.into_inner());
        f(&mut s);
        s.clone()
    }
}

fn now() -> i64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_secs() as i64)
        .unwrap_or(0)
}

fn publish(app: &AppHandle, s: &UpdateState) {
    let _ = app.emit(EVENT, s);
}

/// Starts the periodic check. Call once from setup.
pub fn init(app: &AppHandle) {
    let version = app.package_info().version.to_string();
    app.manage(Updates::new(version));
    let app = app.clone();
    tauri::async_runtime::spawn(async move {
        tokio::time::sleep(FIRST_CHECK).await;
        loop {
            let _ = check(&app).await;
            tokio::time::sleep(INTERVAL).await;
        }
    });
}

async fn check(app: &AppHandle) -> UpdateState {
    let updates = app.state::<Updates>();
    if updates.snapshot().checking || updates.snapshot().phase != "idle" {
        return updates.snapshot();
    }
    let s = updates.edit(|s| s.checking = true);
    publish(app, &s);

    let result = match app.updater() {
        Ok(u) => u.check().await.map_err(|e| e.to_string()),
        Err(e) => Err(e.to_string()),
    };
    let s = updates.edit(|s| {
        s.checking = false;
        s.last_checked = Some(now());
        match result {
            Ok(found) => {
                s.error = None;
                s.available = found.map(|u| Available {
                    version: u.version,
                    notes: u.body.unwrap_or_default(),
                    date: u.date.map(|d| d.unix_timestamp()),
                });
            }
            Err(e) => {
                log::warn!("update check failed: {e}");
                s.error = Some(e);
            }
        }
    });
    if let Some(a) = &s.available {
        log::info!("update available: {} -> {}", s.current, a.version);
    }
    publish(app, &s);
    s
}

#[tauri::command]
pub fn update_state(updates: tauri::State<'_, Updates>) -> UpdateState {
    updates.snapshot()
}

#[tauri::command]
pub async fn update_check(app: AppHandle) -> UpdateState {
    check(&app).await
}

/// Downloads and installs the available update, then restarts the app. Returns only on error.
#[tauri::command]
pub async fn update_install(app: AppHandle) -> Result<(), String> {
    let updates = app.state::<Updates>();
    let fail = |app: &AppHandle, e: String| {
        log::error!("update install failed: {e}");
        let s = app.state::<Updates>().edit(|s| {
            s.phase = "idle";
            s.error = Some(e.clone());
        });
        publish(app, &s);
        e
    };

    if updates.snapshot().phase != "idle" {
        return Err("an update is already being installed".into());
    }
    let update = match app.updater().map_err(|e| e.to_string()) {
        Ok(u) => match u.check().await {
            Ok(Some(u)) => u,
            Ok(None) => return Err(fail(&app, "no update available".into())),
            Err(e) => return Err(fail(&app, e.to_string())),
        },
        Err(e) => return Err(fail(&app, e)),
    };

    let s = updates.edit(|s| {
        s.phase = "downloading";
        s.downloaded = 0;
        s.total = None;
        s.error = None;
    });
    publish(&app, &s);

    let progress_app = app.clone();
    let bytes = update
        .download(
            move |chunk, total| {
                let s = progress_app.state::<Updates>().edit(|s| {
                    s.downloaded += chunk as u64;
                    s.total = total;
                });
                publish(&progress_app, &s);
            },
            || {},
        )
        .await
        .map_err(|e| fail(&app, e.to_string()))?;

    let s = updates.edit(|s| s.phase = "installing");
    publish(&app, &s);
    log::info!("installing update {}", update.version);

    // Close WhatsApp and the database before the files are replaced (on Windows the installer
    // also ends this process).
    if let Some(shared) = app.try_state::<std::sync::Arc<crate::sidecar::Shared>>() {
        crate::sidecar::shutdown(&shared);
    }
    if let Err(e) = update.install(bytes) {
        // The sidecar is already stopped: restart the installed (old) version rather than
        // leave the app without WhatsApp. The next check offers the update again.
        log::error!("update install failed, restarting the current version: {e}");
    }
    app.restart();
}
