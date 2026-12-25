//go:build windows && (amd64 || arm64)

package main

import (
	"math"
	"time"
	"unsafe"
)

type fourDrag struct {
	id      uint32
	anchor  point
	work    rect
	started time.Time
	moved   bool
}

type fourTap struct {
	at    time.Time
	where point
	mouse bool
}

// Recognize the pair on release, so the second press can still become a
// drag. Touch IDs can change between taps. Never pair a mouse and a finger.
func (f *fourBoards) finishBand(hwnd uintptr, now time.Time) {
	d, first := f.drag, f.lastTap
	f.drag, f.lastTap = nil, fourTap{}
	ms, _, _ := U("GetDoubleClickTime").Call()
	limit := time.Duration(ms) * time.Millisecond
	if d.moved || now.Sub(d.started) > limit {
		return
	}
	radius := math.Max(5, f.unitY*.22)
	if first.at.IsZero() || first.mouse != (d.id == 0) || d.started.Sub(first.at) > limit ||
		math.Hypot(float64(first.where.X-d.anchor.X), float64(first.where.Y-d.anchor.Y)) > radius {
		f.lastTap = fourTap{d.started, d.anchor, d.id == 0}
		return
	}
	f.dock(hwnd)
}

func (f *fourBoards) dock(hwnd uintptr) {
	var r rect
	if ok, _, _ := U("GetWindowRect").Call(hwnd, uintptr(unsafe.Pointer(&r))); ok == 0 {
		return
	}
	to := bottomCentered(currentMonitor(hwnd).Work, r.R-r.L, r.B-r.T)
	if ok, _, _ := U("SetWindowPos").Call(hwnd, 0, uintptr(to.L), uintptr(to.T), 0, 0, 0x0015); ok != 0 {
		f.placement = nil
	}
}

func (f *fourBoards) bandHeight() int32 {
	return int32(math.Round(f.bandU() * f.unitY))
}

func (f *fourBoards) position(work rect, w, h int32) rect {
	if f.placement == nil {
		return bottomCentered(work, w, h)
	}
	return clampWindow(rect{L: f.placement.X - w/2, T: f.placement.Y}, work, w, h)
}

// WM_TOUCH and the mouse path both supply client coordinates relative to
// the moving window. Keep the grabbed point under the pointer. A caption
// move loop would activate the keyboard and revoke the editor's TSF focus.
func (f *fourBoards) moveWindow(hwnd uintptr, x, y int32) {
	d := f.drag
	dx, dy := x-d.anchor.X, y-d.anchor.Y
	if !d.moved {
		if math.Hypot(float64(dx), float64(dy)) < math.Max(3, f.unitY*.06) {
			return
		}
		d.moved = true
		f.lastTap = fourTap{}
	}
	if dx == 0 && dy == 0 {
		return
	}
	var r rect
	if ok, _, _ := U("GetWindowRect").Call(hwnd, uintptr(unsafe.Pointer(&r))); ok == 0 {
		return
	}
	w, h := r.R-r.L, r.B-r.T
	to := clampWindow(rect{L: r.L + dx, T: r.T + dy}, d.work, w, h)
	if to.L == r.L && to.T == r.T {
		return
	}
	const flags = 0x0001 | 0x0004 | 0x0010 // NOSIZE | NOZORDER | NOACTIVATE
	if ok, _, _ := U("SetWindowPos").Call(hwnd, 0, uintptr(to.L), uintptr(to.T), 0, 0, flags); ok != 0 && f.drag == d {
		f.placement = &point{to.L + w/2, to.T}
	}
}
