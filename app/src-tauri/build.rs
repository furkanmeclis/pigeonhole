fn main() {
    // Declaring the app's commands makes them subject to capabilities: a window may invoke
    // only the commands its capability file allows (default.json: "main", tray.json: "tray").
    tauri_build::try_build(tauri_build::Attributes::new().app_manifest(
        tauri_build::AppManifest::new().commands(&[
            "control_info",
            "shell_state",
            "retry_sidecar",
            "open_main",
            "hide_tray",
            "quit_app",
            "autostart_state",
            "autostart_set",
            "save_export",
            "notification_permission",
            "update_state",
            "update_check",
            "update_install",
        ]),
    ))
    .expect("failed to run tauri-build");
}
