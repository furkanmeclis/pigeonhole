/// PIGEONHOLE_SCHEMA_VERSION: the number of the newest sidecar migration, so the shell can tell
/// that an update would change the database (policy.rs).
fn schema_version() {
    let dir = "../../sidecar/internal/store/migrations";
    println!("cargo:rerun-if-changed={dir}");
    let newest = std::fs::read_dir(dir)
        .expect("sidecar migrations")
        .filter_map(|e| e.ok()?.file_name().into_string().ok())
        .filter(|n| n.ends_with(".sql"))
        .filter_map(|n| n.split('_').next()?.parse::<u32>().ok())
        .max()
        .expect("at least one migration");
    println!("cargo:rustc-env=PIGEONHOLE_SCHEMA_VERSION={newest}");
}

fn main() {
    schema_version();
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
