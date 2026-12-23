//! macOS: makes the popover a real menu-bar panel.
//!
//! Tauri creates the popover as an ordinary NSWindow. Showing it meant activating the app
//! (an accessory app's window takes no keyboard focus otherwise), and activating an app whose
//! window may not join a full-screen space makes macOS switch to the Desktop space first: the
//! first click on the menu-bar icon over a full-screen app only switched spaces.
//!
//! Here the window's class is swapped for an NSPanel subclass (the approach of tauri-nspanel)
//! and configured like a status-item panel:
//! - style mask `NonactivatingPanel`: it becomes key (keyboard input works in its text
//!   fields) without activating the app, so no space switch;
//! - `canBecomeKeyWindow` YES (a borderless window says NO by default), `canBecomeMainWindow`
//!   NO;
//! - collection behaviour CanJoinAllSpaces | FullScreenAuxiliary | Stationary | IgnoresCycle:
//!   it appears on the current space, full-screen ones included, stays out of Exposé and
//!   Cmd-` cycling;
//! - window level NSStatusWindowLevel (menu-bar extras), above full-screen windows;
//! - it does not hide on deactivate; it hides when it resigns key (lib.rs, `Focused(false)`).
//!
//! The subclass adds methods, plus byte-sized padding ivars that make its instance size equal
//! to the window's current class (tao's TaoWindow carries ivars after NSWindow's; NSPanel
//! declares none). The padding sits at the same offsets as TaoWindow's ivars, so their bytes
//! stay in place, and objc2's `set_class` size check holds.

use std::ffi::{c_void, CStr, CString};
use std::sync::OnceLock;

use objc2::runtime::{AnyClass, AnyObject, Bool, ClassBuilder, Sel};
use objc2::{sel, ClassType, MainThreadMarker};
use objc2_app_kit::{
    NSPanel, NSWindowCollectionBehavior, NSWindowOcclusionState, NSWindowStyleMask,
};

/// NSStatusWindowLevel (kCGStatusWindowLevel): the level of menu-bar extras.
const STATUS_WINDOW_LEVEL: isize = 25;

const CLASS_NAME: &CStr = c"PigeonholeTrayPanel";

extern "C-unwind" fn yes(_this: &AnyObject, _cmd: Sel) -> Bool {
    Bool::YES
}

extern "C-unwind" fn no(_this: &AnyObject, _cmd: Sel) -> Bool {
    Bool::NO
}

/// The NSPanel subclass, registered once, with an instance size of `instance_size` (the
/// window's current class).
fn panel_class(instance_size: usize) -> &'static AnyClass {
    static CLASS: OnceLock<&'static AnyClass> = OnceLock::new();
    CLASS.get_or_init(|| {
        let Some(mut b) = ClassBuilder::new(CLASS_NAME, NSPanel::class()) else {
            return AnyClass::get(CLASS_NAME).expect("panel class registered");
        };
        // One u8 ivar per missing byte: alignment 1, so they are laid out back to back right
        // after NSPanel's (= NSWindow's) ivars.
        let pad = instance_size.saturating_sub(NSPanel::class().instance_size());
        for i in 0..pad {
            let name = CString::new(format!("pigeonholePad{i}")).expect("ivar name");
            b.add_ivar::<u8>(&name);
        }
        // SAFETY: both selectors take no arguments and return BOOL, as declared by NSWindow.
        unsafe {
            b.add_method(
                sel!(canBecomeKeyWindow),
                yes as extern "C-unwind" fn(_, _) -> _,
            );
            b.add_method(
                sel!(canBecomeMainWindow),
                no as extern "C-unwind" fn(_, _) -> _,
            );
        }
        b.register()
    })
}

/// Turns the popover's `ns_window` (from `WebviewWindow::ns_window`) into the panel described
/// above. Main thread only (Tauri's setup hook).
pub fn install(ns_window: *mut c_void) {
    if MainThreadMarker::new().is_none() {
        log::warn!("panel: not on the main thread");
        return;
    }
    if ns_window.is_null() {
        return;
    }
    // SAFETY: a live NSWindow owned by tao; we are on the main thread. The new class is an
    // NSWindow subclass (via NSPanel) padded to the object's instance size, so the existing
    // object's layout satisfies it.
    let panel = unsafe {
        let obj = &*ns_window.cast::<AnyObject>();
        let class = panel_class(obj.class().instance_size());
        if class.instance_size() != obj.class().instance_size() {
            log::warn!("panel: instance sizes differ; popover left as a plain window");
            return;
        }
        AnyObject::set_class(obj, class);
        &*ns_window.cast::<NSPanel>()
    };
    panel.setStyleMask(panel.styleMask() | NSWindowStyleMask::NonactivatingPanel);
    panel.setFloatingPanel(true);
    panel.setBecomesKeyOnlyIfNeeded(false);
    panel.setHidesOnDeactivate(false);
    join_all_spaces(panel);
    log::info!("popover: non-activating panel installed");
}

/// Puts the panel at the menu-bar level on every space, full-screen ones included.
fn join_all_spaces(panel: &NSPanel) {
    panel.setLevel(STATUS_WINDOW_LEVEL);
    panel.setCollectionBehavior(
        NSWindowCollectionBehavior::CanJoinAllSpaces
            | NSWindowCollectionBehavior::FullScreenAuxiliary
            | NSWindowCollectionBehavior::Stationary
            | NSWindowCollectionBehavior::IgnoresCycle,
    );
}

/// The popover's window as our panel; None off the main thread.
fn panel<'a>(ns_window: *mut c_void) -> Option<&'a NSPanel> {
    if MainThreadMarker::new().is_none() || ns_window.is_null() {
        return None;
    }
    // SAFETY: the popover's live NSWindow (now our NSPanel subclass), which lives as long as
    // the app; we are on the main thread.
    Some(unsafe { &*ns_window.cast::<NSPanel>() })
}

/// Brings the panel to the front on the current space and makes it key, without activating
/// the app. Main thread only.
pub fn show(ns_window: *mut c_void) {
    let Some(panel) = panel(ns_window) else {
        return;
    };
    join_all_spaces(panel);
    panel.orderFrontRegardless();
    panel.makeKeyWindow();
}

/// Whether macOS draws any part of the panel. `isVisible` only says that it was ordered in: it
/// stays true for a panel that is on no visible space or off screen. Updated shortly after
/// the panel is shown, not at once.
pub fn is_drawn(ns_window: *mut c_void) -> bool {
    panel(ns_window).is_some_and(|p| p.occlusionState().contains(NSWindowOcclusionState::Visible))
}

/// Whether the panel has keyboard focus.
pub fn is_key(ns_window: *mut c_void) -> bool {
    panel(ns_window).is_some_and(|p| p.isKeyWindow())
}

/// Takes the panel out, drops its space membership and shows it again on the current space.
pub fn reshow(ns_window: *mut c_void) {
    let Some(panel) = panel(ns_window) else {
        return;
    };
    panel.orderOut(None);
    panel.setCollectionBehavior(
        NSWindowCollectionBehavior::MoveToActiveSpace
            | NSWindowCollectionBehavior::FullScreenAuxiliary,
    );
    show(ns_window);
}

/// Where the panel is, for the log.
pub fn describe(ns_window: *mut c_void) -> String {
    let Some(p) = panel(ns_window) else {
        return "no panel".into();
    };
    let f = p.frame();
    format!(
        "frame {:.0},{:.0} {:.0}x{:.0}, on active space {}, on a screen {}, drawn {}",
        f.origin.x,
        f.origin.y,
        f.size.width,
        f.size.height,
        p.isOnActiveSpace(),
        p.screen().is_some(),
        is_drawn(ns_window),
    )
}
