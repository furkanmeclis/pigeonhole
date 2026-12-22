//! The menu-bar popover: the borderless "tray" webview window (tray.html, declared in
//! tauri.conf.json). A left click on the tray icon shows it centred under the icon; it hides
//! again when it loses focus, on Escape (the page calls `hide_tray`) or on a second click.

use std::sync::Mutex;
use std::time::{Duration, Instant};

use tauri::{AppHandle, Manager, PhysicalPosition, Rect};

/// Label of the popover window (also the capability scope in capabilities/tray.json).
pub const LABEL: &str = "tray";

/// Logical width of the panel (tauri.conf.json, window "tray").
const WIDTH: f64 = 360.0;
/// Logical pixels between the menu bar icon and the panel.
const GAP: f64 = 6.0;
/// Logical pixels the panel keeps from the screen edge.
const MARGIN: f64 = 8.0;
/// Without an icon position (debug start), the panel sits this far below the screen top.
const MENU_BAR: f64 = 30.0;

/// A click on the icon while the panel is open first blurs the panel (which hides it), then
/// arrives as a click; within this window that click must not reopen it.
const REOPEN_GUARD: Duration = Duration::from_millis(350);
static HIDDEN_AT: Mutex<Option<Instant>> = Mutex::new(None);

/// A physical-pixel rectangle.
#[derive(Debug, Clone, Copy, PartialEq)]
pub struct Area {
    pub x: f64,
    pub y: f64,
    pub w: f64,
    pub h: f64,
}

/// Top-left corner of a panel `width` logical pixels wide: centred under `anchor` (the tray
/// icon) and kept inside `screen`, or at the top-right of `screen` without an anchor. `anchor`,
/// `screen` and the result are physical pixels; `scale` is the target monitor's scale factor,
/// which converts the width, gap and margin (the panel takes that monitor's scale once shown
/// there, whatever screen it was on before).
pub fn place(anchor: Option<Area>, width: f64, screen: Area, scale: f64) -> (i32, i32) {
    let win_w = width * scale;
    let margin = MARGIN * scale;
    let (x, y) = match anchor {
        Some(a) => (a.x + a.w / 2.0 - win_w / 2.0, a.y + a.h + GAP * scale),
        None => (
            screen.x + screen.w - win_w - margin,
            screen.y + MENU_BAR * scale,
        ),
    };
    let min_x = screen.x + margin;
    let max_x = (screen.x + screen.w - win_w - margin).max(min_x);
    (x.clamp(min_x, max_x).round() as i32, y.round() as i32)
}

/// Debug builds only: PIGEONHOLE_DEV_SHOW_TRAY=pin opens the panel at start and keeps it open
/// when it loses focus (screenshots).
pub fn pinned() -> bool {
    cfg!(debug_assertions) && std::env::var("PIGEONHOLE_DEV_SHOW_TRAY").as_deref() == Ok("pin")
}

/// Hides the panel (focus lost, Escape, or an action that opens the main window).
pub fn hide(app: &AppHandle) {
    if let Some(w) = app.get_webview_window(LABEL) {
        let _ = w.hide();
    }
    *HIDDEN_AT.lock().unwrap_or_else(|e| e.into_inner()) = Some(Instant::now());
}

/// Shows the panel (at its default place under the menu bar) and focuses it; never hides it.
/// Used when a notification is clicked.
pub fn show(app: &AppHandle) {
    match app.get_webview_window(LABEL) {
        Some(w) if w.is_visible().unwrap_or(false) => {
            #[cfg(target_os = "macos")]
            let _ = app.show();
            let _ = w.set_focus();
        }
        Some(_) => toggle(app, None),
        None => log::warn!("popover window missing"),
    }
}

/// Shows the panel under `anchor`, or hides it if it is open.
pub fn toggle(app: &AppHandle, anchor: Option<Rect>) {
    let Some(w) = app.get_webview_window(LABEL) else {
        log::warn!("popover window missing");
        return;
    };
    if w.is_visible().unwrap_or(false) {
        hide(app);
        return;
    }
    let recently_hidden = HIDDEN_AT
        .lock()
        .unwrap_or_else(|e| e.into_inner())
        .is_some_and(|t| t.elapsed() < REOPEN_GUARD);
    if recently_hidden && anchor.is_some() {
        return;
    }

    let scale = w.scale_factor().unwrap_or(1.0);
    let anchor = anchor.map(|r| {
        let p = r.position.to_physical::<f64>(scale);
        let s = r.size.to_physical::<f64>(scale);
        Area {
            x: p.x,
            y: p.y,
            w: s.width,
            h: s.height,
        }
    });
    let monitor = match anchor {
        Some(a) => app.monitor_from_point(a.x, a.y).ok().flatten(),
        None => None,
    }
    .or_else(|| app.primary_monitor().ok().flatten());
    if let Some(m) = monitor {
        let screen = Area {
            x: m.position().x as f64,
            y: m.position().y as f64,
            w: m.size().width as f64,
            h: m.size().height as f64,
        };
        let (x, y) = place(anchor, WIDTH, screen, m.scale_factor());
        let _ = w.set_position(PhysicalPosition::new(x, y));
    }
    // An accessory app (no Dock icon) must be activated for its window to take focus.
    #[cfg(target_os = "macos")]
    let _ = app.show();
    let _ = w.show();
    let _ = w.set_focus();
}

#[cfg(test)]
mod tests {
    use super::*;

    const SCREEN: Area = Area {
        x: 0.0,
        y: 0.0,
        w: 2880.0,
        h: 1800.0,
    };

    #[test]
    fn centred_under_the_icon() {
        let icon = Area {
            x: 2000.0,
            y: 0.0,
            w: 44.0,
            h: 48.0,
        };
        // 360 pt wide panel at 2x = 720 px; gap 6 pt = 12 px.
        assert_eq!(place(Some(icon), WIDTH, SCREEN, 2.0), (1662, 60));
    }

    #[test]
    fn kept_on_screen() {
        let right = Area {
            x: 2850.0,
            y: 0.0,
            w: 30.0,
            h: 48.0,
        };
        assert_eq!(
            place(Some(right), WIDTH, SCREEN, 2.0),
            (2880 - 720 - 16, 60)
        );
        let left = Area {
            x: 4.0,
            y: 0.0,
            w: 30.0,
            h: 48.0,
        };
        assert_eq!(place(Some(left), WIDTH, SCREEN, 2.0).0, 16);
        // A second screen to the left of the main one (negative coordinates).
        let second = Area {
            x: -1920.0,
            y: 0.0,
            w: 1920.0,
            h: 1080.0,
        };
        let icon = Area {
            x: -40.0,
            y: 0.0,
            w: 30.0,
            h: 24.0,
        };
        assert_eq!(place(Some(icon), WIDTH, second, 1.0), (-368, 30));
    }

    #[test]
    fn width_follows_the_target_monitor_scale() {
        // Same logical panel: 720 px wide on a 2x screen, 360 px on a 1x screen beside it.
        let retina_icon = Area {
            x: 1000.0,
            y: 0.0,
            w: 40.0,
            h: 48.0,
        };
        assert_eq!(place(Some(retina_icon), WIDTH, SCREEN, 2.0).0, 1020 - 360);
        let external = Area {
            x: 2880.0,
            y: 0.0,
            w: 1920.0,
            h: 1080.0,
        };
        let icon = Area {
            x: 3800.0,
            y: 0.0,
            w: 20.0,
            h: 24.0,
        };
        assert_eq!(place(Some(icon), WIDTH, external, 1.0), (3810 - 180, 30));
        // Near the right edge of the 1x screen the clamp uses 360 px, not 720.
        let edge = Area {
            x: 4790.0,
            y: 0.0,
            w: 10.0,
            h: 24.0,
        };
        assert_eq!(place(Some(edge), WIDTH, external, 1.0).0, 4800 - 360 - 8);
    }

    #[test]
    fn top_right_without_an_icon() {
        assert_eq!(place(None, WIDTH, SCREEN, 2.0), (2880 - 720 - 16, 60));
    }
}
