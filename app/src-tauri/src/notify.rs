//! System notification permission. Notifications are opt-in (the `system_notifications`
//! setting, off by default; tray.rs posts nothing while it is off). Turning the setting on in
//! Settings calls `notification_permission` with `request = true`:
//! - macOS asks for permission (UNUserNotificationCenter; the prompt appears once, after that
//!   the answer comes from System Settings > Notifications);
//! - Windows never asks; the answer is whether notifications are turned off for the app or
//!   for the whole system in Settings > System > Notifications.
//!
//! The answer is "granted", "denied", "unknown" (not determinable) or, on macOS, "unavailable":
//! the process has no bundle identifier (a development build run outside an app bundle), so
//! macOS posts none of its notifications and Settings says so.

use serde::Serialize;

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize)]
#[serde(rename_all = "lowercase")]
pub enum Permission {
    Granted,
    Denied,
    #[cfg_attr(not(target_os = "macos"), allow(dead_code))]
    Unknown,
    #[cfg_attr(not(target_os = "macos"), allow(dead_code))]
    Unavailable,
}

/// Reports (and with `request`, on macOS, asks for) permission to post notifications.
#[tauri::command]
pub async fn notification_permission(app: tauri::AppHandle, request: bool) -> Permission {
    query(&app, request).await
}

#[cfg(target_os = "macos")]
async fn query(_app: &tauri::AppHandle, request: bool) -> Permission {
    mac::permission(request).await
}

#[cfg(windows)]
async fn query(app: &tauri::AppHandle, _request: bool) -> Permission {
    windows::permission(&app.config().identifier)
}

/// Other desktops (development builds on Linux): nothing to ask.
#[cfg(not(any(target_os = "macos", windows)))]
async fn query(_app: &tauri::AppHandle, _request: bool) -> Permission {
    Permission::Granted
}

#[cfg(target_os = "macos")]
mod mac {
    use std::ptr::NonNull;
    use std::sync::Mutex;
    use std::time::Duration;

    use block2::RcBlock;
    use objc2::runtime::Bool;
    use objc2_foundation::{NSBundle, NSError};
    use objc2_user_notifications::{
        UNAuthorizationOptions, UNAuthorizationStatus, UNNotificationSettings,
        UNUserNotificationCenter,
    };
    use tokio::sync::oneshot::Sender;

    use super::Permission;

    /// The owner may leave the system prompt open for a while.
    const PROMPT_WAIT: Duration = Duration::from_secs(120);

    pub async fn permission(request: bool) -> Permission {
        // UNUserNotificationCenter raises an exception in a process without a bundle
        // identifier (`tauri dev`).
        if NSBundle::mainBundle().bundleIdentifier().is_none() {
            return Permission::Unavailable;
        }
        let (tx, rx) = tokio::sync::oneshot::channel::<Permission>();
        ask(request, tx);
        match tokio::time::timeout(PROMPT_WAIT, rx).await {
            Ok(Ok(p)) => p,
            _ => Permission::Unknown,
        }
    }

    /// Starts the request; the completion handler sends the answer on `tx`. (Not async: the
    /// center and the blocks are not Send and must not live across an await.)
    fn ask(request: bool, tx: Sender<Permission>) {
        let tx = Mutex::new(Some(tx));
        let reply = move |p: Permission| {
            if let Some(tx) = tx.lock().unwrap_or_else(|e| e.into_inner()).take() {
                let _ = tx.send(p);
            }
        };
        let center = UNUserNotificationCenter::currentNotificationCenter();
        if request {
            let block = RcBlock::new(move |granted: Bool, _err: *mut NSError| {
                reply(if granted.as_bool() {
                    Permission::Granted
                } else {
                    Permission::Denied
                });
            });
            center.requestAuthorizationWithOptions_completionHandler(
                UNAuthorizationOptions::Alert | UNAuthorizationOptions::Sound,
                &block,
            );
        } else {
            let block = RcBlock::new(move |s: NonNull<UNNotificationSettings>| {
                // SAFETY: the system passes a valid settings object for the call's duration.
                let status = unsafe { s.as_ref() }.authorizationStatus();
                reply(if status == UNAuthorizationStatus::Denied {
                    Permission::Denied
                } else if status == UNAuthorizationStatus::NotDetermined {
                    Permission::Unknown
                } else {
                    Permission::Granted
                });
            });
            center.getNotificationSettingsWithCompletionHandler(&block);
        }
    }
}

#[cfg(windows)]
mod windows {
    use windows_sys::Win32::System::Registry::{RegGetValueW, HKEY_CURRENT_USER, RRF_RT_REG_DWORD};

    use super::Permission;

    fn wide(s: &str) -> Vec<u16> {
        s.encode_utf16().chain(Some(0)).collect()
    }

    /// A DWORD under HKCU, or None when it is missing or unreadable.
    fn dword(key: &str, name: &str) -> Option<u32> {
        let (key, name) = (wide(key), wide(name));
        let mut value = 0u32;
        let mut size = std::mem::size_of::<u32>() as u32;
        // SAFETY: valid NUL-terminated strings and an output buffer of `size` bytes.
        let rc = unsafe {
            RegGetValueW(
                HKEY_CURRENT_USER,
                key.as_ptr(),
                name.as_ptr(),
                RRF_RT_REG_DWORD,
                std::ptr::null_mut(),
                (&mut value as *mut u32).cast(),
                &mut size,
            )
        };
        (rc == 0).then_some(value)
    }

    /// Denied when notifications are off for the whole system (PushNotifications\ToastEnabled
    /// = 0) or for this app (Notifications\Settings\<AppUserModelID>\Enabled = 0; the
    /// installed app's AUMID is its identifier). Windows has no permission prompt.
    pub fn permission(identifier: &str) -> Permission {
        let base = r"Software\Microsoft\Windows\CurrentVersion";
        let system = dword(&format!(r"{base}\PushNotifications"), "ToastEnabled");
        let app = dword(
            &format!(r"{base}\Notifications\Settings\{identifier}"),
            "Enabled",
        );
        super::decide(system, app)
    }
}

/// Windows' answer from the two registry values (None = not set, which means on).
#[cfg_attr(not(windows), allow(dead_code))]
fn decide(system: Option<u32>, app: Option<u32>) -> Permission {
    if system == Some(0) || app == Some(0) {
        Permission::Denied
    } else {
        Permission::Granted
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn windows_registry_decision() {
        assert_eq!(decide(None, None), Permission::Granted);
        assert_eq!(decide(Some(1), Some(1)), Permission::Granted);
        assert_eq!(decide(Some(0), None), Permission::Denied);
        assert_eq!(decide(None, Some(0)), Permission::Denied);
    }

    #[test]
    fn permission_serializes_lowercase() {
        assert_eq!(
            serde_json::to_string(&Permission::Granted).unwrap(),
            "\"granted\""
        );
        assert_eq!(
            serde_json::to_string(&Permission::Denied).unwrap(),
            "\"denied\""
        );
    }
}
