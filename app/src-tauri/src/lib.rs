//! Pigeonhole menu-bar shell. All gateway logic lives in the Go sidecar `pigeonholed`; this crate
//! manages its lifecycle (sidecar.rs), the tray icon and menu (tray.rs), the menu-bar popover
//! panel (popover.rs), the control API client and event stream (control.rs) and the main window
//! (title-bar double-click: titlebar.rs).

mod autostart;
mod control;
mod export;
mod i18n;
mod notify;
// macOS only (AppKit): the popover as a non-activating NSPanel.
#[cfg(target_os = "macos")]
mod panel;
mod policy;
mod popover;
mod sidecar;
// macOS only (AppKit); its pure logic is unit-tested everywhere.
#[cfg(any(target_os = "macos", test))]
mod titlebar;
mod tray;
mod updater;

use std::sync::Arc;

use serde::Serialize;
use tauri::{Emitter, Manager, RunEvent, WindowEvent};

use crate::sidecar::Shared;

/// What the webview needs to call the control API directly, plus what the agent connection
/// snippets show (MCP port, path of the stdio bridge binary).
#[derive(Serialize)]
struct ControlInfo {
    port: u16,
    token: String,
    mcp_port: u16,
    bridge_path: String,
}

/// `pigeonholed` sits next to the app binary (Contents/MacOS in the macOS bundle, the
/// install directory on Windows).
fn bridge_path() -> String {
    const NAME: &str = if cfg!(windows) {
        "pigeonholed.exe"
    } else {
        "pigeonholed"
    };
    std::env::current_exe()
        .ok()
        .and_then(|p| p.parent().map(|d| d.join(NAME)))
        .map(|p| p.to_string_lossy().into_owned())
        .unwrap_or_else(|| {
            if cfg!(windows) {
                r"%LOCALAPPDATA%\Pigeonhole\pigeonholed.exe".into()
            } else {
                "/Applications/Pigeonhole.app/Contents/MacOS/pigeonholed".into()
            }
        })
}

/// Returns the control API port and token once the sidecar is ready.
#[tauri::command]
fn control_info(shared: tauri::State<'_, Arc<Shared>>) -> Result<ControlInfo, String> {
    match shared.ports() {
        Some(p) => Ok(ControlInfo {
            port: p.control_port,
            token: shared.token().to_string(),
            mcp_port: p.mcp_port,
            bridge_path: bridge_path(),
        }),
        None => Err("sidecar not ready".into()),
    }
}

/// What the popover shows before the control API is reachable.
#[derive(Serialize)]
struct ShellState {
    /// The sidecar is up and `control_info` will succeed.
    ready: bool,
    /// Another Pigeonhole instance holds the data directory; `retry_sidecar` tries again.
    already_running: bool,
    /// Why the app is locked, if it is; `update_state` has the details.
    locked: Option<sidecar::Lock>,
}

#[tauri::command]
fn shell_state(shared: tauri::State<'_, Arc<Shared>>) -> ShellState {
    let m = shared.tray_snapshot();
    ShellState {
        ready: shared.ports().is_some(),
        already_running: m.already_running,
        locked: m.locked,
    }
}

#[tauri::command]
fn retry_sidecar(shared: tauri::State<'_, Arc<Shared>>) {
    shared.retry.notify_one();
}

/// Main window pages the popover may open (App.tsx `Page`).
const PAGES: [&str; 7] = [
    "connection",
    "projects",
    "agents",
    "audit",
    "monitors",
    "settings",
    "updates",
];

/// Closes the popover and shows the main window, optionally on `page`.
#[tauri::command]
fn open_main(app: tauri::AppHandle, page: Option<String>) {
    popover::hide(&app);
    show_main_window(&app);
    if let Some(p) = page.filter(|p| PAGES.contains(&p.as_str())) {
        let _ = app.emit_to("main", "navigate", p);
    }
}

#[tauri::command]
fn hide_tray(app: tauri::AppHandle) {
    popover::hide(&app);
}

#[tauri::command]
fn quit_app(app: tauri::AppHandle) {
    app.exit(0);
}

/// Shows, unminimizes and focuses the main window. On macOS the app runs as an accessory app
/// (menu bar only); while the main window is open it also gets a Dock icon and a Cmd-Tab entry,
/// which go away again when the window is closed (see `hide_main_window`).
pub(crate) fn show_main_window(app: &tauri::AppHandle) {
    #[cfg(target_os = "macos")]
    {
        let _ = app.set_activation_policy(tauri::ActivationPolicy::Regular);
        let _ = app.show();
    }
    if let Some(w) = app.get_webview_window("main") {
        let _ = w.show();
        let _ = w.unminimize();
        let _ = w.set_focus();
    }
}

/// SIGTERM / SIGINT (e.g. `kill`, Ctrl-C in `tauri dev`; on Windows Ctrl-C in the dev console)
/// exit through the normal path so RunEvent::Exit stops the sidecar instead of orphaning it.
fn exit_on_signal(app: tauri::AppHandle) {
    #[cfg(windows)]
    tauri::async_runtime::spawn(async move {
        if tokio::signal::ctrl_c().await.is_ok() {
            log::info!("Ctrl-C received; exiting");
            app.exit(0);
        }
    });
    #[cfg(unix)]
    tauri::async_runtime::spawn(async move {
        use tokio::signal::unix::{signal, SignalKind};
        let (Ok(mut term), Ok(mut int)) = (
            signal(SignalKind::terminate()),
            signal(SignalKind::interrupt()),
        ) else {
            log::error!("cannot install signal handlers");
            return;
        };
        tokio::select! {
            _ = term.recv() => log::info!("SIGTERM received; exiting"),
            _ = int.recv() => log::info!("SIGINT received; exiting"),
        }
        app.exit(0);
    });
}

/// Webviews may only show the app's own bundled UI (or the Vite dev server in debug
/// builds); anything else is blocked.
fn allowed_navigation(url: &tauri::Url) -> bool {
    let dev = cfg!(debug_assertions);
    matches!(
        (url.scheme(), url.host_str(), url.port()),
        ("tauri", Some("localhost"), None) | ("http" | "https", Some("tauri.localhost"), None)
    ) || (dev
        && url.scheme() == "http"
        && url.host_str() == Some("localhost")
        && url.port() == Some(1420))
}

fn navigation_guard<R: tauri::Runtime>() -> tauri::plugin::TauriPlugin<R> {
    tauri::plugin::Builder::new("navigation-guard")
        .on_navigation(|_, url| {
            let ok = allowed_navigation(url);
            if !ok {
                log::warn!(
                    "blocked navigation to {}",
                    url.origin().ascii_serialization()
                );
            }
            ok
        })
        .build()
}

#[cfg_attr(mobile, tauri::mobile_entry_point)]
pub fn run() {
    let builder = tauri::Builder::default();
    // macOS registers a login item instead (autostart.rs).
    #[cfg(not(target_os = "macos"))]
    let builder = builder.plugin(tauri_plugin_autostart::Builder::new().build());
    let app = builder
        .plugin(
            tauri_plugin_log::Builder::new()
                .level(log::LevelFilter::Info)
                .targets([
                    tauri_plugin_log::Target::new(tauri_plugin_log::TargetKind::Stdout),
                    tauri_plugin_log::Target::new(tauri_plugin_log::TargetKind::LogDir {
                        file_name: None,
                    }),
                ])
                .build(),
        )
        .plugin(navigation_guard())
        .plugin(tauri_plugin_shell::init())
        .plugin(tauri_plugin_updater::Builder::new().build())
        .plugin(tauri_plugin_clipboard_manager::init())
        .plugin(tauri_plugin_dialog::init())
        // Opens https://brew.sh and the whisper.cpp releases page only (capability scope); no
        // link-click interception.
        .plugin(
            tauri_plugin_opener::Builder::new()
                .open_js_links_on_click(false)
                .build(),
        )
        .plugin(tauri_plugin_notification::init())
        .invoke_handler(tauri::generate_handler![
            control_info,
            shell_state,
            retry_sidecar,
            open_main,
            hide_tray,
            quit_app,
            autostart::autostart_state,
            autostart::autostart_set,
            export::save_export,
            notify::notification_permission,
            updater::update_state,
            updater::update_check,
            updater::update_install
        ])
        .setup(|app| {
            #[cfg(target_os = "macos")]
            app.set_activation_policy(tauri::ActivationPolicy::Accessory);

            // Off the main thread: it talks to the system's login item service.
            #[cfg(target_os = "macos")]
            {
                let h = app.handle().clone();
                tauri::async_runtime::spawn_blocking(move || autostart::migrate(&h));
            }

            let token = sidecar::load_or_create_token();
            let shared = Arc::new(Shared::new(token));
            app.manage(shared.clone());
            // Before the sidecar starts: a remembered required update keeps it stopped.
            updater::init(app.handle(), &shared);

            // Title-bar double-click zooms and restores like a native window (titlebar.rs).
            #[cfg(target_os = "macos")]
            if let Some(w) = app.get_webview_window("main") {
                match w.ns_window() {
                    Ok(p) => titlebar::install(p),
                    Err(e) => log::warn!("titlebar: no NSWindow: {e}"),
                }
            }

            // The popover is a menu-bar panel that also shows over full-screen apps (panel.rs).
            #[cfg(target_os = "macos")]
            if let Some(w) = app.get_webview_window(popover::LABEL) {
                match w.ns_window() {
                    Ok(p) => panel::install(p),
                    Err(e) => log::warn!("panel: no NSWindow: {e}"),
                }
            }

            // A click on a connection-request notification opens the panel, where the owner
            // approves or denies (tray.rs posts them). Notifications carry no other action.
            {
                use tauri_plugin_notification::NotificationExt;
                let h = app.handle().clone();
                let _ = app.notification().on_action(move |_| {
                    let h2 = h.clone();
                    let _ = h.run_on_main_thread(move || popover::show(&h2));
                });
            }
            tray::init(app.handle(), shared.clone())?;
            sidecar::start(app.handle().clone(), shared.clone());
            control::start_events(shared);
            exit_on_signal(app.handle().clone());
            // Debug builds only: PIGEONHOLE_DEV_SHOW_WINDOW=1 opens the window at start
            // (it is hidden by default and opened from the tray).
            if cfg!(debug_assertions)
                && std::env::var("PIGEONHOLE_DEV_SHOW_WINDOW").as_deref() == Ok("1")
            {
                show_main_window(app.handle());
            }
            // Debug builds only: PIGEONHOLE_DEV_SHOW_TRAY=1 opens the popover at start, at the
            // top right of the screen (an accessory app's icon is hard to click from
            // automation); =pin also keeps it open when it loses focus (screenshots).
            if cfg!(debug_assertions)
                && matches!(
                    std::env::var("PIGEONHOLE_DEV_SHOW_TRAY").as_deref(),
                    Ok("1" | "pin")
                )
            {
                popover::toggle(app.handle(), None);
            }
            Ok(())
        })
        .on_window_event(|window, event| match event {
            // Closing the window only hides it; the app keeps running in the menu bar.
            WindowEvent::CloseRequested { api, .. } => {
                api.prevent_close();
                let _ = window.hide();
                // Back to menu bar only: the Dock icon is there only while the window is open.
                #[cfg(target_os = "macos")]
                if window.label() == "main" {
                    let _ = window
                        .app_handle()
                        .set_activation_policy(tauri::ActivationPolicy::Accessory);
                }
            }
            // The popover behaves like a menu: clicking anywhere else closes it.
            WindowEvent::Focused(false)
                if window.label() == popover::LABEL && !popover::pinned() =>
            {
                popover::blurred(window.app_handle());
            }
            _ => {}
        })
        .build(tauri::generate_context!())
        .expect("error while building Pigeonhole");

    app.run(|app, event| match event {
        RunEvent::Exit => {
            if let Some(shared) = app.try_state::<Arc<Shared>>() {
                sidecar::shutdown(&shared);
            }
        }
        // Clicking the Dock icon (shown while the window is open, or kept in the Dock by the
        // user) brings the main window back.
        #[cfg(target_os = "macos")]
        RunEvent::Reopen { .. } => show_main_window(app),
        _ => {}
    });
}

#[cfg(test)]
mod tests {
    use super::allowed_navigation;

    #[test]
    fn navigation_allowlist() {
        let ok = |u: &str| allowed_navigation(&tauri::Url::parse(u).unwrap());
        assert!(ok("tauri://localhost/index.html"));
        assert!(ok("tauri://localhost/tray.html"));
        assert!(ok("http://tauri.localhost/"));
        assert_eq!(ok("http://localhost:1420/"), cfg!(debug_assertions));
        assert!(!ok("https://example.com/"));
        assert!(!ok("http://127.0.0.1:47822/api/status"));
        assert!(!ok("http://localhost:1421/"));
        assert!(!ok("file:///etc/passwd"));
        assert!(!ok("tauri://evil.com/"));
    }
}
