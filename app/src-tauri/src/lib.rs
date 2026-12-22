//! WA Gate menu-bar shell. All gateway logic lives in the Go sidecar `wagated`; this crate
//! manages its lifecycle (sidecar.rs), the tray icon and menu (tray.rs), the control API
//! client and event stream (control.rs) and the main window.

mod control;
mod sidecar;
mod tray;

use std::sync::Arc;

use serde::Serialize;
use tauri::{Manager, RunEvent, WindowEvent};

use crate::sidecar::Shared;

/// What the webview needs to call the control API directly.
#[derive(Serialize)]
struct ControlInfo {
    port: u16,
    token: String,
}

/// Returns the control API port and token once the sidecar is ready.
#[tauri::command]
fn control_info(shared: tauri::State<'_, Arc<Shared>>) -> Result<ControlInfo, String> {
    match shared.ports() {
        Some(p) => Ok(ControlInfo {
            port: p.control_port,
            token: shared.token().to_string(),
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
        let (Ok(mut term), Ok(mut int)) = (signal(SignalKind::terminate()), signal(SignalKind::interrupt())) else {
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

#[cfg_attr(mobile, tauri::mobile_entry_point)]
pub fn run() {
    // reqwest is built with `rustls-no-provider`. Our own requests are plain HTTP to
    // loopback; install ring (what tauri-plugin-updater uses) so HTTPS clients can build.
    #[allow(deprecated)]
    let _ = rustls::crypto::ring::default_provider().install_default();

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
        .expect("error while building WA Gate");

    app.run(|app, event| {
        if let RunEvent::Exit = event {
            if let Some(shared) = app.try_state::<Arc<Shared>>() {
                sidecar::shutdown(&shared);
            }
        }
    });
}
