//! Lifecycle of the `wagated serve` sidecar: control token (Keychain), spawn, ready line,
//! crash restart with exponential backoff, graceful stop on app exit.

use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Mutex, MutexGuard};
use std::time::{Duration, Instant};

use base64::Engine;
use serde::Deserialize;
use tauri::{AppHandle, Emitter};
use tauri_plugin_shell::process::{CommandChild, CommandEvent};
use tauri_plugin_shell::ShellExt;
use tokio::sync::{mpsc::Receiver, watch, Notify};

use crate::tray::TrayModel;

pub const KEYCHAIN_SERVICE: &str = "com.wagate.app";
pub const KEYCHAIN_ACCOUNT: &str = "control-token";
const TOKEN_ENV: &str = "WAGATE_CONTROL_TOKEN";
const READY_TIMEOUT: Duration = Duration::from_secs(20);
const HEALTHY_RESET: Duration = Duration::from_secs(5 * 60);
const STOP_GRACE: Duration = Duration::from_secs(5);

/// Ports announced by the sidecar's ready line.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct Ports {
    pub mcp_port: u16,
    pub control_port: u16,
}

/// State shared by the sidecar supervisor, the event stream, the tray and commands.
pub struct Shared {
    token: String,
    ports: watch::Sender<Option<Ports>>,
    child: Mutex<Option<CommandChild>>,
    stopping: AtomicBool,
    pub tray: Mutex<TrayModel>,
    /// Signals the tray renderer that the model changed.
    pub dirty: Notify,
    pub http: reqwest::Client,
}

impl Shared {
    pub fn new(token: String) -> Self {
        let (ports, _) = watch::channel(None);
        Shared {
            token,
            ports,
            child: Mutex::new(None),
            stopping: AtomicBool::new(false),
            tray: Mutex::new(TrayModel::default()),
            dirty: Notify::new(),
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

    fn child(&self) -> MutexGuard<'_, Option<CommandChild>> {
        self.child.lock().unwrap_or_else(|e| e.into_inner())
    }

    pub fn tray_model(&self) -> MutexGuard<'_, TrayModel> {
        self.tray.lock().unwrap_or_else(|e| e.into_inner())
    }

    fn set_ports(&self, p: Option<Ports>) {
        self.ports.send_replace(p);
        self.tray_model().sidecar_ready = p.is_some();
        self.dirty.notify_one();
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

/// Reads the control token from the Keychain (service `com.wagate.app`, account
/// `control-token`), creating it if missing. If the Keychain is unavailable an ephemeral
/// token is used for this run. The token value is never logged.
pub fn load_or_create_token() -> String {
    // Debug builds only: WAGATE_DEV_NO_KEYCHAIN=1 keeps tests off the login Keychain.
    if cfg!(debug_assertions) && std::env::var("WAGATE_DEV_NO_KEYCHAIN").as_deref() == Ok("1") {
        log::warn!("WAGATE_DEV_NO_KEYCHAIN=1: using an ephemeral control token");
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
// ready line and backoff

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

/// Restart delays 2, 4, 8, … capped at 60 seconds.
#[derive(Debug, Clone)]
pub struct Backoff {
    next: u64,
    min: u64,
    max: u64,
}

impl Backoff {
    pub fn new(min: u64, max: u64) -> Self {
        Backoff { next: min, min, max }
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

/// Starts the supervisor task: spawn, wait for ready, restart on exit with backoff.
pub fn start(app: AppHandle, shared: std::sync::Arc<Shared>) {
    tauri::async_runtime::spawn(async move {
        let mut backoff = Backoff::new(2, 60);
        loop {
            if shared.stopping() {
                break;
            }
            let started = Instant::now();
            match spawn_child(&app, &shared) {
                Ok(rx) => run_child(&app, &shared, rx).await,
                Err(e) => log::error!("sidecar spawn failed: {e}"),
            }
            shared.set_ports(None);
            let _ = app.emit("sidecar-state", serde_json::json!({ "ready": false }));
            if shared.stopping() {
                break;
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
        .sidecar("wagated")
        .map_err(|e| e.to_string())?
        .args(["serve", "--control-token-env", TOKEN_ENV])
        .env(TOKEN_ENV, shared.token());
    let mut slot = shared.child();
    // Checked under the lock so shutdown() cannot miss a child spawned concurrently.
    if shared.stopping() {
        return Err("app is exiting".into());
    }
    let (rx, child) = cmd.spawn().map_err(|e| e.to_string())?;
    log::info!("sidecar started (pid {})", child.pid());
    *slot = Some(child);
    Ok(rx)
}

/// Pumps the child's events until it terminates. Kills it if no ready line arrives within
/// READY_TIMEOUT.
async fn run_child(app: &AppHandle, shared: &Shared, mut rx: Receiver<CommandEvent>) {
    let deadline = tokio::time::Instant::now() + READY_TIMEOUT;
    let mut ready = false;
    loop {
        let ev = if ready {
            rx.recv().await
        } else {
            match tokio::time::timeout_at(deadline, rx.recv()).await {
                Ok(ev) => ev,
                Err(_) => {
                    log::error!("sidecar sent no ready line within {}s; killing it", READY_TIMEOUT.as_secs());
                    if let Some(c) = shared.child().take() {
                        let _ = c.kill();
                    }
                    // Drain the remaining events (Terminated) so the reader threads finish.
                    while rx.recv().await.is_some() {}
                    return;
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
                        log::info!("sidecar ready: mcp_port={} control_port={}", p.mcp_port, p.control_port);
                        shared.set_ports(Some(p));
                        let _ = app.emit("sidecar-state", serde_json::json!({ "ready": true }));
                    }
                    _ => log::info!(target: "wagated", "stdout: {}", line.trim_end()),
                }
            }
            CommandEvent::Stderr(b) => {
                log::info!(target: "wagated", "{}", String::from_utf8_lossy(&b).trim_end());
            }
            CommandEvent::Error(e) => log::error!("sidecar error: {e}"),
            CommandEvent::Terminated(t) => {
                log::warn!("sidecar terminated (code {:?}, signal {:?})", t.code, t.signal);
                break;
            }
            _ => {}
        }
    }
    shared.child().take();
}

/// Stops the supervisor and terminates the child: SIGTERM, wait up to 5 s, then SIGKILL.
/// Blocking; called from the main thread on RunEvent::Exit.
pub fn shutdown(shared: &Shared) {
    let pid = {
        let slot = shared.child();
        shared.stopping.store(true, Ordering::SeqCst);
        match slot.as_ref() {
            Some(c) => c.pid(),
            None => return,
        }
    };
    log::info!("stopping sidecar (pid {pid})");
    // SAFETY: plain kill(2) on our own child's pid; it is not reaped while it is in the slot.
    unsafe {
        libc::kill(pid as libc::pid_t, libc::SIGTERM);
    }
    let until = Instant::now() + STOP_GRACE;
    while Instant::now() < until {
        if shared.child().is_none() {
            log::info!("sidecar stopped");
            return;
        }
        std::thread::sleep(Duration::from_millis(50));
    }
    if let Some(c) = shared.child().take() {
        log::warn!("sidecar did not stop within {}s; killing it", STOP_GRACE.as_secs());
        let _ = c.kill();
    }
}

#[cfg(test)]
mod tests {
    use super::*;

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
            Some(Ports { mcp_port: 47821, control_port: 47822 })
        );
        assert_eq!(parse_ready("  {\"control_port\":2,\"mcp_port\":1,\"ready\":true}"), Some(Ports { mcp_port: 1, control_port: 2 }));
        assert_eq!(parse_ready("{\"ready\":false,\"mcp_port\":1,\"control_port\":2}"), None);
        assert_eq!(parse_ready("{\"ready\":true,\"mcp_port\":0,\"control_port\":2}"), None);
        assert_eq!(parse_ready("{\"ready\":true}"), None);
        assert_eq!(parse_ready("{\"level\":\"info\",\"message\":\"hi\"}"), None);
        assert_eq!(parse_ready("ready"), None);
        assert_eq!(parse_ready(""), None);
    }

    #[test]
    fn token_format() {
        let t = generate_token();
        assert_eq!(t.len(), 43);
        assert!(t.chars().all(|c| c.is_ascii_alphanumeric() || c == '-' || c == '_'));
        assert_ne!(t, generate_token());
    }
}
