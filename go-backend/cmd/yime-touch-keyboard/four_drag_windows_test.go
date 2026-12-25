//go:build windows && (amd64 || arm64)

package main

import (
	"math"
	"testing"
	"time"
	"unsafe"
)

func TestFourStatusGeometry(t *testing.T) {
	a := nativeCNFixture(t)
	attachFour(t, a)
	f := a.nativeCN.four
	for _, mode := range []int{wide56, compact48, symbols48} {
		for _, lang := range []int{0, 1} {
			a.nativeCN.selectBoard(mode, lang)
			_, h, _ := a.fourGeometry()
			_, rows := f.dimensions()
			if f.bandHeight() != int32(math.Round(f.unitY*.5)) || h != int(math.Round((rows+.32+.5)*f.unitY)) {
				t.Fatalf("mode %d status=%d height=%d", mode, f.bandHeight(), h)
			}
			for _, k := range a.nativeCN.spec.Keys {
				if a.nativeKeyBox(k).T < f.bandHeight() {
					t.Fatal("status overlaps key", k.ID)
				}
			}
		}
	}
	work := rect{-1600, -200, 0, 800}
	if f.position(work, 800, 400) != bottomCentered(work, 800, 400) {
		t.Fatal("initial position")
	}
	f.placement = &point{-9999, 2000}
	if got := f.position(work, 800, 400); got != (rect{-1600, 400, -800, 800}) {
		t.Fatal(got)
	}
}

func TestFourDragStatus(t *testing.T) {
	a, _ := trayFixture(t, true)
	attachFour(t, a)
	defer a.nativeCN.fonts.close()
	f := a.nativeCN.four
	f.noBand = false // Explicitly exercise the remaining preview band drag path.
	a.ppm = 2
	if !a.resize() {
		t.Fatal("resize")
	}
	bounds := func() rect {
		var r rect
		if ok, _, _ := U("GetWindowRect").Call(a.h, uintptr(unsafe.Pointer(&r))); ok == 0 {
			t.Fatal("window rect")
		}
		return r
	}
	work := currentMonitor(a.h).Work
	start := bounds()
	if start.T-work.T < 100 {
		t.Skip("work area has no room to drag")
	}
	a.preview.fault = true
	a.host.blocked = true
	fg, _, _ := U("GetForegroundWindow").Call()
	y := f.bandHeight() / 2
	a.down(0, 24, y)
	a.down(2, 50, y)
	a.move(2, 50, y-20)
	a.up(2, 50, y-20)
	if f.drag == nil || f.drag.id != 0 || bounds() != start {
		t.Fatal("secondary drag")
	}
	xk, yk := nativePoint(t, a, findFour(t, a, "中文"))
	a.down(1, xk, yk)
	a.up(1, xk, yk)
	if f.lang != 0 || len(a.nativeCN.contacts) > 0 {
		t.Fatal("extra contact triggered key")
	}
	a.move(0, 24, y-60)
	a.up(0, 24, y)
	if got := bounds(); got.T != start.T-60 || f.drag != nil || !a.preview.fault || !a.host.blocked {
		t.Fatal(got, start)
	}
	for _, kind := range []uint32{0, 0x50} {
		before := bounds()
		send := func(flag uint32, dy int32) {
			a.touchReader = func(uintptr, uintptr) ([]touch, error) {
				return []touch{{ID: 7, X: (before.L + 30) * 100, Y: (before.T + y + dy) * 100, Flags: flag | kind}}, nil
			}
			a.touch(1, 0)
		}
		send(2, 0)
		send(1, -15)
		send(4, -15)
		if bounds().T != before.T-15 || f.drag != nil {
			t.Fatal("touch/pen drag", kind, bounds(), before)
		}
	}
	if now, _, _ := U("GetForegroundWindow").Call(); now != fg || now == a.h {
		t.Fatal("keyboard took focus")
	}
	a.down(0, 14, y)
	a.move(0, -10000, -10000)
	a.up(0, 14, y)
	if r := bounds(); r.L != work.L || r.T != work.T {
		t.Fatal("work area", r, work)
	}
	a.down(0, 30, y)
	a.cancel()
	a.move(0, 40, 80)
	a.up(0, 40, 80)
	if bounds().T != work.T {
		t.Fatal("cancelled drag moved window")
	}
	a.nativeCN.selectBoard(compact48, 1)
	if !a.resize() || bounds().T != work.T {
		t.Fatal("board resize reset placement")
	}
	a.closeKeyboard()
	a.showKeyboard()
	if bounds().T != work.T || !a.host.blocked {
		t.Fatal("tray restore lost placement or cleared review")
	}
	y = f.bandHeight() / 2
	tap := func(id uint32, x int32) { a.down(id, x, y); a.up(id, x+1, y) }
	tap(0, 30)
	if bounds().T != work.T {
		t.Fatal("single tap moved window")
	}
	f.lastTap.at = f.lastTap.at.Add(-5 * time.Second)
	tap(0, 30)
	tap(0, 110)
	if bounds().T != work.T {
		t.Fatal("expired or distant taps paired")
	}
	a.down(0, 110, y)
	a.move(0, 110, y+42)
	a.up(0, 110, y)
	if bounds().T != work.T+42 {
		t.Fatal("second press drag must not reset")
	}
	tap(0, 30)
	tap(0, 30)
	got := bounds()
	if f.placement != nil || got != bottomCentered(work, got.R-got.L, got.B-got.T) {
		t.Fatal("mouse double click", got)
	}
	a.down(2, 40, y)
	a.up(2, 40, y-40)
	if bounds().T != got.T-40 {
		t.Fatal("drag failed")
	}
	tap(3, 50)
	tap(4, 51)
	if bounds() != got || !a.host.blocked || !a.preview.fault {
		t.Fatal("double tap or review latch")
	}
}
