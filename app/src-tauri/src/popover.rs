//! The menu-bar / system-tray popover: the borderless "tray" webview window (tray.html,
//! declared in tauri.conf.json). A left click on the tray icon shows it next to the icon:
//! under it in the macOS menu bar, above it on a Windows taskbar at the bottom of the screen
//! (beside it when the taskbar is on the left or right, below it when it is at the top). It
//! hides again when it loses focus, on Escape (the page calls `hide_tray`) or on a second click.
//! On macOS the window is a non-activating panel that joins full-screen spaces (panel.rs).

use std::sync::Mutex;
use std::time::{Duration, Instant};

use tauri::{AppHandle, Manager, PhysicalPosition, Rect};

/// Label of the popover window (also the capability scope in capabilities/tray.json).
pub const LABEL: &str = "tray";

/// Logical width of the panel (tauri.conf.json, window "tray").
const WIDTH: f64 = 360.0;
/// Logical height of the panel (tauri.conf.json, window "tray").
const HEIGHT: f64 = 600.0;
/// Logical pixels between the menu bar icon and the panel.
const GAP: f64 = 6.0;
/// Logical pixels the panel keeps from the screen edge.
const MARGIN: f64 = 8.0;
/// Without an icon position (debug start), the panel sits this far below the screen top.
const MENU_BAR: f64 = 30.0;

/// A click on the icon while the panel is open first blurs the panel (which hides it), then
/// arrives as a click; within this window that click must not reopen it.
const REOPEN_GUARD: Duration = Duration::from_millis(350);
/// How long after showing the panel macOS must have drawn it (it normally takes about 30 ms).
#[cfg(target_os = "macos")]
const DRAWN_WITHIN: Duration = Duration::from_millis(300);
static HIDDEN_AT: Mutex<Option<Instant>> = Mutex::new(None);

/// A physical-pixel rectangle.
#[derive(Debug, Clone, Copy, PartialEq)]
pub struct Area {
    pub x: f64,
    pub y: f64,
    pub w: f64,
    pub h: f64,
}

/// The screen edge the tray icon sits on: the macOS menu bar is always at the top; a Windows
/// taskbar can be on any edge.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Edge {
    Top,
    Bottom,
    Left,
    Right,
}

/// The edge of `screen` (the work area, which excludes the taskbar) nearest to the icon. An
/// icon in the taskbar lies outside the work area, so that edge's distance is negative.
pub fn edge_of(icon: Area, screen: Area) -> Edge {
    let (cx, cy) = (icon.x + icon.w / 2.0, icon.y + icon.h / 2.0);
    [
        (Edge::Top, cy - screen.y),
        (Edge::Bottom, screen.y + screen.h - cy),
        (Edge::Left, cx - screen.x),
        (Edge::Right, screen.x + screen.w - cx),
    ]
    .into_iter()
    .min_by(|a, b| a.1.total_cmp(&b.1))
    .map_or(Edge::Top, |(e, _)| e)
}

/// Top-left corner of a panel `width` x `height` logical pixels next to `anchor` (the tray
/// icon) on the `edge` it sits on, kept inside `screen`; without an anchor, in the corner of
/// `screen` at that edge's right end (top right under the menu bar, bottom right above the
/// taskbar). `anchor`, `screen` and the result are physical pixels; `scale` is the target
/// monitor's scale factor, which converts the size, gap and margin (the panel takes that
/// monitor's scale once shown there, whatever screen it was on before).
pub fn place(
    anchor: Option<Area>,
    edge: Edge,
    width: f64,
    height: f64,
    screen: Area,
    scale: f64,
) -> (i32, i32) {
    let (win_w, win_h) = (width * scale, height * scale);
    let (margin, gap) = (MARGIN * scale, GAP * scale);
    let min_x = screen.x + margin;
    let max_x = (screen.x + screen.w - win_w - margin).max(min_x);
    let min_y = screen.y + margin;
    let max_y = (screen.y + screen.h - win_h - margin).max(min_y);
    let (x, y) = match (anchor, edge) {
        (Some(a), Edge::Top) => (
            (a.x + a.w / 2.0 - win_w / 2.0).clamp(min_x, max_x),
            // Below the icon, but never off screen, whatever position the system reports.
            (a.y + a.h + gap).clamp(screen.y, max_y),
        ),
        (Some(a), Edge::Bottom) => (
            (a.x + a.w / 2.0 - win_w / 2.0).clamp(min_x, max_x),
            (a.y - win_h - gap).max(min_y),
        ),
        (Some(a), Edge::Left) => (
            a.x + a.w + gap,
            (a.y + a.h / 2.0 - win_h / 2.0).clamp(min_y, max_y),
        ),
        (Some(a), Edge::Right) => (
            a.x - win_w - gap,
            (a.y + a.h / 2.0 - win_h / 2.0).clamp(min_y, max_y),
        ),
        (None, Edge::Top) => (max_x, screen.y + MENU_BAR * scale),
        (None, _) => (max_x, max_y),
    };
    (x.round() as i32, y.round() as i32)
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

/// The panel lost keyboard focus: hides it, unless it has focus again by now (showing it
/// again in `check_drawn` blurs it for a moment, and that event arrives late).
pub fn blurred(app: &AppHandle) {
    #[cfg(target_os = "macos")]
    if app
        .get_webview_window(LABEL)
        .and_then(|w| w.ns_window().ok())
        .is_some_and(crate::panel::is_key)
    {
        return;
    }
    hide(app);
}

/// Whether the panel is open and the user can see it. On macOS a window can be "visible" and
/// still not be drawn anywhere; a click must then show it, not hide it.
fn is_open(w: &tauri::WebviewWindow) -> bool {
    w.is_visible().unwrap_or(false) && drawn(w)
}

#[cfg(target_os = "macos")]
fn drawn(w: &tauri::WebviewWindow) -> bool {
    w.ns_window().map_or(true, crate::panel::is_drawn)
}

#[cfg(not(target_os = "macos"))]
fn drawn(_: &tauri::WebviewWindow) -> bool {
    true
}

/// Shows the panel (at its default place under the menu bar) and focuses it; never hides it.
/// Used when a notification is clicked.
pub fn show(app: &AppHandle) {
    match app.get_webview_window(LABEL) {
        Some(w) if w.is_visible().unwrap_or(false) => front(&w),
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
    if is_open(&w) {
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
        let rect = |x: i32, y: i32, w: u32, h: u32| Area {
            x: x as f64,
            y: y as f64,
            w: w as f64,
            h: h as f64,
        };
        // macOS: the whole screen, menu bar at the top (as before). Windows: the work area,
        // which leaves out the taskbar, whichever edge it is on.
        let (screen, edge) = if cfg!(target_os = "macos") {
            let screen = rect(
                m.position().x,
                m.position().y,
                m.size().width,
                m.size().height,
            );
            (screen, Edge::Top)
        } else {
            let wa = m.work_area();
            let screen = rect(wa.position.x, wa.position.y, wa.size.width, wa.size.height);
            (screen, anchor.map_or(Edge::Bottom, |a| edge_of(a, screen)))
        };
        let (x, y) = place(anchor, edge, WIDTH, HEIGHT, screen, m.scale_factor());
        let _ = w.set_position(PhysicalPosition::new(x, y));
    }
    front(&w);
}

/// Shows the panel and gives it keyboard focus.
///
/// macOS: the window is a non-activating NSPanel (panel.rs) that joins every space; ordering
/// it front and making it key does not activate the app, which would switch away from a
/// full-screen space. Windows: show and focus as before.
fn front(w: &tauri::WebviewWindow) {
    #[cfg(target_os = "macos")]
    match w.ns_window() {
        Ok(p) => {
            crate::panel::show(p);
            check_drawn(w.clone());
        }
        Err(e) => {
            log::warn!("popover: no NSWindow: {e}");
            let _ = w.show();
        }
    }
    #[cfg(not(target_os = "macos"))]
    {
        let _ = w.show();
        let _ = w.set_focus();
    }
}

/// macOS sometimes orders the panel in and gives it focus without drawing it, and keeps doing
/// so until the app restarts. Checks that a panel just shown is drawn; if not, logs where it
/// is and shows it once more from scratch.
#[cfg(target_os = "macos")]
fn check_drawn(w: tauri::WebviewWindow) {
    tauri::async_runtime::spawn(async move {
        for retry in [true, false] {
            tokio::time::sleep(DRAWN_WITHIN).await;
            let (tx, rx) = tokio::sync::oneshot::channel();
            let w2 = w.clone();
            let _ = w.run_on_main_thread(move || {
                let _ = tx.send(redraw(&w2, retry));
            });
            if !rx.await.unwrap_or(false) {
                return;
            }
        }
    });
}

/// One check of `check_drawn`, on the main thread. True if the panel was shown again.
#[cfg(target_os = "macos")]
fn redraw(w: &tauri::WebviewWindow, retry: bool) -> bool {
    let Ok(p) = w.ns_window() else {
        return false;
    };
    // Closed in the meantime.
    if !w.is_visible().unwrap_or(false) {
        return false;
    }
    if crate::panel::is_drawn(p) {
        if !retry {
            log::info!("popover: drawn after showing it again");
        }
        return false;
    }
    let state = crate::panel::describe(p);
    if retry {
        log::warn!("popover: shown but not drawn ({state}); showing it again");
        crate::panel::reshow(p);
    } else {
        log::error!("popover: still not drawn ({state})");
        // Do not keep the keyboard focus in a panel nobody can see.
        hide(w.app_handle());
    }
    retry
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
        assert_eq!(
            place(Some(icon), Edge::Top, WIDTH, HEIGHT, SCREEN, 2.0),
            (1662, 60)
        );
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
            place(Some(right), Edge::Top, WIDTH, HEIGHT, SCREEN, 2.0),
            (2880 - 720 - 16, 60)
        );
        let left = Area {
            x: 4.0,
            y: 0.0,
            w: 30.0,
            h: 48.0,
        };
        assert_eq!(
            place(Some(left), Edge::Top, WIDTH, HEIGHT, SCREEN, 2.0).0,
            16
        );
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
        assert_eq!(
            place(Some(icon), Edge::Top, WIDTH, HEIGHT, second, 1.0),
            (-368, 30)
        );
    }

    #[test]
    fn kept_on_screen_vertically() {
        // Icon positions far below or above the screen, as for a hidden menu bar.
        let icon = |y| Area {
            x: 2000.0,
            y,
            w: 44.0,
            h: 48.0,
        };
        let y = |a| place(Some(a), Edge::Top, WIDTH, HEIGHT, SCREEN, 2.0).1;
        assert_eq!(y(icon(5000.0)), 1800 - 1200 - 16);
        assert_eq!(y(icon(-5000.0)), 0);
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
        assert_eq!(
            place(Some(retina_icon), Edge::Top, WIDTH, HEIGHT, SCREEN, 2.0).0,
            1020 - 360
        );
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
        assert_eq!(
            place(Some(icon), Edge::Top, WIDTH, HEIGHT, external, 1.0),
            (3810 - 180, 30)
        );
        // Near the right edge of the 1x screen the clamp uses 360 px, not 720.
        let edge = Area {
            x: 4790.0,
            y: 0.0,
            w: 10.0,
            h: 24.0,
        };
        assert_eq!(
            place(Some(edge), Edge::Top, WIDTH, HEIGHT, external, 1.0).0,
            4800 - 360 - 8
        );
    }

    #[test]
    fn top_right_without_an_icon() {
        assert_eq!(
            place(None, Edge::Top, WIDTH, HEIGHT, SCREEN, 2.0),
            (2880 - 720 - 16, 60)
        );
    }

    // Windows: 1920x1080 at 1x, taskbar 48 px at the bottom (work area 1920x1032).
    const WORK: Area = Area {
        x: 0.0,
        y: 0.0,
        w: 1920.0,
        h: 1032.0,
    };

    #[test]
    fn edge_follows_the_taskbar() {
        let icon = |x, y| Area {
            x,
            y,
            w: 24.0,
            h: 40.0,
        };
        assert_eq!(edge_of(icon(1700.0, 1036.0), WORK), Edge::Bottom);
        // Taskbar on the right: work area 1872 wide, icons in a column.
        let right = Area {
            w: 1872.0,
            h: 1080.0,
            ..WORK
        };
        assert_eq!(edge_of(icon(1884.0, 900.0), right), Edge::Right);
        // Taskbar on the left: work area starts at x = 48.
        let left = Area {
            x: 48.0,
            w: 1872.0,
            h: 1080.0,
            ..WORK
        };
        assert_eq!(edge_of(icon(12.0, 900.0), left), Edge::Left);
        // Taskbar at the top: work area starts at y = 48.
        let top = Area { y: 48.0, ..WORK };
        assert_eq!(edge_of(icon(1700.0, 4.0), top), Edge::Top);
    }

    #[test]
    fn above_a_bottom_taskbar() {
        let icon = Area {
            x: 1700.0,
            y: 1036.0,
            w: 24.0,
            h: 40.0,
        };
        // Centred on the icon, its bottom GAP above the icon's top.
        assert_eq!(
            place(Some(icon), Edge::Bottom, WIDTH, HEIGHT, WORK, 1.0),
            (1712 - 180, 1036 - 600 - 6)
        );
        // Near the right edge it is kept on screen.
        let corner = Area { x: 1890.0, ..icon };
        assert_eq!(
            place(Some(corner), Edge::Bottom, WIDTH, HEIGHT, WORK, 1.0).0,
            1920 - 360 - 8
        );
        // At 150 % the panel is 540 x 900 physical pixels.
        let big = Area {
            x: 0.0,
            y: 0.0,
            w: 2880.0,
            h: 1548.0,
        };
        let icon = Area {
            x: 2500.0,
            y: 1554.0,
            w: 36.0,
            h: 60.0,
        };
        assert_eq!(
            place(Some(icon), Edge::Bottom, WIDTH, HEIGHT, big, 1.5),
            (2518 - 270, 1554 - 900 - 9)
        );
    }

    #[test]
    fn beside_a_side_taskbar() {
        let right = Area {
            w: 1872.0,
            h: 1080.0,
            ..WORK
        };
        let icon = Area {
            x: 1884.0,
            y: 900.0,
            w: 24.0,
            h: 40.0,
        };
        // Left of the icon, vertically centred but kept on screen.
        assert_eq!(
            place(Some(icon), Edge::Right, WIDTH, HEIGHT, right, 1.0),
            (1884 - 360 - 6, 1080 - 600 - 8)
        );
        let left = Area {
            x: 48.0,
            w: 1872.0,
            h: 1080.0,
            ..WORK
        };
        // Right of the icon; near the top it is kept MARGIN below the screen's top.
        let icon = Area {
            x: 12.0,
            y: 100.0,
            w: 24.0,
            h: 40.0,
        };
        assert_eq!(
            place(Some(icon), Edge::Left, WIDTH, HEIGHT, left, 1.0),
            (12 + 24 + 6, 8)
        );
    }

    #[test]
    fn bottom_right_without_an_icon_on_windows() {
        assert_eq!(
            place(None, Edge::Bottom, WIDTH, HEIGHT, WORK, 1.0),
            (1920 - 360 - 8, 1032 - 600 - 8)
        );
    }
}
