//go:build windows && (amd64 || arm64)

package main

import (
	"fmt"
	"syscall"
	"time"
	"unsafe"

	"github.com/tsaanghwang/Yime/go-backend/internal/installed18uidentity"
)

const (
	wmTray         = 0x8042
	trayIconID     = 1
	trayToggle     = 1
	trayQuit       = 2
	trayDock       = 3
	scQuitKeyboard = 0x1ee0 // WM_SYSCOMMAND reserves the low four bits.
	nimAdd         = 0
	nimModify      = 1
	nimDelete      = 2
	nimSetVersion  = 4
)

var notifyIcon = syscall.NewLazyDLL("shell32.dll").NewProc("Shell_NotifyIconW")

// NOTIFYICONDATAW on both supported 64-bit Windows hosts.
type trayIconData struct {
	Size                uint32
	Window              uintptr
	ID, Flags, Callback uint32
	Icon                uintptr
	Tip                 [128]uint16
	State, StateMask    uint32
	Info                [256]uint16
	Version             uint32
	Title               [64]uint16
	InfoFlags           uint32
	GUID                syscall.GUID
	BalloonIcon         uintptr
}

type trayVisibility uint8

const (
	trayVisible trayVisibility = iota
	trayUserHidden
	trayProfileHidden
)

// Owned only by the window thread. An explicit hide lasts for the current
// activation. No tray message may acknowledge an uncertain edit or restore a lease.
type keyboardTray struct {
	activate                   func() error
	activationFailed           bool
	preview56                  bool
	icon, reopen               uintptr
	created                    uint32
	registered, version4, menu bool
	visibility                 trayVisibility
	lastPaneSignal             uintptr
	following                  bool
	lastActive                 trayActivation
	awaySince, retryAfter      time.Time
	notify                     func(uintptr, *trayIconData) bool
}

func shellNotify(op uintptr, d *trayIconData) bool {
	ok, _, _ := notifyIcon.Call(op, uintptr(unsafe.Pointer(d)))
	return ok != 0
}

// A second launch asks the running frontend to show itself. The auto-reset
// event carries no input, window handles or session state.
func acquireTray() (*keyboardTray, error) {
	return openTrayEvent("Local\\" + installed18uidentity.FrontendPrefix + "ShowKeyboard")
}

func openTrayEvent(event string) (*keyboardTray, error) {
	name := str(event)
	h, _, err := k32.NewProc("CreateEventW").Call(0, 0, 0, uintptr(unsafe.Pointer(name)))
	if h == 0 {
		return nil, fmt.Errorf("keyboard instance event: %w", err)
	}
	if err == syscall.ERROR_ALREADY_EXISTS {
		defer k32.NewProc("CloseHandle").Call(h)
		if ok, _, e := k32.NewProc("SetEvent").Call(h); ok == 0 {
			return nil, fmt.Errorf("restore keyboard: %w", e)
		}
		return nil, nil
	}
	return &keyboardTray{reopen: h, notify: shellNotify}, nil
}

func keyboardIcon() uintptr {
	// Opaque teal keyboard, with transparent corners and white key legends.
	var mask [32 * 4]byte
	var pixels [32 * 32]uint32
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			if y < 4 || y >= 28 || x < 1 || x >= 31 || ((x < 3 || x >= 29) && (y < 6 || y >= 26)) {
				mask[y*4+x/8] |= 0x80 >> uint(x%8)
				continue
			}
			color := uint32(0xff08685b)
			if (y >= 9 && y < 17 && (y-9)%5 < 3 && x >= 4 && x < 28 && (x-4)%5 < 4) || (y >= 20 && y < 23 && x >= 8 && x < 24) {
				color = 0xffffffff
			}
			pixels[y*32+x] = color
		}
	}
	icon, _, _ := U("CreateIcon").Call(0, 32, 32, 1, 32, uintptr(unsafe.Pointer(&mask)), uintptr(unsafe.Pointer(&pixels)))
	return icon
}

func (t *keyboardTray) data(h uintptr) trayIconData {
	d := trayIconData{Window: h, ID: trayIconID, Flags: 1 | 2 | 4 | 0x80, Callback: wmTray, Icon: t.icon} // MESSAGE | ICON | TIP | SHOWTIP
	d.Size = uint32(unsafe.Sizeof(d))
	tip := "音元拼音 · 单击收起或启用音元，右键退出"
	if t.preview56 {
		tip = "音元拼音（56键触摸盘） · 本地试按（单击显示或收起，右键退出）"
	}
	copy(d.Tip[:], syscall.StringToUTF16(tip))
	return d
}

func (t *keyboardTray) register(h uintptr) bool {
	if t.icon == 0 {
		t.icon = keyboardIcon()
	}
	d := t.data(h)
	t.registered = t.icon != 0 && (t.notify(nimAdd, &d) || t.notify(nimModify, &d))
	t.version4 = false
	if t.registered {
		d.Version = 4
		t.version4 = t.notify(nimSetVersion, &d)
	} else {
		t.retryAfter = time.Now().Add(2 * time.Second)
	}
	return t.registered
}

func (t *keyboardTray) remove(h uintptr) {
	if t.registered {
		d := t.data(h)
		t.notify(nimDelete, &d)
		t.registered = false
	}
	if t.icon != 0 {
		U("DestroyIcon").Call(t.icon)
		t.icon = 0
	}
}

func (a *ui) showKeyboard() {
	if t := a.tray; t != nil {
		t.visibility = trayVisible
		t.following = false
		t.awaySince = time.Time{}
	}
	// SW_HIDE -> SW_SHOWNOACTIVATE need not generate WM_SIZE.
	a.autoMinimized = false
	a.soundSuspended = false
	U("ShowWindow").Call(a.h, 4)
	if a.soundWindowReady {
		a.ensureKeySound()
	}
	a.invalidate()
}

func (a *ui) hideKeyboard(reason trayVisibility) {
	t := a.tray
	if t == nil {
		a.minimize()
		return
	}
	t.awaySince = time.Time{}
	if t.visibility != trayVisible {
		if reason == trayUserHidden {
			t.visibility = reason
		}
		return
	}
	if a.o.PaneOwner != 0 {
		t.visibility = reason
		a.suspendForMinimize()
		U("ShowWindow").Call(a.h, 0)
		return
	}
	// Never hide the last recovery surface when the shell is unavailable.
	d := t.data(a.h)
	if !t.registered || !t.notify(nimModify, &d) {
		if !t.register(a.h) {
			if reason == trayUserHidden {
				a.minimize()
			}
			return
		}
	}
	t.visibility = reason
	a.suspendForMinimize()
	U("ShowWindow").Call(a.h, 0) // SW_HIDE removes the taskbar button.
}

func (a *ui) closeKeyboard() {
	if a.tray == nil {
		U("DestroyWindow").Call(a.h)
		return
	}
	a.hideKeyboard(trayUserHidden)
}

func (a *ui) startTray() {
	// Keep a deliberate way out via the system menu even when Explorer
	// cannot register a notification icon.
	if menu, _, _ := U("GetSystemMenu").Call(a.h, 0); menu != 0 {
		if a.nativeCN != nil && a.nativeCN.four != nil && !a.autoMinimized {
			U("AppendMenuW").Call(menu, 0, trayDock, ptr(str("停靠到底部中央")))
		}
		U("AppendMenuW").Call(menu, 0x800, 0, 0)
		U("AppendMenuW").Call(menu, 0, scQuitKeyboard, ptr(str("彻底退出触摸键盘")))
	}
	msg, _, _ := U("RegisterWindowMessageW").Call(ptr(str("TaskbarCreated")))
	a.tray.created = uint32(msg)
	if a.o.InstalledTSF && a.o.fourBoards() && !installed18uidentity.Acceptance && !a.tray.preview56 {
		a.tray.activate = activateInstalledProfile
	}
	a.refreshTray()
}

func (a *ui) trayCommand(id uintptr) {
	switch id {
	case trayToggle:
		if a.autoMinimized {
			a.showKeyboard()
		} else {
			a.hideKeyboard(trayUserHidden)
		}
	case trayDock:
		if a.nativeCN != nil && a.nativeCN.four != nil && !a.autoMinimized && !a.hostBusy {
			a.cancel()
			a.nativeCN.four.dock(a.h)
			a.invalidate()
		}
	case trayQuit:
		U("DestroyWindow").Call(a.h)
	}
}

func (a *ui) trayToggleTitle() string {
	if a.reviewing() {
		if a.autoMinimized {
			return "显示核对卡（输入已暂停）"
		}
		return "收起键盘（保留暂停）"
	}
	if a.autoMinimized {
		return "显示触摸键盘"
	}
	return "收起触摸键盘"
}

func (a *ui) trayMenu() {
	t := a.tray
	if t.menu {
		return
	}
	t.menu = true
	defer func() { t.menu = false }()
	menu, _, _ := U("CreatePopupMenu").Call()
	if menu == 0 {
		return
	}
	defer U("DestroyMenu").Call(menu)
	title := a.trayToggleTitle()
	U("AppendMenuW").Call(menu, 0, trayToggle, ptr(str(title)))
	if a.nativeCN != nil && a.nativeCN.four != nil && !a.autoMinimized {
		U("AppendMenuW").Call(menu, 0, trayDock, ptr(str("停靠到底部中央")))
	}
	U("AppendMenuW").Call(menu, 0x800, 0, 0)
	U("AppendMenuW").Call(menu, 0, trayQuit, ptr(str("彻底退出触摸键盘")))
	var p point
	U("GetCursorPos").Call(uintptr(unsafe.Pointer(&p)))
	// Only the explicit context menu needs foreground menu dismissal.
	U("SetForegroundWindow").Call(a.h)
	id, _, _ := U("TrackPopupMenu").Call(menu, 0x182, uintptr(p.X), uintptr(p.Y), 0, a.h, 0)
	U("PostMessageW").Call(a.h, 0, 0, 0)
	a.trayCommand(id)
}

func (a *ui) trayCallback(w, l uintptr) {
	t := a.tray
	if !t.registered || t.menu {
		return
	}
	if t.version4 {
		if uint16(l>>16) != trayIconID {
			return
		}
		switch uint16(l) {
		case 0x400, 0x401:
			a.onTraySelect() // NIN_SELECT / NIN_KEYSELECT
		case 0x7b:
			a.trayMenu() // WM_CONTEXTMENU
		}
	} else if w == trayIconID {
		switch l {
		case 0x202:
			a.onTraySelect()
		case 0x205:
			a.trayMenu()
		}
	}
}
