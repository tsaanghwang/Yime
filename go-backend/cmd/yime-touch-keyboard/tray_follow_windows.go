//go:build windows && (amd64 || arm64)

package main

import (
	"time"
	"unsafe"

	"github.com/tsaanghwang/Yime/go-backend/internal/installed18uidentity"
)

// Display identity only. Never retain the focus control, edit ticket or TSF
// context here. A reopened window or a reactivated TIP starts a new visit.
type trayActivation struct {
	window, endpoint uintptr
	process, thread  uint32
}

// A language ID alone cannot distinguish two Chinese input processors.
// Look only at the dedicated endpoint's message window on the focused
// thread. This hint affects display only. It must never authorize a bind,
// an edit, or a change to the system's selected input method.
func trayProfileHint(target hostTarget) (activation trayActivation, known bool) {
	if target.Thread == 0 || target.Process == 0 {
		return trayActivation{}, false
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
			return trayActivation{}, !missingHint
		}
		after = h
		var pid uint32
		thread, _, _ := U("GetWindowThreadProcessId").Call(h, uintptr(unsafe.Pointer(&pid)))
		if pid != target.Process || uint32(thread) != target.Thread {
			continue
		}
		value, _, _ := U("GetPropW").Call(h, uintptr(unsafe.Pointer(prop)))
		if value == 1 {
			return trayActivation{target.Window, h, pid, uint32(thread)}, true
		}
		if value == 2 {
			return trayActivation{}, true
		}
		missingHint = true
	}
	return trayActivation{}, false
}

func (a *ui) followTrayProfile(now time.Time, current trayActivation, known bool) {
	t := a.tray
	if !known || t.menu || a.hostBusy || a.autoMinimized && t.visibility == trayVisible {
		t.awaySince = time.Time{}
		return
	}
	if current.endpoint != 0 {
		// A quick manual hide can beat the first profile poll after show.
		// Learn that visit without reopening; only a later change may show it.
		if t.visibility == trayProfileHidden || t.visibility == trayUserHidden && t.following && current != t.lastActive {
			a.showKeyboard()
		}
		t.lastActive = current
		t.following = true
		t.awaySince = time.Time{}
		return
	}
	// A close suppresses only this visit. Keep polling while hidden. After a
	// sustained switch away, even a reused endpoint can display the keyboard.
	if t.visibility == trayUserHidden {
		// No visit can have ended before the first positive hint after show.
		if !t.following {
			t.awaySince = time.Time{}
			return
		}
		if t.awaySince.IsZero() {
			t.awaySince = now
		} else if now.Sub(t.awaySince) >= 500*time.Millisecond {
			t.visibility = trayProfileHidden
			t.lastActive = trayActivation{}
			t.awaySince = time.Time{}
		}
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
	if a.follow == nil || !t.registered {
		return
	}
	target := a.host.current()
	// Explorer can hold focus after the click. Its lack of an endpoint
	// says nothing about whether the user left the hidden editor.
	if t.visibility == trayUserHidden && (traySurface(target.Window) || traySurface(target.Focus)) {
		a.followTrayProfile(now, trayActivation{}, false)
		return
	}
	activation, known := trayProfileHint(target)
	a.followTrayProfile(now, activation, known && target == a.host.current())
}
