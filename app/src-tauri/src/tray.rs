//! Menu-bar icon and menu. The menu is rebuilt from `TrayModel` whenever it changes, at
//! most twice per second.

use std::collections::VecDeque;
use std::sync::Arc;
use std::time::Duration;

use chrono::{DateTime, TimeZone};
use tauri::image::Image;
use tauri::menu::{CheckMenuItem, Menu, MenuEvent, MenuItem, PredefinedMenuItem};
use tauri::tray::{TrayIcon, TrayIconBuilder};
use tauri::{AppHandle, Manager};

use crate::control::{self, AuditEntry};
use crate::i18n::{Lang, Strings};
use crate::sidecar::Shared;

pub const AUDIT_LINES: usize = 15;
const LINE_MAX: usize = 60;
const TRAY_ID: &str = "main";
const RENDER_INTERVAL: Duration = Duration::from_millis(500);

const ID_KILL: &str = "kill";
const ID_OPEN: &str = "open";
const ID_QUIT: &str = "quit";
const ID_RETRY: &str = "retry";

/// Audit actor the sidecar records for the owner's own actions (control API).
pub const USER_ACTOR: &str = "kullanıcı";

/// What the tray shows; filled by control.rs.
#[derive(Debug, Default, Clone)]
pub struct TrayModel {
    pub sidecar_ready: bool,
    /// Our sidecar exited with "already running" and the other instance could not be
    /// adopted; the supervisor waits for "Try again".
    pub already_running: bool,
    /// WhatsApp state from the sidecar: connected | connecting | waiting_qr | disconnected |
    /// logged_out.
    pub state: String,
    pub monitors: u32,
    pub kill: bool,
    /// Newest first.
    pub audit: VecDeque<AuditEntry>,
    /// Menu language (from the `ui_locale` setting).
    pub lang: Lang,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum IconState {
    Connected,
    Connecting,
    Qr,
    Disconnected,
}

impl TrayModel {
    pub fn icon_state(&self) -> IconState {
        if self.already_running {
            return IconState::Disconnected;
        }
        if !self.sidecar_ready {
            return IconState::Connecting;
        }
        match self.state.as_str() {
            "connected" => IconState::Connected,
            "connecting" | "" => IconState::Connecting,
            "waiting_qr" => IconState::Qr,
            _ => IconState::Disconnected,
        }
    }

    pub fn t(&self) -> &'static Strings {
        self.lang.strings()
    }

    pub fn status_line(&self) -> String {
        let t = self.t();
        if self.already_running {
            return t.already_running.into();
        }
        if !self.sidecar_ready {
            return t.starting.into();
        }
        let s = match self.state.as_str() {
            "connected" => t.connected,
            "connecting" | "" => t.connecting,
            "waiting_qr" => t.waiting_qr,
            "logged_out" => t.logged_out,
            _ => t.disconnected,
        };
        format!("{}: {s}", t.whatsapp)
    }
}

fn icon_bytes(s: IconState) -> &'static [u8] {
    match s {
        IconState::Connected => include_bytes!("../icons/tray/connected@2x.png"),
        IconState::Connecting => include_bytes!("../icons/tray/connecting@2x.png"),
        IconState::Qr => include_bytes!("../icons/tray/qr@2x.png"),
        IconState::Disconnected => include_bytes!("../icons/tray/disconnected@2x.png"),
    }
}

fn icon(s: IconState) -> tauri::Result<Image<'static>> {
    Image::from_bytes(icon_bytes(s))
}

/// "HH:MM actor · action · target" in the given time zone, truncated to 60 characters. The
/// owner's own actions show `t.user_actor` as the actor.
pub fn format_audit_line<Tz: TimeZone>(e: &AuditEntry, tz: &Tz, t: &Strings) -> String
where
    Tz::Offset: std::fmt::Display,
{
    let hhmm = DateTime::parse_from_rfc3339(&e.ts)
        .map(|t| t.with_timezone(tz).format("%H:%M").to_string())
        .unwrap_or_else(|_| "--:--".into());
    let actor = if e.actor == USER_ACTOR {
        t.user_actor
    } else {
        e.actor.as_str()
    };
    let mut parts = vec![actor, e.action.as_str()];
    if !e.target.is_empty() {
        parts.push(e.target.as_str());
    }
    truncate(&format!("{hhmm} {}", parts.join(" · ")), LINE_MAX)
}

/// Truncates to at most `max` characters, ending with "…" when shortened. Control
/// characters become spaces (menu items are single-line).
pub fn truncate(s: &str, max: usize) -> String {
    let s: String = s
        .chars()
        .map(|c| if c.is_control() { ' ' } else { c })
        .collect();
    if s.chars().count() <= max {
        return s;
    }
    let mut out: String = s.chars().take(max.saturating_sub(1)).collect();
    out.push('…');
    out
}

/// Builds the menu from a model snapshot. Must not be called while holding any Shared lock
/// (see the locking rule in sidecar.rs).
fn build_menu(app: &AppHandle, m: &TrayModel) -> tauri::Result<Menu<tauri::Wry>> {
    let t = m.t();
    let menu = Menu::new(app)?;
    menu.append(&MenuItem::with_id(
        app,
        "status",
        m.status_line(),
        false,
        None::<&str>,
    )?)?;
    let monitors = if m.sidecar_ready {
        m.monitors.to_string()
    } else {
        "–".into()
    };
    menu.append(&MenuItem::with_id(
        app,
        "monitors",
        format!("{}: {monitors}", t.open_monitors),
        false,
        None::<&str>,
    )?)?;
    if m.already_running {
        menu.append(&MenuItem::with_id(
            app,
            ID_RETRY,
            t.retry,
            true,
            None::<&str>,
        )?)?;
    }
    menu.append(&PredefinedMenuItem::separator(app)?)?;
    if m.audit.is_empty() {
        menu.append(&MenuItem::with_id(
            app,
            "audit-empty",
            t.no_audit,
            false,
            None::<&str>,
        )?)?;
    }
    for (i, e) in m.audit.iter().take(AUDIT_LINES).enumerate() {
        let line = format_audit_line(e, &chrono::Local, t);
        menu.append(&MenuItem::with_id(
            app,
            format!("audit-{i}"),
            line,
            false,
            None::<&str>,
        )?)?;
    }
    menu.append(&PredefinedMenuItem::separator(app)?)?;
    menu.append(&CheckMenuItem::with_id(
        app,
        ID_KILL,
        t.stop_sending,
        m.sidecar_ready,
        m.kill,
        None::<&str>,
    )?)?;
    menu.append(&MenuItem::with_id(
        app,
        ID_OPEN,
        t.open_window,
        true,
        None::<&str>,
    )?)?;
    menu.append(&MenuItem::with_id(
        app,
        ID_QUIT,
        t.quit,
        true,
        None::<&str>,
    )?)?;
    Ok(menu)
}

/// Creates the tray icon and starts the throttled renderer.
pub fn init(app: &AppHandle, shared: Arc<Shared>) -> tauri::Result<()> {
    let snap = shared.tray_snapshot();
    let (menu, state) = (build_menu(app, &snap)?, snap.icon_state());
    TrayIconBuilder::with_id(TRAY_ID)
        .icon_templated(icon(state)?)
        .tooltip("Pigeonhole")
        .menu(&menu)
        .show_menu_on_left_click(true)
        .on_menu_event(on_menu_event)
        .build(app)?;
    log::info!("tray built");

    let app = app.clone();
    tauri::async_runtime::spawn(async move {
        let mut last = Some(state);
        loop {
            shared.dirty.notified().await;
            if let Some(tray) = app.tray_by_id(TRAY_ID) {
                match render(&app, &tray, &shared, &mut last) {
                    Ok(()) => log::debug!("tray rendered"),
                    Err(e) => log::error!("tray render failed: {e}"),
                }
            }
            tokio::time::sleep(RENDER_INTERVAL).await;
        }
    });
    Ok(())
}

fn render(
    app: &AppHandle,
    tray: &TrayIcon,
    shared: &Shared,
    last: &mut Option<IconState>,
) -> tauri::Result<()> {
    let snap = shared.tray_snapshot(); // lock released here, before any tauri call
    let (menu, state, status) = (
        build_menu(app, &snap)?,
        snap.icon_state(),
        snap.status_line(),
    );
    tray.set_menu(Some(menu))?;
    if *last != Some(state) {
        tray.set_icon_templated(Some(icon(state)?))?;
        *last = Some(state);
        log::info!("tray: {status}");
    }
    Ok(())
}

fn on_menu_event(app: &AppHandle, ev: MenuEvent) {
    match ev.id().as_ref() {
        ID_OPEN => crate::show_main_window(app),
        ID_QUIT => app.exit(0),
        ID_RETRY => app.state::<Arc<Shared>>().retry.notify_one(),
        ID_KILL => {
            let shared = app.state::<Arc<Shared>>().inner().clone();
            let mut on = false;
            shared.update_tray(|m| {
                m.kill = !m.kill;
                on = m.kill;
            });
            tauri::async_runtime::spawn(async move {
                if let Err(e) = control::set_kill(&shared, on).await {
                    log::error!("kill switch request failed: {e}");
                    // The request may or may not have been applied: show the server's state.
                    let actual = match shared.ports() {
                        Some(p) => control::get_status(&shared, p).await.ok().map(|s| s.kill),
                        None => None,
                    };
                    shared.update_tray(|m| m.kill = actual.unwrap_or(!on));
                }
            });
        }
        _ => {}
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::i18n::{EN, TR};
    use chrono::FixedOffset;

    fn entry(ts: &str, actor: &str, action: &str, target: &str) -> AuditEntry {
        AuditEntry {
            id: 1,
            ts: ts.into(),
            actor: actor.into(),
            action: action.into(),
            target: target.into(),
            result: "ok".into(),
            detail: String::new(),
        }
    }

    #[test]
    fn audit_line_format() {
        let ist = FixedOffset::east_opt(3 * 3600).unwrap();
        let e = entry(
            "2026-12-22T10:05:09.123456Z",
            "claude-code",
            "send_text",
            "905551112233@s.whatsapp.net",
        );
        assert_eq!(
            format_audit_line(&e, &ist, &EN),
            "13:05 claude-code · send_text · 905551112233@s.whatsapp.net"
        );
        let e = entry("2026-12-22T23:59:00+03:00", "user", "kill_switch", "");
        assert_eq!(format_audit_line(&e, &ist, &EN), "23:59 user · kill_switch");
        let e = entry("2026-12-22T23:59:00+03:00", USER_ACTOR, "kill_switch", "");
        assert_eq!(format_audit_line(&e, &ist, &EN), "23:59 you · kill_switch");
        assert_eq!(format_audit_line(&e, &ist, &TR), "23:59 siz · kill_switch");
        let e = entry("bogus", "user", "x", "");
        assert_eq!(format_audit_line(&e, &ist, &EN), "--:-- user · x");
    }

    #[test]
    fn audit_line_truncation() {
        let utc = FixedOffset::east_opt(0).unwrap();
        let e = entry(
            "2026-12-22T10:00:00Z",
            "ajan-çok-uzun-adlı",
            "send_media",
            &"ğ".repeat(80),
        );
        let line = format_audit_line(&e, &utc, &EN);
        assert_eq!(line.chars().count(), 60);
        assert!(line.ends_with('…'));
        assert!(line.starts_with("10:00 ajan-çok-uzun-adlı · send_media · ğğ"));
        assert_eq!(truncate("abc", 60), "abc");
        assert_eq!(truncate("a\nb", 60), "a b");
        assert_eq!(truncate(&"x".repeat(61), 60).chars().count(), 60);
        assert_eq!(truncate(&"x".repeat(60), 60), "x".repeat(60));
    }

    #[test]
    fn icon_and_status_mapping() {
        let mut m = TrayModel {
            lang: Lang::Tr,
            ..Default::default()
        };
        assert_eq!(m.icon_state(), IconState::Connecting);
        assert_eq!(m.status_line(), "Servis başlatılıyor…");
        m.sidecar_ready = true;
        for (s, i, l) in [
            ("connected", IconState::Connected, "WhatsApp: Bağlı"),
            ("connecting", IconState::Connecting, "WhatsApp: Bağlanıyor…"),
            ("waiting_qr", IconState::Qr, "WhatsApp: QR bekliyor"),
            (
                "disconnected",
                IconState::Disconnected,
                "WhatsApp: Bağlı değil",
            ),
            (
                "logged_out",
                IconState::Disconnected,
                "WhatsApp: Oturum kapalı",
            ),
        ] {
            m.state = s.into();
            assert_eq!(m.icon_state(), i, "{s}");
            assert_eq!(m.status_line(), l);
        }
        m.lang = Lang::En;
        for (s, l) in [
            ("connected", "WhatsApp: Connected"),
            ("connecting", "WhatsApp: Connecting…"),
            ("waiting_qr", "WhatsApp: Waiting for QR scan"),
            ("disconnected", "WhatsApp: Not connected"),
            ("logged_out", "WhatsApp: Logged out"),
        ] {
            m.state = s.into();
            assert_eq!(m.status_line(), l);
        }
        m.already_running = true;
        assert_eq!(m.icon_state(), IconState::Disconnected);
        assert_eq!(m.status_line(), "Pigeonhole is already running");
        m.lang = Lang::Tr;
        assert_eq!(m.status_line(), "Pigeonhole zaten çalışıyor");
        for s in [
            IconState::Connected,
            IconState::Connecting,
            IconState::Qr,
            IconState::Disconnected,
        ] {
            assert!(icon(s).is_ok());
        }
    }
}
