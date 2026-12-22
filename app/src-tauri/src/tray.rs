//! Menu-bar icon. Left click toggles the popover panel (the "tray" webview window, see
//! popover.rs); right click opens a short native menu (open window, kill switch, quit). The
//! menu and tooltip are rebuilt from `TrayModel` whenever it changes, at most twice per second.

use std::sync::Arc;
use std::time::Duration;

use tauri::image::Image;
use tauri::menu::{CheckMenuItem, Menu, MenuEvent, MenuItem, PredefinedMenuItem};
use tauri::tray::{MouseButton, MouseButtonState, TrayIcon, TrayIconBuilder, TrayIconEvent};
use tauri::{AppHandle, Manager};

use crate::control;
use crate::i18n::{Lang, Strings};
use crate::sidecar::Shared;

const TRAY_ID: &str = "main";
const RENDER_INTERVAL: Duration = Duration::from_millis(500);

const ID_KILL: &str = "kill";
const ID_OPEN: &str = "open";
const ID_QUIT: &str = "quit";
const ID_RETRY: &str = "retry";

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

/// Builds the right-click menu from a model snapshot. Must not be called while holding any
/// Shared lock (see the locking rule in sidecar.rs).
fn build_menu(app: &AppHandle, m: &TrayModel) -> tauri::Result<Menu<tauri::Wry>> {
    let t = m.t();
    let menu = Menu::new(app)?;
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
    format!("Pigeonhole — {}", m.status_line())
}

/// Creates the tray icon and starts the throttled renderer.
pub fn init(app: &AppHandle, shared: Arc<Shared>) -> tauri::Result<()> {
    let snap = shared.tray_snapshot();
    let (menu, state) = (build_menu(app, &snap)?, snap.icon_state());
    TrayIconBuilder::with_id(TRAY_ID)
        .icon_templated(icon(state)?)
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
    tray.set_tooltip(Some(tooltip(&snap)))?;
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
            assert!(icon(s).is_ok());
        }
    }
}
