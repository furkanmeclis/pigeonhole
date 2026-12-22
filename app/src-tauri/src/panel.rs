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
use objc2_app_kit::{NSPanel, NSWindowCollectionBehavior, NSWindowStyleMask};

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
    panel.setLevel(STATUS_WINDOW_LEVEL);
    panel.setCollectionBehavior(
        NSWindowCollectionBehavior::CanJoinAllSpaces
            | NSWindowCollectionBehavior::FullScreenAuxiliary
            | NSWindowCollectionBehavior::Stationary
            | NSWindowCollectionBehavior::IgnoresCycle,
    );
    log::info!("popover: non-activating panel installed");
}

/// Brings the panel to the front on the current space and makes it key, without activating
/// the app. Main thread only.
pub fn show(ns_window: *mut c_void) {
    if MainThreadMarker::new().is_none() || ns_window.is_null() {
        return;
    }
    // SAFETY: the popover's live NSWindow (now our NSPanel subclass), on the main thread.
    let panel = unsafe { &*ns_window.cast::<NSPanel>() };
    panel.orderFrontRegardless();
    panel.makeKeyWindow();
}
