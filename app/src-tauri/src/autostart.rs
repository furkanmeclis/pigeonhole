//! Open at login (Settings → Startup).
//!
//! macOS: the app registers itself as a login item (`SMAppService.mainApp`, macOS 13+), so the
//! system notice and System Settings → General → Login Items & Extensions show "Pigeonhole" with
//! its icon. Up to 0.0.1 the app wrote a launch agent, `~/Library/LaunchAgents/Pigeonhole.plist`.
//! macOS cannot tie a bare launch agent to an app and listed it under the name in the signing
//! certificate. `migrate` moves such an entry over at start.
//!
//! Other systems use tauri-plugin-autostart (the `Run` registry key on Windows).

use serde::Serialize;

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize)]
#[serde(rename_all = "lowercase")]
pub enum Autostart {
    On,
    Off,
    /// macOS: registered, but turned off in System Settings; only the owner can allow it there.
    #[cfg_attr(not(target_os = "macos"), allow(dead_code))]
    Blocked,
}

/// Whether the app opens at login.
#[tauri::command(async)]
pub fn autostart_state(app: tauri::AppHandle) -> Result<Autostart, String> {
    imp::state(&app)
}

/// Turns open at login on or off and returns the state the system reports afterwards. When macOS
/// needs the owner's approval, this also opens System Settings at Login Items.
#[tauri::command(async)]
pub fn autostart_set(app: tauri::AppHandle, on: bool) -> Result<Autostart, String> {
    imp::set(&app, on).inspect_err(|e| log::warn!("autostart: {e}"))
}

#[cfg(target_os = "macos")]
pub use imp::migrate;

#[cfg(target_os = "macos")]
mod imp {
    use std::io::ErrorKind;
    use std::path::{Path, PathBuf};

    use objc2_foundation::{NSString, NSURL};
    use objc2_service_management::{SMAppService, SMAppServiceStatus as Status};
    use tauri::Manager;

    use super::{plan, runs, Autostart, Plan};

    /// The launch agent of versions up to 0.0.1.
    fn legacy_plist(app: &tauri::AppHandle) -> Result<PathBuf, String> {
        let home = app.path().home_dir().map_err(|e| e.to_string())?;
        Ok(home.join("Library/LaunchAgents/Pigeonhole.plist"))
    }

    fn remove(plist: &Path) -> Result<(), String> {
        match std::fs::remove_file(plist) {
            Err(e) if e.kind() != ErrorKind::NotFound => {
                Err(format!("cannot remove {}: {e}", plist.display()))
            }
            _ => Ok(()),
        }
    }

    fn status() -> Status {
        // SAFETY: plain Objective-C calls without preconditions (macOS 13+, the minimum system).
        unsafe { SMAppService::mainAppService().status() }
    }

    /// Whether the owner turned the old launch agent off in System Settings.
    fn legacy_blocked(plist: &Path) -> bool {
        let url = NSURL::fileURLWithPath(&NSString::from_str(&plist.to_string_lossy()));
        // SAFETY: a valid file URL; no other preconditions.
        unsafe { SMAppService::statusForLegacyURL(&url) == Status::RequiresApproval }
    }

    /// Registers the app. `Ok(Blocked)` when the system wants the owner's approval, which it may
    /// report as an error or only in the status.
    fn register() -> Result<Autostart, String> {
        // SAFETY: as in `status`.
        let result = unsafe { SMAppService::mainAppService().registerAndReturnError() };
        match (status(), result) {
            (Status::Enabled, _) => Ok(Autostart::On),
            (Status::RequiresApproval, _) => Ok(Autostart::Blocked),
            (_, Err(e)) => Err(format!("cannot register the login item: {e}")),
            (s, Ok(())) => Err(format!("login item not enabled (status {})", s.0)),
        }
    }

    pub fn state(app: &tauri::AppHandle) -> Result<Autostart, String> {
        match status() {
            Status::Enabled => Ok(Autostart::On),
            Status::RequiresApproval => Ok(Autostart::Blocked),
            // An old launch agent that could not be moved over still opens the app.
            _ => {
                let plist = legacy_plist(app)?;
                Ok(if plist.exists() && !legacy_blocked(&plist) {
                    Autostart::On
                } else {
                    Autostart::Off
                })
            }
        }
    }

    pub fn set(app: &tauri::AppHandle, on: bool) -> Result<Autostart, String> {
        let plist = legacy_plist(app)?;
        if on {
            let state = register()?;
            remove(&plist)?;
            if state == Autostart::Blocked {
                // SAFETY: as in `status`.
                unsafe { SMAppService::openSystemSettingsLoginItems() };
            }
            return Ok(state);
        }
        remove(&plist)?;
        // Unregistering an app that is not registered is an error.
        if matches!(status(), Status::Enabled | Status::RequiresApproval) {
            // SAFETY: as in `status`.
            unsafe { SMAppService::mainAppService().unregisterAndReturnError() }
                .map_err(|e| format!("cannot unregister the login item: {e}"))?;
        }
        state(app)
    }

    /// Replaces the launch agent of an older version with the login item, keeping the owner's
    /// choice. The agent is removed only once the login item is registered, so a failure leaves
    /// open at login working as before.
    pub fn migrate(app: &tauri::AppHandle) {
        let result = legacy_plist(app).and_then(|plist| {
            let (Ok(xml), Ok(exe)) = (
                std::fs::read_to_string(&plist),
                std::env::current_exe().and_then(|p| p.canonicalize()),
            ) else {
                return Ok(());
            };
            match plan(runs(&xml, &exe), legacy_blocked(&plist)) {
                Plan::Leave => return Ok(()),
                Plan::Remove => {}
                Plan::Replace => {
                    register()?;
                }
            }
            remove(&plist)?;
            log::info!("autostart: replaced the old launch agent");
            Ok(())
        });
        if let Err(e) = result {
            log::warn!("autostart: old launch agent kept: {e}");
        }
    }
}

#[cfg(not(target_os = "macos"))]
mod imp {
    use tauri_plugin_autostart::ManagerExt;

    use super::Autostart;

    pub fn state(app: &tauri::AppHandle) -> Result<Autostart, String> {
        match app.autolaunch().is_enabled() {
            Ok(true) => Ok(Autostart::On),
            Ok(false) => Ok(Autostart::Off),
            Err(e) => Err(e.to_string()),
        }
    }

    pub fn set(app: &tauri::AppHandle, on: bool) -> Result<Autostart, String> {
        let manager = app.autolaunch();
        if on {
            manager.enable()
        } else {
            manager.disable()
        }
        .map_err(|e| e.to_string())?;
        state(app)
    }
}

/// What `migrate` does with an old launch agent.
#[cfg(any(target_os = "macos", test))]
#[derive(Debug, PartialEq, Eq)]
enum Plan {
    /// It opens another copy of the app (a development build next to the installed app, or a
    /// new version run from its disk image): that copy moves it over.
    Leave,
    /// The owner turned it off in System Settings: remove it without a login item.
    Remove,
    /// Register the login item, then remove it.
    Replace,
}

#[cfg(any(target_os = "macos", test))]
fn plan(ours: bool, blocked: bool) -> Plan {
    match (ours, blocked) {
        (false, _) => Plan::Leave,
        (true, true) => Plan::Remove,
        (true, false) => Plan::Replace,
    }
}

/// Whether the launch agent `xml` (as tauri-plugin-autostart wrote it) starts `exe`.
#[cfg(any(target_os = "macos", test))]
fn runs(xml: &str, exe: &std::path::Path) -> bool {
    let exe = exe.to_string_lossy();
    let escaped = exe
        .replace('&', "&amp;")
        .replace('<', "&lt;")
        .replace('>', "&gt;");
    // Older plugin versions wrote the path unescaped.
    xml.contains(&format!("<string>{escaped}</string>"))
        || xml.contains(&format!("<string>{exe}</string>"))
}

#[cfg(test)]
mod tests {
    use std::path::Path;

    use super::*;

    const PLIST: &str = r#"<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
  <dict>
  <key>Label</key>
  <string>Pigeonhole</string>
  <key>AssociatedBundleIdentifiers</key>
  <array></array>
  <key>ProgramArguments</key>
  <array><string>/Applications/Pigeonhole.app/Contents/MacOS/pigeonhole</string></array>
  <key>RunAtLoad</key>
  <true/>
  </dict>
</plist>"#;

    #[test]
    fn recognizes_its_own_launch_agent() {
        let exe = "/Applications/Pigeonhole.app/Contents/MacOS/pigeonhole";
        assert!(runs(PLIST, Path::new(exe)));
        assert!(!runs(
            PLIST,
            Path::new("/Volumes/Pigeonhole/Pigeonhole.app/Contents/MacOS/pigeonhole")
        ));
        assert!(!runs(PLIST, Path::new("/Applications/Pigeonhole.app")));
        assert!(!runs("", Path::new(exe)));
    }

    #[test]
    fn recognizes_a_path_with_xml_characters() {
        let exe = Path::new("/Users/me/A&B/Pigeonhole.app/Contents/MacOS/pigeonhole");
        assert!(runs(
            &PLIST.replace("/Applications", "/Users/me/A&amp;B"),
            exe
        ));
        assert!(runs(&PLIST.replace("/Applications", "/Users/me/A&B"), exe));
    }

    #[test]
    fn migration_keeps_the_owners_choice() {
        assert_eq!(plan(true, false), Plan::Replace);
        assert_eq!(plan(true, true), Plan::Remove);
        assert_eq!(plan(false, false), Plan::Leave);
        assert_eq!(plan(false, true), Plan::Leave);
    }

    #[test]
    fn state_serializes_lowercase() {
        assert_eq!(serde_json::to_string(&Autostart::On).unwrap(), "\"on\"");
        assert_eq!(
            serde_json::to_string(&Autostart::Blocked).unwrap(),
            "\"blocked\""
        );
    }
}
