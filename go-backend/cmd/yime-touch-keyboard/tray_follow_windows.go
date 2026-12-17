//go:build windows && (amd64 || arm64)

package main

import (
	"time"
	"unsafe"

	"github.com/tsaanghwang/Yime/go-backend/internal/installed18uidentity"
)

// A language ID alone cannot distinguish two Chinese input processors.
// Look only at the dedicated endpoint's message window on the focused
// thread. This hint affects display only. It must never authorize a bind,
// an edit, or a change to the system's selected input method.
func trayProfileHint(target hostTarget) (selected, known bool) {
	if target.Thread == 0 || target.Process == 0 {
		return false, false
	}
	const messageOnly = ^uintptr(2) // HWND_MESSAGE
	// A matching endpoint with an unreadable hint is inconclusive.
	missingHint := false
	var after uintptr
	class := str("Yime18uFrontendThread.v1")
	prop := str(installed18uidentity.FrontendPrefix + "TrayFocus")
	for i := 0; i < 256; i++ {
		h, _, _ := U("FindWindowExW").Call(messageOnly, after, uintptr(unsafe.Pointer(class)), 0)
		if h == 0 {
			// Deactivation destroys the endpoint.
			return false, !missingHint
		}
		after = h
		var pid uint32
		thread, _, _ := U("GetWindowThreadProcessId").Call(h, uintptr(unsafe.Pointer(&pid)))
		if pid != target.Process || uint32(thread) != target.Thread {
			continue
		}
		value, _, _ := U("GetPropW").Call(h, uintptr(unsafe.Pointer(prop)))
		if value == 1 || value == 2 {
			return value == 1, true
		}
		missingHint = true
	}
	return false, false
}

func (a *ui) followTrayProfile(now time.Time, selected, known bool) {
	t := a.tray
	if !known || t.menu || a.hostBusy || t.visibility == trayUserHidden || a.autoMinimized && t.visibility == trayVisible {
		t.awaySince = time.Time{}
		return
	}
	if selected {
		if t.visibility == trayProfileHidden {
			a.showKeyboard()
		}
		t.following = true
		t.awaySince = time.Time{}
		return
	}
	// Never hide a manually opened keyboard waiting for its first activation.
	// Ignore transients while the input switcher or a settings panel is open.
	if !t.following || t.visibility != trayVisible || a.touchHelpOpen || a.touchSettingsOpen || a.calibrationOpen || a.diagnosticOpen || a.host != nil && a.host.blocked {
		t.awaySince = time.Time{}
		return
	}
	if t.awaySince.IsZero() {
		t.awaySince = now
		return
	}
	if now.Sub(t.awaySince) >= 500*time.Millisecond {
		a.hideKeyboard(trayProfileHidden)
	}
}

func (a *ui) refreshTray() {
	t := a.tray
	if !t.register(a.h) && t.visibility != trayVisible {
		// Explorer may still be starting. Keep an accessible taskbar button.
		t.visibility = trayVisible
		a.minimize()
	}
}

func (a *ui) pollTray(now time.Time) {
	t := a.tray
	if t == nil || t.menu || a.hostBusy {
		return
	}
	if !t.registered && now.After(t.retryAfter) {
		a.refreshTray()
	}
	if t.reopen != 0 {
		if result, _, _ := k32.NewProc("WaitForSingleObject").Call(t.reopen, 0); result == 0 {
			a.showKeyboard()
			return
		}
	}
	if a.follow == nil || !t.registered || t.visibility == trayUserHidden {
		return
	}
	target := a.host.current()
	selected, known := trayProfileHint(target)
	a.followTrayProfile(now, selected, known && target == a.host.current())
}
