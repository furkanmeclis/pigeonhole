//! Menu-bar (macOS) / notification-area (Windows) icon. Left click toggles the popover panel
//! (the "tray" webview window, see popover.rs); right click opens a short native menu (open
//! window, kill switch, quit). The menu and tooltip are rebuilt from `TrayModel` whenever it
//! changes, at most twice per second. The icon carries a dot only while something needs the
//! owner (`TrayModel::attention`): an agent waiting for approval, the kill switch on, WhatsApp
//! not connected (QR scan, logged out, disconnected) or another instance in the way. System
//! notifications (connection requests, keyword alerts, the end-of-day summary) are opt-in: the
//! `system_notifications` setting, off by default. Clicking one opens the panel.
//!
//! macOS draws the glyphs as template images in the menu bar's colour. Windows has no template
//! images, so there the glyph is tinted for the taskbar (white on a dark taskbar, near-black on
//! a light one, following the "Windows mode" colour setting) and the attention dot is amber.

use std::collections::{HashMap, HashSet};
use std::sync::Arc;
use std::time::{Duration, Instant};

use tauri::image::Image;
use tauri::menu::{CheckMenuItem, Menu, MenuEvent, MenuItem, PredefinedMenuItem};
use tauri::tray::{MouseButton, MouseButtonState, TrayIcon, TrayIconBuilder, TrayIconEvent};
use tauri::{AppHandle, Manager};

use crate::control::{self, DailyReport, KeywordAlert, PendingRequest};
use crate::i18n::{Lang, Strings};
use crate::sidecar::{Lock, Shared};

const TRAY_ID: &str = "main";
const RENDER_INTERVAL: Duration = Duration::from_millis(500);
/// How often Windows' taskbar colour setting is re-read (it has no change event we receive
/// reliably while all our windows are hidden).
#[cfg(windows)]
const THEME_POLL: Duration = Duration::from_secs(3);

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
    /// The app is locked until it is updated (sidecar.rs).
    pub locked: Option<Lock>,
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
    /// The owner opted in to system notifications (setting `system_notifications`, off by
    /// default). While off, alerts and summaries are dropped and requests are not announced.
    pub notifications: bool,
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
        if self.locked.is_some() || self.already_running {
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

    /// Agents are waiting for the owner's approval.
    pub fn has_pending(&self) -> bool {
        self.sidecar_ready && !self.pending.is_empty()
    }

    /// The icon gets its attention dot only while something needs the owner: a pending
    /// connection request, a lock until the app is updated, the kill switch on, WhatsApp waiting for a QR scan, logged out or
    /// disconnected, or another instance blocking ours. Not while the service starts or
    /// WhatsApp (re)connects, and never just because the app runs.
    pub fn attention(&self) -> bool {
        if self.locked.is_some() || self.already_running {
            return true;
        }
        if !self.sidecar_ready {
            return false;
        }
        self.has_pending()
            || self.kill
            || matches!(
                self.state.as_str(),
                "waiting_qr" | "logged_out" | "disconnected"
            )
    }

    pub fn status_line(&self) -> String {
        let t = self.t();
        match self.locked {
            Some(Lock::UpdateRequired) => return t.update_required.into(),
            Some(Lock::NewerData) => return t.newer_data.into(),
            None => {}
        }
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

/// How the glyph is drawn.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Look {
    /// macOS template image: only the alpha counts; the menu bar colours it.
    Template,
    /// Windows, dark taskbar: white glyph.
    OnDark,
    /// Windows, light taskbar: near-black glyph.
    OnLight,
}

const BLACK: [u8; 3] = [0, 0, 0];
const ON_DARK: [u8; 3] = [255, 255, 255];
const ON_LIGHT: [u8; 3] = [0x1c, 0x1c, 0x1c];
/// Attention dot on Windows (amber, legible on both taskbar colours).
const ATTENTION: [u8; 3] = [0xf5, 0x9e, 0x0b];

/// The look for this platform and, on Windows, the current taskbar colour.
pub fn current_look() -> Look {
    if cfg!(target_os = "macos") {
        Look::Template
    } else if taskbar_is_light() {
        Look::OnLight
    } else {
        Look::OnDark
    }
}

/// Windows "Choose your default Windows mode" = Light (HKCU\...\Themes\Personalize,
/// SystemUsesLightTheme = 1). Dark when unset or unreadable (the Windows 10/11 default).
#[cfg(windows)]
fn taskbar_is_light() -> bool {
    use windows_sys::Win32::System::Registry::{RegGetValueW, HKEY_CURRENT_USER, RRF_RT_REG_DWORD};
    let wide = |s: &str| s.encode_utf16().chain(Some(0)).collect::<Vec<u16>>();
    let key = wide(r"Software\Microsoft\Windows\CurrentVersion\Themes\Personalize");
    let name = wide("SystemUsesLightTheme");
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
    rc == 0 && value == 1
}

#[cfg(not(windows))]
fn taskbar_is_light() -> bool {
    false
}

fn icon(s: IconState, attention: bool, look: Look) -> tauri::Result<Image<'static>> {
    let base = Image::from_bytes(icon_bytes(s))?;
    let (w, h) = (base.width(), base.height());
    let mut rgba = base.rgba().to_vec();
    let dot = match look {
        Look::Template => BLACK,
        Look::OnDark => {
            tint(&mut rgba, ON_DARK);
            ATTENTION
        }
        Look::OnLight => {
            tint(&mut rgba, ON_LIGHT);
            ATTENTION
        }
    };
    if attention {
        badge(&mut rgba, w, h, dot);
    }
    Ok(Image::new_owned(rgba, w, h))
}

/// Paints every pixel `rgb`, keeping its alpha (turns a template glyph into a coloured one).
fn tint(rgba: &mut [u8], rgb: [u8; 3]) {
    for px in rgba.as_chunks_mut::<4>().0 {
        px[..3].copy_from_slice(&rgb);
    }
}

/// Draws the attention dot: a filled `dot`-coloured disc in the top-right corner with a
/// transparent ring around it, so it stays legible over the glyph. In a template image only
/// alpha counts, so there the dot follows the menu bar's colour like the rest of the icon.
fn badge(rgba: &mut [u8], w: u32, h: u32, dot: [u8; 3]) {
    let r = h as f64 * 0.19;
    let ring = r + h as f64 * 0.07;
    let (cx, cy) = (w as f64 - ring, ring);
    for y in 0..h {
        for x in 0..w {
            let d = ((x as f64 + 0.5 - cx).powi(2) + (y as f64 + 0.5 - cy).powi(2)).sqrt();
            let i = ((y * w + x) * 4) as usize;
            if d <= r {
                rgba[i..i + 3].copy_from_slice(&dot);
                rgba[i + 3] = 255;
            } else if d <= ring {
                rgba[i + 3] = 0;
            }
        }
    }
}

fn set_icon(tray: &TrayIcon, img: Image<'_>, look: Look) -> tauri::Result<()> {
    if look == Look::Template {
        tray.set_icon_templated(Some(img))
    } else {
        tray.set_icon(Some(img))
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
    if m.has_pending() {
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
    if m.has_pending() {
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

/// What the icon shows; it is redrawn when this changes.
type IconKey = (IconState, bool, Look);

/// Creates the tray icon and starts the throttled renderer.
pub fn init(app: &AppHandle, shared: Arc<Shared>) -> tauri::Result<()> {
    let snap = shared.tray_snapshot();
    let look = current_look();
    let (menu, state) = (
        build_menu(app, &snap)?,
        (snap.icon_state(), snap.attention(), look),
    );
    let img = icon(state.0, state.1, state.2)?;
    let builder = TrayIconBuilder::with_id(TRAY_ID);
    let builder = if look == Look::Template {
        builder.icon_templated(img)
    } else {
        builder.icon(img)
    };
    builder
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

    // Windows: follow the taskbar colour (light/dark) by redrawing when it changes.
    #[cfg(windows)]
    {
        let shared = shared.clone();
        tauri::async_runtime::spawn(async move {
            let mut look = look;
            loop {
                tokio::time::sleep(THEME_POLL).await;
                let now = current_look();
                if now != look {
                    look = now;
                    shared.dirty.notify_one();
                }
            }
        });
    }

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
    last: &mut Option<IconKey>,
    seen: &mut HashSet<String>,
    notified: &mut HashMap<String, Instant>,
) -> tauri::Result<()> {
    let snap = shared.tray_snapshot(); // lock released here, before any tauri call
    let (menu, state, status) = (
        build_menu(app, &snap)?,
        (snap.icon_state(), snap.attention(), current_look()),
        snap.status_line(),
    );
    tray.set_menu(Some(menu))?;
    tray.set_tooltip(Some(tooltip(&snap)))?;
    // Requests are marked seen and alerts and summaries taken even while notifications are
    // off, so turning them on later does not post a backlog.
    let now = Instant::now();
    let on = snap.notifications;
    for r in new_requests(&snap, seen) {
        if on && may_notify(notified, &r.client_name, now) {
            notify(app, &snap, r);
        }
    }
    for a in shared.take_alerts() {
        if on {
            notify_alert(app, &snap, &a);
        }
    }
    if let Some(r) = shared.take_daily() {
        if on {
            notify_daily(app, &snap, &r);
        }
    }
    if *last != Some(state) {
        set_icon(tray, icon(state.0, state.1, state.2)?, state.2)?;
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
    fn locked_until_updated() {
        for (lock, en, tr) in [
            (
                Lock::UpdateRequired,
                "Update required",
                "Güncelleme zorunlu",
            ),
            (
                Lock::NewerData,
                "A newer version is needed",
                "Daha yeni bir sürüm gerekli",
            ),
        ] {
            let mut m = TrayModel {
                lang: Lang::En,
                locked: Some(lock),
                ..Default::default()
            };
            assert_eq!(m.status_line(), en);
            assert_eq!(m.icon_state(), IconState::Disconnected);
            assert!(m.attention());
            m.lang = Lang::Tr;
            assert_eq!(m.status_line(), tr);
        }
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
            for look in [Look::Template, Look::OnDark, Look::OnLight] {
                assert!(icon(s, false, look).is_ok());
                assert!(icon(s, true, look).is_ok());
            }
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
    fn attention_dot_only_when_the_owner_is_needed() {
        let mut m = TrayModel {
            sidecar_ready: true,
            state: "connected".into(),
            ..Default::default()
        };
        // Connected, nothing pending, kill switch off: no dot, whatever else is set.
        m.monitors = 3;
        m.notifications = true;
        m.alerts.push(KeywordAlert {
            chat: "Ali".into(),
            keyword: "acil".into(),
        });
        m.daily = Some(DailyReport::default());
        assert!(!m.attention());
        // Starting up or (re)connecting is not the owner's business.
        for s in ["connecting", ""] {
            m.state = s.into();
            assert!(!m.attention(), "{s:?}");
        }
        m.sidecar_ready = false;
        m.state = "disconnected".into();
        assert!(!m.attention(), "service starting");
        m.sidecar_ready = true;
        // Each of these needs the owner.
        for s in ["waiting_qr", "logged_out", "disconnected"] {
            m.state = s.into();
            assert!(m.attention(), "{s}");
        }
        m.state = "connected".into();
        m.kill = true;
        assert!(m.attention(), "kill switch on");
        m.kill = false;
        m.pending.push(req("r1", "Codex"));
        assert!(m.attention(), "pending request");
        assert!(m.has_pending());
        m.pending.clear();
        assert!(!m.attention());
        m.already_running = true;
        assert!(m.attention(), "another instance");
        // The tooltip only counts agents when there are some.
        m.already_running = false;
        m.kill = true;
        assert_eq!(tooltip(&m), "Pigeonhole — WhatsApp: Connected");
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
        badge(&mut px, w, h, BLACK);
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

    #[test]
    fn windows_looks_tint_the_glyph_and_colour_the_dot() {
        let (w, h) = (36u32, 36u32);
        let mut px = vec![0u8; (w * h * 4) as usize];
        // A half-transparent black glyph pixel in the bottom-left corner.
        px[((h - 1) * w * 4) as usize..][..4].copy_from_slice(&[0, 0, 0, 128]);
        tint(&mut px, ON_DARK);
        assert_eq!(
            &px[((h - 1) * w * 4) as usize..][..4],
            &[255, 255, 255, 128]
        );
        badge(&mut px, w, h, ATTENTION);
        let ring = h as f64 * 0.26;
        let (cx, cy) = ((w as f64 - ring) as u32, ring as u32);
        assert_eq!(
            &px[((cy * w + cx) * 4) as usize..][..4],
            &[0xf5, 0x9e, 0x0b, 255]
        );
        assert_eq!(current_look() == Look::Template, cfg!(target_os = "macos"));
    }
}
