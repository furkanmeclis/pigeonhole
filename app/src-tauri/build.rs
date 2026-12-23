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
            "save_export",
            "notification_permission",
        ]),
    ))
    .expect("failed to run tauri-build");
}
