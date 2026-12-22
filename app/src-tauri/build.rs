fn main() {
    // Declaring the app's commands makes them subject to capabilities: only windows granted
    // `allow-control-info` (capabilities/default.json: "main") may invoke control_info.
    tauri_build::try_build(
        tauri_build::Attributes::new()
            .app_manifest(tauri_build::AppManifest::new().commands(&["control_info"])),
    )
    .expect("failed to run tauri-build");
}
