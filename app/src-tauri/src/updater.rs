//! In-app updates. Checks the release feed (`latest.json` on GitHub Releases, signed with the
//! updater key in tauri.conf.json) at start and then every 6 hours, and on demand from the
//! Updates page. A found update is only shown: the owner reads its notes and installs it from the
//! Updates page (or the menu-bar panel's link to it); nothing installs on its own.
//!
//! The feed can require a minimum version (policy.rs). An install below it is locked: the sidecar
//! stops, the main window opens and shows only the reason and the update. The requirement is
//! remembered in a file, so a restart or being offline does not lift it; a later check does.
//!
//! Install: download (the signature is checked by tauri-plugin-updater), stop the sidecar so the
//! WhatsApp session and the database close cleanly, install, restart.
//!
//! The state lives behind its own mutex, which is never held across an await or a tauri call.

use std::path::PathBuf;
use std::sync::{Arc, Mutex};
use std::time::{Duration, SystemTime, UNIX_EPOCH};

use serde::Serialize;
use tauri::{AppHandle, Emitter, Manager};
use tauri_plugin_updater::{Update, UpdaterExt};

use crate::policy::{self, Required};
use crate::sidecar::{self, Shared};

const INTERVAL: Duration = Duration::from_secs(6 * 60 * 60);
/// After a failed check, for example at login before the network is up.
const RETRY: Duration = Duration::from_secs(5 * 60);
/// The remembered requirement, in the app's config directory.
const REQUIRED_FILE: &str = "required-update.json";
/// Event sent to every window when the state changes.
const EVENT: &str = "update-state";

#[derive(Clone, Serialize)]
pub struct Available {
    pub version: String,
    /// Release highlights from latest.json (Markdown bullets).
    pub notes: String,
    /// Release date, Unix seconds.
    pub date: Option<i64>,
    /// The update upgrades the database: this version cannot open the data afterwards.
    pub one_way: bool,
}

/// Data that a newer version of Pigeonhole upgraded.
#[derive(Clone, Serialize)]
pub struct NewerData {
    /// The version that last used it, if known.
    pub app_version: Option<String>,
}

#[derive(Clone, Serialize)]
pub struct UpdateState {
    pub current: String,
    pub available: Option<Available>,
    /// The installed version may not go on without the update.
    pub required: Option<Required>,
    /// The installed version is too old for the data.
    pub newer_data: Option<NewerData>,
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
            required: None,
            newer_data: None,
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

fn required_file(app: &AppHandle) -> Option<PathBuf> {
    match app.path().app_config_dir() {
        Ok(d) => Some(d.join(REQUIRED_FILE)),
        Err(e) => {
            log::error!("no config directory: {e}");
            None
        }
    }
}

/// Opens the main window, which shows the lock.
fn show_lock(app: &AppHandle) {
    let h = app.clone();
    let _ = app.run_on_main_thread(move || crate::show_main_window(&h));
}

/// Applies a changed requirement: locks (stops the sidecar, opens the window) or unlocks, and
/// remembers it for the next start.
fn apply_required(app: &AppHandle, before: Option<&Required>, now: Option<&Required>) {
    if before == now {
        return;
    }
    if let Some(Err(e)) = required_file(app).map(|p| policy::save(&p, now)) {
        log::error!("required update not remembered: {e}");
    }
    let shared = app.state::<Arc<Shared>>().inner().clone();
    if before.is_some() == now.is_some() {
        return; // only the text or the minimum changed
    }
    shared.hold(now.is_some());
    match now {
        Some(r) => {
            log::warn!("versions below {} must update; locking", r.minimum_version);
            tauri::async_runtime::spawn_blocking(move || sidecar::stop_running(&shared));
            show_lock(app);
        }
        None => log::info!("the update is no longer required; unlocking"),
    }
}

/// Called by the supervisor when the data turns out to belong to a newer version (Some, with
/// that version or ""), and before it tries again (None).
pub fn newer_data(app: &AppHandle, version: Option<String>) {
    let locked = version.is_some();
    let s = app.state::<Updates>().edit(|s| {
        s.newer_data = version.map(|v| NewerData {
            app_version: Some(v).filter(|v| !v.is_empty()),
        });
    });
    publish(app, &s);
    if locked {
        show_lock(app);
    }
}

/// Restores a remembered requirement and starts the periodic check. Call once from setup, after
/// `Shared` is managed and before the sidecar starts.
pub fn init(app: &AppHandle, shared: &Shared) {
    let version = app.package_info().version.to_string();
    let required = required_file(app).and_then(|p| policy::load(&p, &version));
    let updates = Updates::new(version);
    if let Some(r) = required {
        log::warn!("versions below {} must update; locked", r.minimum_version);
        updates.edit(|s| s.required = Some(r));
        shared.hold(true);
        show_lock(app);
    }
    app.manage(updates);
    let app = app.clone();
    tauri::async_runtime::spawn(async move {
        loop {
            let s = check(&app).await;
            tokio::time::sleep(if s.error.is_some() { RETRY } else { INTERVAL }).await;
        }
    });
}

/// Takes over what a successful check found (None: up to date) and locks or unlocks.
fn found(app: &AppHandle, update: Option<&Update>) -> UpdateState {
    let updates = app.state::<Updates>();
    let before = updates.snapshot().required;
    let s = updates.edit(|s| {
        s.checking = false;
        s.last_checked = Some(now());
        s.error = None;
        s.required = update.and_then(|u| policy::required(&u.raw_json, &s.current, &u.version));
        s.available = update.map(|u| Available {
            version: u.version.clone(),
            notes: u.body.clone().unwrap_or_default(),
            date: u.date.map(|d| d.unix_timestamp()),
            one_way: policy::one_way(&u.raw_json),
        });
    });
    publish(app, &s);
    apply_required(app, before.as_ref(), s.required.as_ref());
    s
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
    match result {
        Ok(update) => {
            let s = found(app, update.as_ref());
            if let Some(a) = &s.available {
                log::info!("update available: {} -> {}", s.current, a.version);
            }
            s
        }
        Err(e) => {
            log::warn!("update check failed: {e}");
            let s = updates.edit(|s| {
                s.checking = false;
                s.last_checked = Some(now());
                s.error = Some(e);
            });
            publish(app, &s);
            s
        }
    }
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
            Ok(None) => {
                found(&app, None);
                return Err(fail(&app, "no update available".into()));
            }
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
    // Off the async worker: `shutdown` blocks on requests to the sidecar.
    let shared = app.state::<Arc<Shared>>().inner().clone();
    if let Err(e) = tauri::async_runtime::spawn_blocking(move || sidecar::shutdown(&shared)).await {
        log::error!("sidecar shutdown failed: {e}");
    }
    if let Err(e) = update.install(bytes) {
        // The sidecar is already stopped: restart the installed (old) version rather than
        // leave the app without WhatsApp. The next check offers the update again.
        log::error!("update install failed, restarting the current version: {e}");
    }
    app.restart();
}
