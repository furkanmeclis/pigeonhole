//! Menu-bar icon. Left click toggles the popover panel (the "tray" webview window, see
//! popover.rs); right click opens a short native menu (open window, kill switch, quit). The
//! menu and tooltip are rebuilt from `TrayModel` whenever it changes, at most twice per second.
//! While an agent waits for approval the icon carries a dot, the menu and tooltip say so, and
//! each new request posts one macOS notification (clicking it opens the panel).

use std::collections::{HashMap, HashSet};
use std::sync::Arc;
use std::time::{Duration, Instant};

use tauri::image::Image;
use tauri::menu::{CheckMenuItem, Menu, MenuEvent, MenuItem, PredefinedMenuItem};
use tauri::tray::{MouseButton, MouseButtonState, TrayIcon, TrayIconBuilder, TrayIconEvent};
use tauri::{AppHandle, Manager};

use crate::control::{self, DailyReport, KeywordAlert, PendingRequest};
use crate::i18n::{Lang, Strings};
use crate::sidecar::Shared;

const TRAY_ID: &str = "main";
const RENDER_INTERVAL: Duration = Duration::from_millis(500);

const ID_KILL: &str = "kill";
const ID_OPEN: &str = "open";
const ID_QUIT: &str = "quit";
const ID_RETRY: &str = "retry";
const ID_REVIEW: &str = "review";
/// At most one notification per client name in this window: a local process that keeps asking
/// cannot flood Notification Center (the panel and the icon dot still show every request).
const NOTIFY_EVERY: Duration = Duration::from_secs(30);
/// Longest client name shown in native UI (the sidecar already clips at 64).
const MAX_CLIENT: usize = 40;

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
    /// Menu language (from the `ui_locale` setting).
    pub lang: Lang,
    /// Agents waiting for the owner's approval (SSE `connect_requests`).
    pub pending: Vec<PendingRequest>,
    /// Keyword alerts not yet posted (SSE `keyword_alert`); drained by the renderer.
    pub alerts: Vec<KeywordAlert>,
    /// The end-of-day summary not yet posted (SSE `daily_report`); taken by the renderer.
    pub daily: Option<DailyReport>,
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

    /// A request is pending: the icon gets its attention dot.
    pub fn attention(&self) -> bool {
        self.sidecar_ready && !self.pending.is_empty()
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

fn icon(s: IconState, attention: bool) -> tauri::Result<Image<'static>> {
    let base = Image::from_bytes(icon_bytes(s))?;
    if !attention {
        return Ok(base);
    }
    let (w, h) = (base.width(), base.height());
    let mut rgba = base.rgba().to_vec();
    badge(&mut rgba, w, h);
    Ok(Image::new_owned(rgba, w, h))
}

/// Draws the attention dot into a template icon: a filled disc in the top-right corner with a
/// transparent ring around it, so it stays legible over the glyph. Template images only use
/// alpha, so the dot follows the menu bar's colour like the rest of the icon.
fn badge(rgba: &mut [u8], w: u32, h: u32) {
    let r = h as f64 * 0.19;
    let ring = r + h as f64 * 0.07;
    let (cx, cy) = (w as f64 - ring, ring);
    for y in 0..h {
        for x in 0..w {
            let d = ((x as f64 + 0.5 - cx).powi(2) + (y as f64 + 0.5 - cy).powi(2)).sqrt();
            let i = ((y * w + x) * 4) as usize;
            if d <= r {
                rgba[i..i + 4].copy_from_slice(&[0, 0, 0, 255]);
            } else if d <= ring {
                rgba[i + 3] = 0;
            }
        }
    }
}

/// Client names come from the client: strip control characters and clip them before they
/// reach a menu, tooltip or notification.
fn clean_client(s: &str) -> String {
    let s: String = s.chars().filter(|c| !c.is_control()).collect();
    let s = s.trim();
    let mut out: String = s.chars().take(MAX_CLIENT).collect();
    if s.chars().count() > MAX_CLIENT {
        out.push('…');
    }
    if out.is_empty() {
        "?".into()
    } else {
        out
    }
}

fn wants(m: &TrayModel, r: &PendingRequest) -> String {
    m.t()
        .connect_wants
        .replace("{client}", &clean_client(&r.client_name))
}

/// Builds the right-click menu from a model snapshot. Must not be called while holding any
/// Shared lock (see the locking rule in sidecar.rs).
fn build_menu(app: &AppHandle, m: &TrayModel) -> tauri::Result<Menu<tauri::Wry>> {
    let t = m.t();
    let menu = Menu::new(app)?;
    if m.attention() {
        // Newest first, like the panel; one item is enough: the panel lists them all.
        if let Some(r) = m.pending.last() {
            menu.append(&MenuItem::with_id(
                app,
                ID_REVIEW,
                format!("{}…", wants(m, r)),
                true,
                None::<&str>,
            )?)?;
            menu.append(&PredefinedMenuItem::separator(app)?)?;
        }
    }
    if m.already_running {
        menu.append(&MenuItem::with_id(
            app,
            ID_RETRY,
            t.retry,
            true,
            None::<&str>,
        )?)?;
        menu.append(&PredefinedMenuItem::separator(app)?)?;
    }
    menu.append(&MenuItem::with_id(
        app,
        ID_OPEN,
        t.open_window,
        true,
        None::<&str>,
    )?)?;
    menu.append(&CheckMenuItem::with_id(
        app,
        ID_KILL,
        t.stop_sending,
        m.sidecar_ready,
        m.kill,
        None::<&str>,
    )?)?;
    menu.append(&PredefinedMenuItem::separator(app)?)?;
    menu.append(&MenuItem::with_id(
        app,
        ID_QUIT,
        t.quit,
        true,
        None::<&str>,
    )?)?;
    Ok(menu)
}

/// "Pigeonhole — WhatsApp: Connected" (hover text of the menu-bar icon).
fn tooltip(m: &TrayModel) -> String {
    let base = format!("Pigeonhole — {}", m.status_line());
    if m.attention() {
        let n = m.pending.len().to_string();
        format!("{base}\n{}", m.t().connect_pending.replace("{n}", &n))
    } else {
        base
    }
}

/// The requests in `m` that have not been announced yet; remembers them in `seen` and forgets
/// ids that are no longer pending.
fn new_requests<'a>(m: &'a TrayModel, seen: &mut HashSet<String>) -> Vec<&'a PendingRequest> {
    seen.retain(|id| m.pending.iter().any(|r| &r.id == id));
    m.pending
        .iter()
        .filter(|r| seen.insert(r.id.clone()))
        .collect()
}

/// Whether a notification for `client` may be posted at `now`; records it if so.
fn may_notify(last: &mut HashMap<String, Instant>, client: &str, now: Instant) -> bool {
    last.retain(|_, t| now.duration_since(*t) < NOTIFY_EVERY);
    let key = clean_client(client).to_lowercase();
    if last.contains_key(&key) {
        return false;
    }
    last.insert(key, now);
    true
}

fn notify(app: &AppHandle, m: &TrayModel, r: &PendingRequest) {
    use tauri_plugin_notification::NotificationExt;
    let body = m.t().connect_body.replace("{code}", &clean_client(&r.code));
    if let Err(e) = app
        .notification()
        .builder()
        .title(wants(m, r))
        .body(body)
        .show()
    {
        log::warn!("connect notification failed: {e}");
    }
}

/// Posts a keyword alert: the keyword as title, the chat's name as body. Both are plain text.
fn notify_alert(app: &AppHandle, m: &TrayModel, a: &KeywordAlert) {
    use tauri_plugin_notification::NotificationExt;
    let title = m
        .t()
        .alert_title
        .replace("{keyword}", &clean_client(&a.keyword));
    let body = m.t().alert_body.replace("{chat}", &clean_client(&a.chat));
    if let Err(e) = app.notification().builder().title(title).body(body).show() {
        log::warn!("alert notification failed: {e}");
    }
}

/// The end-of-day summary's body: "Agents: 3 · Read: 41 · Sent: 6 · Alerts: 1".
pub fn daily_body(m: &TrayModel, r: &DailyReport) -> String {
    m.t()
        .daily_body
        .replace("{agents}", &r.agents.to_string())
        .replace("{read}", &r.read.to_string())
        .replace("{sent}", &r.sent.to_string())
        .replace("{alerts}", &r.alerts.to_string())
}

fn notify_daily(app: &AppHandle, m: &TrayModel, r: &DailyReport) {
    use tauri_plugin_notification::NotificationExt;
    let body = daily_body(m, r);
    if let Err(e) = app
        .notification()
        .builder()
        .title(m.t().daily_title)
        .body(body)
        .show()
    {
        log::warn!("daily report notification failed: {e}");
    }
}

/// Creates the tray icon and starts the throttled renderer.
pub fn init(app: &AppHandle, shared: Arc<Shared>) -> tauri::Result<()> {
    let snap = shared.tray_snapshot();
    let (menu, state) = (
        build_menu(app, &snap)?,
        (snap.icon_state(), snap.attention()),
    );
    TrayIconBuilder::with_id(TRAY_ID)
        .icon_templated(icon(state.0, state.1)?)
        .tooltip(tooltip(&snap))
        .menu(&menu)
        .show_menu_on_left_click(false)
        .on_menu_event(on_menu_event)
        .on_tray_icon_event(|tray, ev| {
            if let TrayIconEvent::Click {
                button: MouseButton::Left,
                button_state: MouseButtonState::Up,
                rect,
                ..
            } = ev
            {
                crate::popover::toggle(tray.app_handle(), Some(rect));
            }
        })
        .build(app)?;
    log::info!("tray built");

    let app = app.clone();
    tauri::async_runtime::spawn(async move {
        let mut last = Some(state);
        let mut seen = HashSet::new();
        let mut notified = HashMap::new();
        loop {
            shared.dirty.notified().await;
            if let Some(tray) = app.tray_by_id(TRAY_ID) {
                match render(&app, &tray, &shared, &mut last, &mut seen, &mut notified) {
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
    last: &mut Option<(IconState, bool)>,
    seen: &mut HashSet<String>,
    notified: &mut HashMap<String, Instant>,
) -> tauri::Result<()> {
    let snap = shared.tray_snapshot(); // lock released here, before any tauri call
    let (menu, state, status) = (
        build_menu(app, &snap)?,
        (snap.icon_state(), snap.attention()),
        snap.status_line(),
    );
    tray.set_menu(Some(menu))?;
    tray.set_tooltip(Some(tooltip(&snap)))?;
    let now = Instant::now();
    for r in new_requests(&snap, seen) {
        if may_notify(notified, &r.client_name, now) {
            notify(app, &snap, r);
        }
    }
    for a in shared.take_alerts() {
        notify_alert(app, &snap, &a);
    }
    if let Some(r) = shared.take_daily() {
        notify_daily(app, &snap, &r);
    }
    if *last != Some(state) {
        tray.set_icon_templated(Some(icon(state.0, state.1)?))?;
        *last = Some(state);
        log::info!("tray: {status}");
    }
    Ok(())
}

fn on_menu_event(app: &AppHandle, ev: MenuEvent) {
    match ev.id().as_ref() {
        ID_OPEN => crate::show_main_window(app),
        ID_REVIEW => crate::popover::show(app),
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

    #[test]
    fn daily_summary_body() {
        let r = DailyReport {
            agents: 3,
            read: 41,
            sent: 6,
            alerts: 1,
        };
        let mut m = TrayModel {
            lang: Lang::En,
            ..Default::default()
        };
        assert_eq!(
            daily_body(&m, &r),
            "Agents: 3 · Read: 41 · Sent: 6 · Alerts: 1"
        );
        m.lang = Lang::Tr;
        assert_eq!(
            daily_body(&m, &r),
            "Agent: 3 · Okunan: 41 · Gönderilen: 6 · Uyarı: 1"
        );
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
        m.state = "connected".into();
        assert_eq!(tooltip(&m), "Pigeonhole — WhatsApp: Connected");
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
            assert!(icon(s, false).is_ok());
            assert!(icon(s, true).is_ok());
        }
    }

    fn req(id: &str, client: &str) -> PendingRequest {
        PendingRequest {
            id: id.into(),
            client_name: client.into(),
            code: "K7P-Q2M".into(),
        }
    }

    #[test]
    fn pending_requests_attention_tooltip_and_notifications() {
        let mut m = TrayModel {
            sidecar_ready: true,
            state: "connected".into(),
            ..Default::default()
        };
        assert!(!m.attention());
        m.pending = vec![req("r1", "Claude Code")];
        assert!(m.attention());
        assert_eq!(
            tooltip(&m),
            "Pigeonhole — WhatsApp: Connected\nAgents waiting for approval: 1"
        );
        assert_eq!(wants(&m, &m.pending[0]), "Claude Code wants to connect");
        m.lang = Lang::Tr;
        assert_eq!(wants(&m, &m.pending[0]), "Claude Code bağlanmak istiyor");

        // Each request is announced once; an answered one is forgotten.
        let mut seen = HashSet::new();
        let ids = |v: Vec<&PendingRequest>| v.iter().map(|r| r.id.clone()).collect::<Vec<_>>();
        assert_eq!(ids(new_requests(&m, &mut seen)), vec!["r1"]);
        assert!(new_requests(&m, &mut seen).is_empty());
        m.pending.push(req("r2", "Codex"));
        assert_eq!(ids(new_requests(&m, &mut seen)), vec!["r2"]);
        m.pending.clear();
        assert!(new_requests(&m, &mut seen).is_empty());
        assert!(seen.is_empty());
        // A stopped sidecar shows no dot.
        m.pending.push(req("r3", "x"));
        m.sidecar_ready = false;
        assert!(!m.attention());
    }

    #[test]
    fn notifications_rate_limited_per_client() {
        let mut last = HashMap::new();
        let t0 = Instant::now();
        assert!(may_notify(&mut last, "Claude Code", t0));
        assert!(!may_notify(
            &mut last,
            "claude code",
            t0 + Duration::from_secs(5)
        ));
        assert!(may_notify(&mut last, "Codex", t0 + Duration::from_secs(5)));
        assert!(!may_notify(
            &mut last,
            "Claude Code",
            t0 + Duration::from_secs(29)
        ));
        assert!(may_notify(&mut last, "Claude Code", t0 + NOTIFY_EVERY));
    }

    #[test]
    fn client_names_are_cleaned_for_native_ui() {
        assert_eq!(clean_client("Claude\nCode\u{7}"), "ClaudeCode");
        assert_eq!(clean_client("   "), "?");
        let long = "a".repeat(100);
        assert_eq!(clean_client(&long).chars().count(), MAX_CLIENT + 1);
    }

    #[test]
    fn badge_draws_dot_and_clear_ring() {
        let (w, h) = (36u32, 36u32);
        let mut px = vec![255u8; (w * h * 4) as usize];
        badge(&mut px, w, h);
        let at = |x: u32, y: u32| px[((y * w + x) * 4 + 3) as usize];
        let ring = h as f64 * 0.26;
        let (cx, cy) = ((w as f64 - ring) as u32, ring as u32);
        assert_eq!(at(cx, cy), 255, "dot centre opaque");
        assert_eq!(&px[((cy * w + cx) * 4) as usize..][..3], &[0, 0, 0]);
        assert_eq!(at(w - 1, 0), 255, "corner outside the ring untouched");
        assert_eq!(at(0, h - 1), 255, "glyph area untouched");
        // Somewhere on the ring the glyph was cleared.
        let ring_px = (cx as f64 - h as f64 * 0.19 - 1.0) as u32;
        assert_eq!(at(ring_px, cy), 0, "ring cleared");
    }
}
