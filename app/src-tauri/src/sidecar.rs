//! Lifecycle of the `pigeonholed serve` sidecar: control token (Keychain), spawn, ready line,
//! crash restart with exponential backoff, adoption of an already-running instance, graceful
//! stop on app exit.
//!
//! LOCKING RULE (whole crate): never call a tauri menu / tray / window / webview API while
//! holding any of our mutexes (`Shared::tray`, `Shared::child`, `Shared::adopted`). Those
//! APIs may run synchronously on the main thread, and main-thread handlers (menu clicks)
//! take the same locks, so holding one across such a call can deadlock. Copy what you need
//! (`Shared::tray_snapshot`), drop the guard, then call tauri.

use std::path::PathBuf;
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Mutex, MutexGuard};
use std::time::{Duration, Instant};

use base64::Engine;
use serde::{Deserialize, Serialize};
use tauri::{AppHandle, Emitter};
use tauri_plugin_shell::process::{CommandChild, CommandEvent};
use tauri_plugin_shell::ShellExt;
use tokio::sync::{mpsc::Receiver, watch, Notify};

use crate::tray::TrayModel;

pub const KEYCHAIN_SERVICE: &str = "app.pigeonhole.desktop";
pub const KEYCHAIN_ACCOUNT: &str = "control-token";
const TOKEN_ENV: &str = "PIGEONHOLE_CONTROL_TOKEN";
/// Exact sidecar arguments. `--exit-on-stdin-eof` makes the sidecar stop when our end of
/// its stdin pipe closes, i.e. when this process dies for any reason.
pub const SIDECAR_ARGS: [&str; 4] = [
    "serve",
    "--control-token-env",
    TOKEN_ENV,
    "--exit-on-stdin-eof",
];
/// `pigeonholed serve` exit code: another instance holds the data directory lock.
pub const EXIT_ALREADY_RUNNING: i32 = 3;
/// `pigeonholed serve` exit code: a newer version of Pigeonhole upgraded the data.
pub const EXIT_NEWER_DATA: i32 = 4;
const READY_TIMEOUT: Duration = Duration::from_secs(20);
const HEALTHY_RESET: Duration = Duration::from_secs(5 * 60);
const STOP_GRACE: Duration = Duration::from_secs(5);
const ADOPTED_POLL: Duration = Duration::from_secs(2);

/// Ports announced by the sidecar's ready line.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct Ports {
    pub mcp_port: u16,
    pub control_port: u16,
}

/// Why the app is locked: the sidecar does not run and the windows show only the way out.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize)]
#[serde(rename_all = "snake_case")]
pub enum Lock {
    /// The release feed requires a newer version (policy.rs).
    UpdateRequired,
    /// A newer version upgraded the data; this one cannot open it.
    NewerData,
}

/// State shared by the sidecar supervisor, the event stream, the tray and commands.
/// See the locking rule in the module docs.
pub struct Shared {
    token: String,
    ports: watch::Sender<Option<Ports>>,
    child: Mutex<Option<CommandChild>>,
    /// Pid of an adopted (not spawned by us) sidecar.
    adopted: Mutex<Option<u32>>,
    stopping: AtomicBool,
    /// A required update keeps the sidecar stopped (`hold`).
    held: watch::Sender<bool>,
    tray: Mutex<TrayModel>,
    /// Signals the tray renderer that the model changed.
    pub dirty: Notify,
    /// "Try again" clicked while another instance blocks us.
    pub retry: Notify,
    pub http: reqwest::Client,
}

impl Shared {
    pub fn new(token: String) -> Self {
        // reqwest is built with `rustls-no-provider` and panics without a process-wide
        // provider. Our requests are plain HTTP to loopback; install ring (what
        // tauri-plugin-updater uses). Idempotent: a second install is a no-op error.
        #[allow(deprecated)]
        let _ = rustls::crypto::ring::default_provider().install_default();
        let (ports, _) = watch::channel(None);
        Shared {
            token,
            ports,
            child: Mutex::new(None),
            adopted: Mutex::new(None),
            stopping: AtomicBool::new(false),
            held: watch::channel(false).0,
            tray: Mutex::new(TrayModel {
                lang: crate::i18n::Lang::from_setting("system"),
                ..TrayModel::default()
            }),
            dirty: Notify::new(),
            retry: Notify::new(),
            http: reqwest::Client::builder()
                .no_proxy()
                .connect_timeout(Duration::from_secs(5))
                .build()
                .expect("http client"),
        }
    }

    pub fn token(&self) -> &str {
        &self.token
    }

    pub fn ports(&self) -> Option<Ports> {
        *self.ports.borrow()
    }

    pub fn subscribe_ports(&self) -> watch::Receiver<Option<Ports>> {
        self.ports.subscribe()
    }

    pub fn stopping(&self) -> bool {
        self.stopping.load(Ordering::SeqCst)
    }

    fn held(&self) -> bool {
        *self.held.borrow()
    }

    /// Keeps the sidecar from running (true) or lets the supervisor start it again (false).
    /// Does not stop a running one: see `stop_running`.
    pub fn hold(&self, on: bool) {
        self.held.send_replace(on);
        self.update_tray(|m| match (on, m.locked) {
            (true, None) => m.locked = Some(Lock::UpdateRequired),
            (false, Some(Lock::UpdateRequired)) => m.locked = None,
            _ => {} // newer data stays locked either way
        });
    }

    fn child(&self) -> MutexGuard<'_, Option<CommandChild>> {
        self.child.lock().unwrap_or_else(|e| e.into_inner())
    }

    fn adopted(&self) -> MutexGuard<'_, Option<u32>> {
        self.adopted.lock().unwrap_or_else(|e| e.into_inner())
    }

    /// Mutates the tray model and schedules a re-render. `f` must not call tauri APIs.
    pub fn update_tray(&self, f: impl FnOnce(&mut TrayModel)) {
        {
            let mut m = self.tray.lock().unwrap_or_else(|e| e.into_inner());
            f(&mut m);
        }
        self.dirty.notify_one();
    }

    /// Takes the keyword alerts waiting to be posted.
    pub fn take_alerts(&self) -> Vec<crate::control::KeywordAlert> {
        std::mem::take(&mut self.tray.lock().unwrap_or_else(|e| e.into_inner()).alerts)
    }

    /// Takes the end-of-day summary waiting to be posted.
    pub fn take_daily(&self) -> Option<crate::control::DailyReport> {
        self.tray
            .lock()
            .unwrap_or_else(|e| e.into_inner())
            .daily
            .take()
    }

    /// Copy of the tray model; the lock is released before this returns.
    pub fn tray_snapshot(&self) -> TrayModel {
        self.tray.lock().unwrap_or_else(|e| e.into_inner()).clone()
    }

    fn set_ports(&self, p: Option<Ports>) {
        self.ports.send_replace(p);
        self.update_tray(|m| m.sidecar_ready = p.is_some());
    }
}

// ---------------------------------------------------------------------------
// token

/// 32 random bytes, base64url without padding (43 chars).
pub fn generate_token() -> String {
    let mut b = [0u8; 32];
    getrandom::fill(&mut b).expect("OS random source");
    base64::engine::general_purpose::URL_SAFE_NO_PAD.encode(b)
}

/// Reads the control token from the Keychain (service `app.pigeonhole.desktop`, account
/// `control-token`), creating it if missing. If the Keychain is unavailable an ephemeral
/// token is used for this run. The token value is never logged.
pub fn load_or_create_token() -> String {
    // Debug builds only: PIGEONHOLE_DEV_NO_KEYCHAIN=1 keeps tests off the login Keychain.
    if cfg!(debug_assertions) && std::env::var("PIGEONHOLE_DEV_NO_KEYCHAIN").as_deref() == Ok("1") {
        // PIGEONHOLE_DEV_CONTROL_TOKEN lets tests share a token with a manually started sidecar.
        if let Ok(t) = std::env::var("PIGEONHOLE_DEV_CONTROL_TOKEN") {
            if t.len() >= 32 {
                log::warn!("PIGEONHOLE_DEV_NO_KEYCHAIN=1: using PIGEONHOLE_DEV_CONTROL_TOKEN");
                return t;
            }
        }
        log::warn!("PIGEONHOLE_DEV_NO_KEYCHAIN=1: using an ephemeral control token");
        return generate_token();
    }
    let entry = match keyring::Entry::new(KEYCHAIN_SERVICE, KEYCHAIN_ACCOUNT) {
        Ok(e) => e,
        Err(e) => {
            log::error!("keychain unavailable ({e}); using an ephemeral control token");
            return generate_token();
        }
    };
    match entry.get_password() {
        Ok(t) if t.len() >= 32 => return t,
        Ok(_) => log::warn!("stored control token too short; regenerating"),
        Err(keyring::Error::NoEntry) => log::info!("no control token in keychain; creating one"),
        Err(e) => {
            log::error!("keychain read failed ({e}); using an ephemeral control token");
            return generate_token();
        }
    }
    let t = generate_token();
    if let Err(e) = entry.set_password(&t) {
        log::error!("keychain write failed ({e}); token is valid for this run only");
    }
    t
}

// ---------------------------------------------------------------------------
// ready line, runtime.json and backoff

#[derive(Deserialize)]
struct ReadyLine {
    ready: bool,
    mcp_port: u16,
    control_port: u16,
}

/// Parses `{"ready":true,"mcp_port":N,"control_port":M}`; anything else is None.
pub fn parse_ready(line: &str) -> Option<Ports> {
    let line = line.trim();
    if !line.starts_with('{') {
        return None;
    }
    let r: ReadyLine = serde_json::from_str(line).ok()?;
    if !r.ready || r.mcp_port == 0 || r.control_port == 0 {
        return None;
    }
    Some(Ports {
        mcp_port: r.mcp_port,
        control_port: r.control_port,
    })
}

#[derive(Deserialize)]
struct NewerDataLine {
    error: String,
    #[serde(default)]
    app_version: String,
}

/// Parses `{"ready":false,"error":"newer_data","app_version":"0.0.9"}`, printed instead of the
/// ready line before EXIT_NEWER_DATA. Returns the version that last used the data ("" if unknown).
pub fn parse_newer_data(line: &str) -> Option<String> {
    let l: NewerDataLine = serde_json::from_str(line.trim()).ok()?;
    (l.error == "newer_data").then_some(l.app_version)
}

#[derive(Deserialize)]
struct RuntimeFile {
    mcp_port: u16,
    control_port: u16,
    #[serde(default)]
    pid: u32,
}

/// Parses the sidecar's runtime.json into (ports, pid); None if incomplete.
pub fn parse_runtime(s: &str) -> Option<(Ports, u32)> {
    let r: RuntimeFile = serde_json::from_str(s).ok()?;
    if r.mcp_port == 0 || r.control_port == 0 || r.pid == 0 {
        return None;
    }
    Some((
        Ports {
            mcp_port: r.mcp_port,
            control_port: r.control_port,
        },
        r.pid,
    ))
}

/// The sidecar's data directory: $PIGEONHOLE_HOME, else the platform default (must match
/// sidecar/internal/paths): ~/Library/Application Support/Pigeonhole on macOS,
/// `%LOCALAPPDATA%\Pigeonhole` on Windows.
/// A relative $PIGEONHOLE_HOME is ignored (the sidecar rejects it too) and the default is used.
fn data_home() -> Option<PathBuf> {
    resolve_data_home(
        std::env::var_os("PIGEONHOLE_HOME"),
        std::env::var_os(DEFAULT_BASE_ENV),
    )
}

/// The environment variable the default data directory is under, and its path below it.
#[cfg(not(windows))]
const DEFAULT_BASE_ENV: &str = "HOME";
#[cfg(not(windows))]
const DEFAULT_SUBDIR: &str = "Library/Application Support/Pigeonhole";
#[cfg(windows)]
const DEFAULT_BASE_ENV: &str = "LOCALAPPDATA";
#[cfg(windows)]
const DEFAULT_SUBDIR: &str = "Pigeonhole";

fn resolve_data_home(
    env_home: Option<std::ffi::OsString>,
    base: Option<std::ffi::OsString>,
) -> Option<PathBuf> {
    if let Some(h) = env_home.filter(|h| !h.is_empty()) {
        let h = PathBuf::from(h);
        if h.is_absolute() {
            return Some(h);
        }
        log::warn!(
            "PIGEONHOLE_HOME must be an absolute path, got {:?}; using the default",
            h
        );
    }
    base.map(|h| PathBuf::from(h).join(DEFAULT_SUBDIR))
}

/// Ports from runtime.json `contents` if it still names `pid`.
fn runtime_ports_for(contents: Option<&str>, pid: u32) -> Option<Ports> {
    match contents.and_then(parse_runtime) {
        Some((ports, p)) if p == pid => Some(ports),
        _ => None,
    }
}

/// Re-checks, just before signalling, that `pid` is still the sidecar we adopted:
/// runtime.json still names it and its control API still accepts our token. Guards
/// against pid reuse and against a different instance having taken over the data dir.
/// Returns its ports if so.
fn adopted_still_ours(shared: &Shared, pid: u32) -> Option<Ports> {
    let contents = data_home().and_then(|h| std::fs::read_to_string(h.join("runtime.json")).ok());
    let Some(ports) = runtime_ports_for(contents.as_deref(), pid) else {
        log::warn!("adopted sidecar (pid {pid}) is no longer named in runtime.json");
        return None;
    };
    match tauri::async_runtime::block_on(crate::control::get_status(shared, ports)) {
        Ok(_) => Some(ports),
        Err(e) => {
            log::warn!("adopted sidecar (pid {pid}) no longer accepts our token: {e}");
            None
        }
    }
}

#[cfg(unix)]
fn pid_alive(pid: u32) -> bool {
    // SAFETY: signal 0 only checks for existence/permission.
    unsafe { libc::kill(pid as libc::pid_t, 0) == 0 }
}

#[cfg(windows)]
fn pid_alive(pid: u32) -> bool {
    use windows_sys::Win32::Foundation::{CloseHandle, STILL_ACTIVE};
    use windows_sys::Win32::System::Threading::{
        GetExitCodeProcess, OpenProcess, PROCESS_QUERY_LIMITED_INFORMATION,
    };
    // SAFETY: plain Win32 calls on a handle we open and close here.
    unsafe {
        let h = OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION, 0, pid);
        if h.is_null() {
            return false;
        }
        let mut code = 0u32;
        let ok = GetExitCodeProcess(h, &mut code) != 0;
        CloseHandle(h);
        ok && code == STILL_ACTIVE as u32
    }
}

/// Asks the sidecar `pid` to stop gracefully: SIGTERM on Unix; on Windows, which has no
/// SIGTERM, POST /api/shutdown with our control token (needs its ports).
#[cfg(unix)]
fn request_stop(_shared: &Shared, pid: u32, _ports: Option<Ports>) {
    // SAFETY: kill(2) on a pid the caller verified: our child (residual risk: the shell plugin
    // reaps the child on exit before run_child clears the slot, a window of microseconds), or
    // an adopted sidecar re-verified just now via runtime.json + our token.
    unsafe {
        libc::kill(pid as libc::pid_t, libc::SIGTERM);
    }
}

#[cfg(windows)]
fn request_stop(shared: &Shared, pid: u32, ports: Option<Ports>) {
    let Some(p) = ports else {
        log::warn!("sidecar (pid {pid}) has no control port yet; it will be terminated");
        return;
    };
    if let Err(e) = tauri::async_runtime::block_on(crate::control::request_shutdown(shared, p)) {
        log::warn!("shutdown request to the sidecar (pid {pid}) failed: {e}");
    }
}

/// Ends an adopted sidecar that did not stop in time.
#[cfg(unix)]
fn force_kill(pid: u32) {
    // SAFETY: plain kill(2); the pid was re-verified before the graceful stop.
    unsafe {
        libc::kill(pid as libc::pid_t, libc::SIGKILL);
    }
}

#[cfg(windows)]
fn force_kill(pid: u32) {
    use windows_sys::Win32::Foundation::CloseHandle;
    use windows_sys::Win32::System::Threading::{OpenProcess, TerminateProcess, PROCESS_TERMINATE};
    // SAFETY: plain Win32 calls on a handle we open and close here.
    unsafe {
        let h = OpenProcess(PROCESS_TERMINATE, 0, pid);
        if !h.is_null() {
            TerminateProcess(h, 1);
            CloseHandle(h);
        }
    }
}

/// Restart delays 2, 4, 8, … capped at 60 seconds.
#[derive(Debug, Clone)]
pub struct Backoff {
    next: u64,
    min: u64,
    max: u64,
}

impl Backoff {
    pub fn new(min: u64, max: u64) -> Self {
        Backoff {
            next: min,
            min,
            max,
        }
    }

    pub fn next_delay(&mut self) -> Duration {
        let d = self.next;
        self.next = (self.next * 2).min(self.max);
        Duration::from_secs(d)
    }

    pub fn reset(&mut self) {
        self.next = self.min;
    }
}

// ---------------------------------------------------------------------------
// supervisor

#[derive(Debug, PartialEq, Eq)]
enum Outcome {
    /// Exited, crashed, failed to spawn or never became ready.
    Exited,
    /// Exited with EXIT_ALREADY_RUNNING before becoming ready.
    AlreadyRunning,
    /// Exited with EXIT_NEWER_DATA; the version that last used the data ("" if unknown).
    NewerData(String),
}

/// Starts the supervisor task: spawn, wait for ready, restart on exit with backoff; on
/// "already running" adopt the other instance or wait for "Try again".
pub fn start(app: AppHandle, shared: std::sync::Arc<Shared>) {
    tauri::async_runtime::spawn(async move {
        let mut backoff = Backoff::new(2, 60);
        let mut held = shared.held.subscribe();
        loop {
            // A required update: wait until it is no longer required (or the app restarts).
            if shared.held() {
                log::warn!("the sidecar stays stopped until the required update is installed");
                let _ = held.wait_for(|h| !*h).await;
                backoff.reset();
            }
            if shared.stopping() {
                break;
            }
            let started = Instant::now();
            let outcome = match spawn_child(&app, &shared) {
                Ok(rx) => run_child(&app, &shared, rx).await,
                Err(e) => {
                    log::error!("sidecar spawn failed: {e}");
                    Outcome::Exited
                }
            };
            shared.set_ports(None);
            let _ = app.emit("sidecar-state", serde_json::json!({ "ready": false }));
            if shared.stopping() {
                break;
            }
            if shared.held() {
                continue;
            }
            if let Outcome::NewerData(version) = outcome {
                // Restarting cannot help; the owner has to update Pigeonhole.
                log::error!("the data belongs to a newer version ({version:?}); locked");
                shared.update_tray(|m| m.locked = Some(Lock::NewerData));
                crate::updater::newer_data(&app, Some(version));
                shared.retry.notified().await;
                shared.update_tray(|m| m.locked = None);
                crate::updater::newer_data(&app, None);
                backoff.reset();
                continue;
            }
            if outcome == Outcome::AlreadyRunning {
                if adopt(&shared).await {
                    let _ = app.emit("sidecar-state", serde_json::json!({ "ready": true }));
                    watch_adopted(&shared).await;
                    backoff.reset();
                    continue;
                }
                log::warn!("another sidecar holds the data directory; waiting for retry");
                shared.update_tray(|m| m.already_running = true);
                shared.retry.notified().await;
                shared.update_tray(|m| m.already_running = false);
                backoff.reset();
                continue;
            }
            if started.elapsed() >= HEALTHY_RESET {
                backoff.reset();
            }
            let d = backoff.next_delay();
            log::warn!("sidecar exited; restarting in {}s", d.as_secs());
            tokio::time::sleep(d).await;
        }
        log::info!("sidecar supervisor stopped");
    });
}

fn spawn_child(app: &AppHandle, shared: &Shared) -> Result<Receiver<CommandEvent>, String> {
    let cmd = app
        .shell()
        .sidecar("pigeonholed")
        .map_err(|e| e.to_string())?
        .args(SIDECAR_ARGS)
        .env(TOKEN_ENV, shared.token());
    let mut slot = shared.child();
    // Checked under the lock so shutdown() cannot miss a child spawned concurrently.
    if shared.stopping() {
        return Err("app is exiting".into());
    }
    if shared.held() {
        return Err("a required update is waiting".into());
    }
    let (rx, child) = cmd.spawn().map_err(|e| e.to_string())?;
    log::info!("sidecar started (pid {})", child.pid());
    *slot = Some(child);
    Ok(rx)
}

/// Pumps the child's events until it terminates. Kills it if no ready line arrives within
/// READY_TIMEOUT.
async fn run_child(app: &AppHandle, shared: &Shared, mut rx: Receiver<CommandEvent>) -> Outcome {
    let deadline = tokio::time::Instant::now() + READY_TIMEOUT;
    let mut ready = false;
    let mut outcome = Outcome::Exited;
    let mut newer = String::new();
    loop {
        let ev = if ready {
            rx.recv().await
        } else {
            match tokio::time::timeout_at(deadline, rx.recv()).await {
                Ok(ev) => ev,
                Err(_) => {
                    log::error!(
                        "sidecar sent no ready line within {}s; killing it",
                        READY_TIMEOUT.as_secs()
                    );
                    let child = shared.child().take();
                    if let Some(c) = child {
                        let _ = c.kill();
                    }
                    // Drain the remaining events (Terminated) so the reader threads finish.
                    while rx.recv().await.is_some() {}
                    return Outcome::Exited;
                }
            }
        };
        let Some(ev) = ev else { break };
        match ev {
            CommandEvent::Stdout(b) => {
                let line = String::from_utf8_lossy(&b);
                match parse_ready(&line) {
                    Some(p) if !ready => {
                        ready = true;
                        log::info!(
                            "sidecar ready: mcp_port={} control_port={}",
                            p.mcp_port,
                            p.control_port
                        );
                        shared.set_ports(Some(p));
                        let _ = app.emit("sidecar-state", serde_json::json!({ "ready": true }));
                    }
                    _ => {
                        if let Some(v) = parse_newer_data(&line) {
                            newer = v;
                        }
                        log::info!(target: "pigeonholed", "stdout: {}", line.trim_end());
                    }
                }
            }
            CommandEvent::Stderr(b) => {
                log::info!(target: "pigeonholed", "{}", String::from_utf8_lossy(&b).trim_end());
            }
            CommandEvent::Error(e) => log::error!("sidecar error: {e}"),
            CommandEvent::Terminated(t) => {
                log::warn!(
                    "sidecar terminated (code {:?}, signal {:?})",
                    t.code,
                    t.signal
                );
                if !ready && t.code == Some(EXIT_ALREADY_RUNNING) {
                    outcome = Outcome::AlreadyRunning;
                } else if !ready && t.code == Some(EXIT_NEWER_DATA) {
                    outcome = Outcome::NewerData(std::mem::take(&mut newer));
                }
                break;
            }
            _ => {}
        }
    }
    shared.child().take();
    outcome
}

/// Tries once to use an already-running sidecar: runtime.json names a live pid and its
/// control API accepts our token.
async fn adopt(shared: &Shared) -> bool {
    let Some(path) = data_home().map(|h| h.join("runtime.json")) else {
        return false;
    };
    let Some((ports, pid)) = std::fs::read_to_string(&path)
        .ok()
        .as_deref()
        .and_then(parse_runtime)
    else {
        log::warn!("adopt: no usable runtime.json");
        return false;
    };
    if !pid_alive(pid) {
        log::warn!("adopt: pid {pid} from runtime.json is not running");
        return false;
    }
    if let Err(e) = crate::control::get_status(shared, ports).await {
        log::warn!("adopt: running sidecar (pid {pid}) rejected us: {e}");
        return false;
    }
    {
        let mut a = shared.adopted();
        if shared.stopping() || shared.held() {
            return false;
        }
        *a = Some(pid);
    }
    log::info!(
        "adopted running sidecar (pid {pid}): mcp_port={} control_port={}",
        ports.mcp_port,
        ports.control_port
    );
    shared.set_ports(Some(ports));
    true
}

/// Returns when the adopted sidecar is gone or the app is exiting.
async fn watch_adopted(shared: &Shared) {
    loop {
        tokio::time::sleep(ADOPTED_POLL).await;
        if shared.stopping() {
            return;
        }
        let pid = *shared.adopted();
        match pid {
            Some(pid) if pid_alive(pid) => continue,
            _ => {
                log::warn!("adopted sidecar is gone");
                shared.adopted().take();
                shared.set_ports(None);
                return;
            }
        }
    }
}

/// Stops the supervisor and terminates the sidecar. Blocking; called from the main thread on
/// RunEvent::Exit. Async code must use `spawn_blocking`, like for `stop_running`.
pub fn shutdown(shared: &Shared) {
    {
        // Under the child lock, so spawn_child cannot miss it.
        let _slot = shared.child();
        shared.stopping.store(true, Ordering::SeqCst);
    }
    stop_running(shared);
}

/// Terminates the sidecar (spawned or adopted): SIGTERM (Windows: the control API's shutdown
/// request), wait up to 5 s, then SIGKILL (Windows: terminate). The supervisor starts it again
/// unless the app is exiting or `hold` is on.
///
/// Blocking, and it blocks on HTTP requests to the sidecar, which panics on an async worker
/// thread: from async code call it through `spawn_blocking`.
pub fn stop_running(shared: &Shared) {
    let pid = shared.child().as_ref().map(|c| c.pid());
    let adopted = {
        let a = shared.adopted();
        *a
    };
    if let Some(pid) = pid {
        log::info!("stopping sidecar (pid {pid})");
        request_stop(shared, pid, shared.ports());
        if wait_until(|| shared.child().is_none()) {
            log::info!("sidecar stopped");
            return;
        }
        let child = shared.child().take();
        if let Some(c) = child {
            log::warn!(
                "sidecar did not stop within {}s; killing it",
                STOP_GRACE.as_secs()
            );
            let _ = c.kill();
        }
    } else if let Some(pid) = adopted {
        let Some(ports) = adopted_still_ours(shared, pid) else {
            log::warn!("not signalling pid {pid}: ownership could not be re-verified");
            return;
        };
        log::info!("stopping adopted sidecar (pid {pid})");
        request_stop(shared, pid, Some(ports));
        if wait_until(|| !pid_alive(pid)) {
            log::info!("adopted sidecar stopped");
        } else {
            log::warn!(
                "adopted sidecar did not stop within {}s; killing it",
                STOP_GRACE.as_secs()
            );
            force_kill(pid);
        }
    }
}

fn wait_until(done: impl Fn() -> bool) -> bool {
    let until = Instant::now() + STOP_GRACE;
    while Instant::now() < until {
        if done() {
            return true;
        }
        std::thread::sleep(Duration::from_millis(50));
    }
    done()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[cfg(not(windows))]
    #[test]
    fn data_home_rejects_relative() {
        let user = Some(std::ffi::OsString::from("/Users/x"));
        let def = PathBuf::from("/Users/x/Library/Application Support/Pigeonhole");
        assert_eq!(
            resolve_data_home(Some("/tmp/ph".into()), user.clone()),
            Some(PathBuf::from("/tmp/ph"))
        );
        assert_eq!(
            resolve_data_home(Some("relative/dir".into()), user.clone()),
            Some(def.clone())
        );
        assert_eq!(
            resolve_data_home(Some("".into()), user.clone()),
            Some(def.clone())
        );
        assert_eq!(resolve_data_home(None, user), Some(def));
        assert_eq!(resolve_data_home(Some("rel".into()), None), None);
    }

    #[cfg(windows)]
    #[test]
    fn data_home_windows() {
        let local = Some(std::ffi::OsString::from(r"C:\Users\x\AppData\Local"));
        let def = PathBuf::from(r"C:\Users\x\AppData\Local\Pigeonhole");
        assert_eq!(
            resolve_data_home(Some(r"D:\ph".into()), local.clone()),
            Some(PathBuf::from(r"D:\ph"))
        );
        assert_eq!(
            resolve_data_home(Some("relative".into()), local.clone()),
            Some(def.clone())
        );
        assert_eq!(resolve_data_home(None, local), Some(def));
    }

    #[test]
    fn runtime_ports_require_same_pid() {
        let rt = r#"{"mcp_port":47821,"control_port":47822,"pid":4242}"#;
        assert!(runtime_ports_for(Some(rt), 4242).is_some());
        assert!(runtime_ports_for(Some(rt), 4243).is_none());
        assert!(runtime_ports_for(Some("not json"), 4242).is_none());
        assert!(runtime_ports_for(None, 4242).is_none());
    }

    #[test]
    fn backoff_sequence() {
        let mut b = Backoff::new(2, 60);
        let got: Vec<u64> = (0..8).map(|_| b.next_delay().as_secs()).collect();
        assert_eq!(got, vec![2, 4, 8, 16, 32, 60, 60, 60]);
        b.reset();
        assert_eq!(b.next_delay().as_secs(), 2);
    }

    #[test]
    fn ready_line() {
        assert_eq!(
            parse_ready("{\"ready\":true,\"mcp_port\":47821,\"control_port\":47822}\n"),
            Some(Ports {
                mcp_port: 47821,
                control_port: 47822
            })
        );
        assert_eq!(
            parse_ready("  {\"control_port\":2,\"mcp_port\":1,\"ready\":true}"),
            Some(Ports {
                mcp_port: 1,
                control_port: 2
            })
        );
        assert_eq!(
            parse_ready("{\"ready\":false,\"mcp_port\":1,\"control_port\":2}"),
            None
        );
        assert_eq!(
            parse_ready("{\"ready\":true,\"mcp_port\":0,\"control_port\":2}"),
            None
        );
        assert_eq!(parse_ready("{\"ready\":true}"), None);
        assert_eq!(parse_ready("{\"level\":\"info\",\"message\":\"hi\"}"), None);
        assert_eq!(parse_ready("ready"), None);
        assert_eq!(parse_ready(""), None);
    }

    #[test]
    fn newer_data_line() {
        let line = "{\"ready\":false,\"error\":\"newer_data\",\"app_version\":\"0.0.9\"}\n";
        assert_eq!(parse_newer_data(line).as_deref(), Some("0.0.9"));
        assert_eq!(parse_ready(line), None);
        assert_eq!(
            parse_newer_data("{\"error\":\"newer_data\"}").as_deref(),
            Some("")
        );
        assert_eq!(parse_newer_data("{\"error\":\"other\"}"), None);
        assert_eq!(
            parse_newer_data("{\"ready\":true,\"mcp_port\":1,\"control_port\":2}"),
            None
        );
        assert_eq!(parse_newer_data("text"), None);
    }

    #[test]
    fn hold_locks_and_releases() {
        let s = Shared::new(generate_token());
        assert!(!s.held());
        s.hold(true);
        assert!(s.held());
        assert_eq!(s.tray_snapshot().locked, Some(Lock::UpdateRequired));
        s.hold(false);
        assert!(!s.held());
        assert_eq!(s.tray_snapshot().locked, None);
        // Lifting a requirement does not unlock data that a newer version upgraded.
        s.update_tray(|m| m.locked = Some(Lock::NewerData));
        s.hold(true);
        s.hold(false);
        assert_eq!(s.tray_snapshot().locked, Some(Lock::NewerData));
    }

    #[test]
    fn runtime_file() {
        assert_eq!(
            parse_runtime(r#"{"mcp_port":47821,"control_port":47822,"pid":123,"version":"x"}"#),
            Some((
                Ports {
                    mcp_port: 47821,
                    control_port: 47822
                },
                123
            ))
        );
        assert_eq!(
            parse_runtime(r#"{"mcp_port":47821,"control_port":47822}"#),
            None
        );
        assert_eq!(parse_runtime("garbage"), None);
    }

    #[test]
    fn token_format() {
        let t = generate_token();
        assert_eq!(t.len(), 43);
        assert!(t
            .chars()
            .all(|c| c.is_ascii_alphanumeric() || c == '-' || c == '_'));
        assert_ne!(t, generate_token());
    }

    #[test]
    fn sidecar_args() {
        assert_eq!(
            SIDECAR_ARGS,
            [
                "serve",
                "--control-token-env",
                "PIGEONHOLE_CONTROL_TOKEN",
                "--exit-on-stdin-eof"
            ]
        );
    }

    #[test]
    fn snapshot_releases_lock() {
        let s = Shared::new(generate_token());
        s.update_tray(|m| m.monitors = 4);
        let snap = s.tray_snapshot();
        assert_eq!(snap.monitors, 4);
        // The guard is gone once tray_snapshot returns: building a menu from `snap` can't
        // hold the lock across a tauri call.
        assert!(s.tray.try_lock().is_ok());
        assert!(s.child.try_lock().is_ok());
    }
}
