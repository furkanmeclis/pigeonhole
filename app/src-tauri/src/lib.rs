//! Pigeonhole menu-bar shell. All gateway logic lives in the Go sidecar `pigeonholed`; this crate
//! manages its lifecycle (sidecar.rs), the tray icon and menu (tray.rs), the control API
//! client and event stream (control.rs) and the main window.

mod control;
mod i18n;
mod sidecar;
mod tray;

use std::sync::Arc;

use serde::Serialize;
use tauri::{Manager, RunEvent, WindowEvent};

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

/// `pigeonholed` sits next to the app binary (Contents/MacOS in the bundle).
fn bridge_path() -> String {
    std::env::current_exe()
        .ok()
        .and_then(|p| p.parent().map(|d| d.join("pigeonholed")))
        .map(|p| p.to_string_lossy().into_owned())
        .unwrap_or_else(|| "/Applications/Pigeonhole.app/Contents/MacOS/pigeonholed".into())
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

/// Shows, unminimizes and focuses the main window (and activates the app on macOS, which
/// runs as an accessory app without a Dock icon).
pub(crate) fn show_main_window(app: &tauri::AppHandle) {
    #[cfg(target_os = "macos")]
    let _ = app.show();
    if let Some(w) = app.get_webview_window("main") {
        let _ = w.show();
        let _ = w.unminimize();
        let _ = w.set_focus();
    }
}

/// SIGTERM / SIGINT (e.g. `kill`, Ctrl-C in `tauri dev`) exit through the normal path so
/// RunEvent::Exit stops the sidecar instead of orphaning it.
fn exit_on_signal(app: tauri::AppHandle) {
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
    let app = tauri::Builder::default()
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
        .plugin(tauri_plugin_autostart::init(
            tauri_plugin_autostart::MacosLauncher::LaunchAgent,
            None,
        ))
        .plugin(tauri_plugin_updater::Builder::new().build())
        .plugin(tauri_plugin_clipboard_manager::init())
        .invoke_handler(tauri::generate_handler![control_info])
        .setup(|app| {
            #[cfg(target_os = "macos")]
            app.set_activation_policy(tauri::ActivationPolicy::Accessory);

            let token = sidecar::load_or_create_token();
            let shared = Arc::new(Shared::new(token));
            app.manage(shared.clone());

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
            Ok(())
        })
        .on_window_event(|window, event| {
            // Closing the window only hides it; the app keeps running in the menu bar.
            if let WindowEvent::CloseRequested { api, .. } = event {
                api.prevent_close();
                let _ = window.hide();
            }
        })
        .build(tauri::generate_context!())
        .expect("error while building Pigeonhole");

    app.run(|app, event| {
        if let RunEvent::Exit = event {
            if let Some(shared) = app.try_state::<Arc<Shared>>() {
                sidecar::shutdown(&shared);
            }
        }
    });
}

#[cfg(test)]
mod tests {
    use super::allowed_navigation;

    #[test]
    fn navigation_allowlist() {
        let ok = |u: &str| allowed_navigation(&tauri::Url::parse(u).unwrap());
        assert!(ok("tauri://localhost/index.html"));
        assert!(ok("http://tauri.localhost/"));
        assert_eq!(ok("http://localhost:1420/"), cfg!(debug_assertions));
        assert!(!ok("https://example.com/"));
        assert!(!ok("http://127.0.0.1:47822/api/status"));
        assert!(!ok("http://localhost:1421/"));
        assert!(!ok("file:///etc/passwd"));
        assert!(!ok("tauri://evil.com/"));
    }
}
