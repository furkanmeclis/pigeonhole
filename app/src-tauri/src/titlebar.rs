//! Double-click on the main window's title bar, done the way a native Mac window does it.
//!
//! With the macOS "Double-click a window's title bar to" setting on Zoom or Fill (the default
//! when unset), AppKit filled the screen on the first double-click but did not restore the
//! window on the second one for this accessory (menu-bar) app. We therefore handle the
//! double-click ourselves: an AppKit local event monitor takes double-clicks in the main
//! window's title bar (not on the traffic-light buttons) and
//!
//! - Zoom / Fill / unset: toggles between the screen's visible frame and the frame the window
//!   had before (restored exactly, position included);
//! - Minimize: minimizes the window;
//! - No Action: does nothing.
//!
//! In full screen the event passes through untouched (AppKit handles it).
//!
//! Only the window passed to [`install`] is affected; the menu-bar popover has no title bar
//! and is never zoomed.

/// A window frame in screen points (AppKit coordinates).
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Rect {
    pub x: f64,
    pub y: f64,
    pub w: f64,
    pub h: f64,
}

/// What a title-bar double-click does (the system setting `AppleActionOnDoubleClick`).
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Action {
    Zoom,
    Minimize,
    Nothing,
}

/// Maps the `AppleActionOnDoubleClick` value to an action. Unset, "Maximize" (Zoom) and
/// "Fill" all zoom.
pub fn action_for(pref: Option<&str>) -> Action {
    match pref {
        Some("Minimize") => Action::Minimize,
        Some("None") => Action::Nothing,
        _ => Action::Zoom,
    }
}

/// Whether the monitor takes a click: a double-click in the title bar of a window that is not
/// in full screen (there AppKit's own title-bar handling applies).
pub fn takes_double_click(full_screen: bool, click_count: isize, in_title_bar: bool) -> bool {
    !full_screen && click_count == 2 && in_title_bar
}

/// Within a couple of points: AppKit rounds frames.
fn near(a: Rect, b: Rect) -> bool {
    const EPS: f64 = 2.0;
    (a.x - b.x).abs() <= EPS
        && (a.y - b.y).abs() <= EPS
        && (a.w - b.w).abs() <= EPS
        && (a.h - b.h).abs() <= EPS
}

/// The zoom toggle. Given the current frame, the screen's visible frame and the frame saved
/// by the previous zoom, returns the new frame and what to remember for the next toggle.
///
/// A zoomed window goes back to the saved frame; with nothing saved (it was opened or resized
/// to fill the screen) it shrinks to a default size centred on the screen.
pub fn toggle(
    current: Rect,
    visible: Rect,
    saved: Option<Rect>,
    default: (f64, f64),
) -> (Rect, Option<Rect>) {
    if near(current, visible) {
        let back = saved.filter(|s| !near(*s, visible)).unwrap_or_else(|| {
            let (w, h) = (default.0.min(visible.w), default.1.min(visible.h));
            Rect {
                x: visible.x + (visible.w - w) / 2.0,
                y: visible.y + (visible.h - h) / 2.0,
                w,
                h,
            }
        });
        (back, None)
    } else {
        (visible, Some(current))
    }
}

#[cfg(target_os = "macos")]
pub use mac::install;

#[cfg(target_os = "macos")]
mod mac {
    use std::cell::Cell;
    use std::ptr::NonNull;

    use block2::RcBlock;
    use objc2::rc::Retained;
    use objc2::MainThreadMarker;
    use objc2_app_kit::{
        NSEvent, NSEventMask, NSEventType, NSWindow, NSWindowButton, NSWindowStyleMask,
    };
    use objc2_foundation::{ns_string, NSPoint, NSRect, NSSize, NSUserDefaults};

    use super::{action_for, takes_double_click, toggle, Action, Rect};

    thread_local! {
        /// The frame before the last zoom (main thread only, like every AppKit call here).
        static SAVED: Cell<Option<Rect>> = const { Cell::new(None) };
    }

    fn rect(r: NSRect) -> Rect {
        Rect {
            x: r.origin.x,
            y: r.origin.y,
            w: r.size.width,
            h: r.size.height,
        }
    }

    fn ns(r: Rect) -> NSRect {
        NSRect::new(NSPoint::new(r.x, r.y), NSSize::new(r.w, r.h))
    }

    /// Whether a window-local point lies in the title bar but not on a traffic-light button.
    fn in_title_bar(win: &NSWindow, p: NSPoint) -> bool {
        let content = win.contentLayoutRect();
        if p.y < content.origin.y + content.size.height {
            return false;
        }
        // The buttons sit at the left of the title bar; their frames are in title-bar view
        // coordinates, whose x axis matches the window's.
        let buttons_end = [
            NSWindowButton::CloseButton,
            NSWindowButton::MiniaturizeButton,
            NSWindowButton::ZoomButton,
        ]
        .iter()
        .filter_map(|b| win.standardWindowButton(*b))
        .map(|b| {
            let f = b.frame();
            f.origin.x + f.size.width
        })
        .fold(0.0_f64, f64::max);
        p.x > buttons_end + 4.0
    }

    fn handle(win: &NSWindow) {
        let defaults = NSUserDefaults::standardUserDefaults();
        let pref = defaults
            .stringForKey(ns_string!("AppleActionOnDoubleClick"))
            .map(|s| s.to_string());
        let action = action_for(pref.as_deref());
        log::debug!("titlebar: double-click ({pref:?}) -> {action:?}");
        match action {
            Action::Nothing => {}
            Action::Minimize => win.miniaturize(None),
            Action::Zoom => {
                let Some(screen) = win.screen() else { return };
                let (frame, saved) = toggle(
                    rect(win.frame()),
                    rect(screen.visibleFrame()),
                    SAVED.with(Cell::get),
                    (960.0, 680.0),
                );
                SAVED.with(|s| s.set(saved));
                win.setFrame_display_animate(ns(frame), true, true);
            }
        }
    }

    /// Installs the double-click handler for `ns_window` (from `WebviewWindow::ns_window`).
    /// Must run on the main thread. The monitor lives as long as the app.
    pub fn install(ns_window: *mut std::ffi::c_void) {
        let Some(_mtm) = MainThreadMarker::new() else {
            log::warn!("titlebar: not on the main thread; double-click handler not installed");
            return;
        };
        // SAFETY: tauri hands out the window's live NSWindow pointer; it is retained here.
        let Some(win) = (unsafe { Retained::retain(ns_window.cast::<NSWindow>()) }) else {
            return;
        };
        let number = win.windowNumber();
        let block = RcBlock::new(move |ev: NonNull<NSEvent>| -> *mut NSEvent {
            // SAFETY: AppKit passes a valid event for the duration of the call.
            let e = unsafe { ev.as_ref() };
            let ty = e.r#type();
            if e.windowNumber() != number
                || !(ty == NSEventType::LeftMouseDown || ty == NSEventType::LeftMouseUp)
                || !takes_double_click(
                    win.styleMask().contains(NSWindowStyleMask::FullScreen),
                    e.clickCount(),
                    in_title_bar(&win, e.locationInWindow()),
                )
            {
                return ev.as_ptr();
            }
            // Act on mouse-up like AppKit; swallow both halves so AppKit does not also zoom.
            if ty == NSEventType::LeftMouseUp {
                handle(&win);
            }
            std::ptr::null_mut()
        });
        let mask = NSEventMask::LeftMouseDown | NSEventMask::LeftMouseUp;
        // SAFETY: the block returns the event it was given or null, as required.
        let monitor =
            unsafe { NSEvent::addLocalMonitorForEventsMatchingMask_handler(mask, &block) };
        // Keep the monitor for the app's lifetime (removing it is never needed).
        std::mem::forget(monitor);
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    const SCREEN: Rect = Rect {
        x: 0.0,
        y: 0.0,
        w: 1512.0,
        h: 944.0,
    };
    const DEF: (f64, f64) = (960.0, 680.0);

    #[test]
    fn only_title_bar_double_clicks_outside_full_screen_are_taken() {
        assert!(takes_double_click(false, 2, true));
        assert!(
            !takes_double_click(true, 2, true),
            "full screen: AppKit handles it"
        );
        assert!(!takes_double_click(false, 1, true));
        assert!(!takes_double_click(false, 3, true));
        assert!(!takes_double_click(false, 2, false));
    }

    #[test]
    fn action_follows_the_system_setting() {
        assert_eq!(action_for(None), Action::Zoom);
        assert_eq!(action_for(Some("Maximize")), Action::Zoom);
        assert_eq!(action_for(Some("Fill")), Action::Zoom);
        assert_eq!(action_for(Some("Minimize")), Action::Minimize);
        assert_eq!(action_for(Some("None")), Action::Nothing);
    }

    #[test]
    fn double_click_twice_restores_size_and_position() {
        let start = Rect {
            x: 200.0,
            y: 120.0,
            w: 960.0,
            h: 680.0,
        };
        let (zoomed, saved) = toggle(start, SCREEN, None, DEF);
        assert_eq!(zoomed, SCREEN);
        assert_eq!(saved, Some(start));
        let (back, saved) = toggle(zoomed, SCREEN, saved, DEF);
        assert_eq!(back, start);
        assert_eq!(saved, None);
        // And again: zoom/restore keeps alternating.
        let (z2, s2) = toggle(back, SCREEN, saved, DEF);
        assert_eq!((z2, s2), (SCREEN, Some(start)));
    }

    #[test]
    fn rounding_still_counts_as_zoomed() {
        let almost = Rect {
            x: 0.5,
            y: 1.0,
            w: 1511.0,
            h: 943.5,
        };
        let saved = Rect {
            x: 10.0,
            y: 10.0,
            w: 800.0,
            h: 600.0,
        };
        assert_eq!(toggle(almost, SCREEN, Some(saved), DEF).0, saved);
    }

    #[test]
    fn zoomed_without_a_saved_frame_shrinks_to_default_centred() {
        let (back, saved) = toggle(SCREEN, SCREEN, None, DEF);
        assert_eq!(
            back,
            Rect {
                x: 276.0,
                y: 132.0,
                w: 960.0,
                h: 680.0
            }
        );
        assert_eq!(saved, None);
        // A saved frame equal to the screen is useless too.
        assert_eq!(toggle(SCREEN, SCREEN, Some(SCREEN), DEF).0, back);
    }

    #[test]
    fn a_resized_window_zooms_again_instead_of_restoring() {
        let resized = Rect {
            x: 0.0,
            y: 0.0,
            w: 1200.0,
            h: 944.0,
        };
        let old = Rect {
            x: 5.0,
            y: 5.0,
            w: 700.0,
            h: 500.0,
        };
        assert_eq!(
            toggle(resized, SCREEN, Some(old), DEF),
            (SCREEN, Some(resized))
        );
    }
}
