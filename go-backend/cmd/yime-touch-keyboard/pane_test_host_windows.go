//go:build windows && (amd64 || arm64)

package main

import (
	"errors"
	"syscall"
	"unsafe"
)

// Only the explicitly launched local preview observes this disposable test
// window. Values are visibility edges, never input or TSF credentials.
const panePreviewMarker = "Yime.InputPaneProbe.Preview.v1"
const paneSignal = "Yime.InputPaneProbe.Visibility.v1"

func (a *ui) paneTestSignal() uintptr {
	owner := uintptr(a.o.PaneOwner)
	var class [64]uint16
	if a.host != nil || a.o.InstalledTSF || !a.o.TrayPreview || !a.o.Preview || owner == 0 {
		return 0
	}
	U("GetClassNameW").Call(owner, uintptr(unsafe.Pointer(&class[0])), uintptr(len(class)))
	if syscall.UTF16ToString(class[:]) != "Yime.Disposable.InputPane" {
		return 0
	}
	v, _, _ := U("GetPropW").Call(owner, ptr(str(paneSignal)))
	return v
}

func (a *ui) startPaneTest() error {
	if a.paneTestSignal() != 2 {
		return errors.New("input pane test owner missing or not idle")
	}
	if ok, _, e := U("SetPropW").Call(a.h, ptr(str(panePreviewMarker)), uintptr(a.o.PaneOwner)); ok == 0 {
		return e
	}
	a.tray.lastPaneSignal = 2
	a.hideKeyboard(trayProfileHidden)
	return nil
}

func (a *ui) pollPaneTest() {
	signal := a.paneTestSignal()
	if signal < 2 {
		U("DestroyWindow").Call(a.h)
		return
	}
	if signal == a.tray.lastPaneSignal {
		return
	}
	a.tray.lastPaneSignal = signal
	foreground, _, _ := U("GetForegroundWindow").Call()
	if signal&1 != 0 && foreground == uintptr(a.o.PaneOwner) {
		a.showKeyboard()
	} else {
		a.hideKeyboard(trayProfileHidden)
	}
}
