//go:build windows && (amd64 || arm64)

package main

import (
	"fmt"
	"testing"
	"time"
	"unsafe"
)

func TestFourHoldForwardTouchFrames(t *testing.T) {
	a, s := holdFixture(t)
	x, y := nativePoint(t, a, findFour(t, a, "Backspace"))
	sx, sy := nativePoint(t, a, findFour(t, a, "Shift"))
	down := func(id uint32, x, y int32) touch {
		p := point{x, y}
		U("ClientToScreen").Call(a.h, uintptr(unsafe.Pointer(&p)))
		return touch{ID: id, Flags: 2, X: p.X * 100, Y: p.Y * 100}
	}
	a.touchReader = func(uintptr, uintptr) ([]touch, error) {
		return []touch{down(7, x, y), down(9, sx, sy)}, nil
	}
	a.touch(2, 0)
	if a.hold == nil || a.hold.shift == nil {
		t.Fatal("simultaneous contacts")
	}
	a.tickHold(a.hold.next)
	nativePenFrame(a, 9, 4, sx, sy)
	nativePenFrame(a, 7, 4, x, y)
	if a.hold != nil || fmt.Sprint(s.hostKeys) != "[Delete]" {
		t.Fatal(s.hostKeys)
	}
	for _, kind := range []uint32{0, 0x50} {
		before := len(s.hostKeys)
		nativePenFrame(a, 3, kind|2, x, y)
		h := a.hold
		if h == nil {
			t.Fatal("no hold")
		}
		a.tickHold(h.next)
		b := h.g.floatBox()
		ty := (b.T + b.B) / 2
		nativePenFrame(a, 3, kind|1, x, ty)
		a.tickHold(h.next)
		a.tickHold(h.next)
		nativePenFrame(a, 3, kind|4, x, ty)
		if a.hold != nil || fmt.Sprint(s.hostKeys[before:]) != "[Delete Delete]" {
			t.Fatal(s.hostKeys)
		}
	}
}

func TestFourHoldFloatBoards(t *testing.T) {
	a, s := holdFixture(t)
	for _, mode := range []int{wide56, compact48, symbols48} {
		for lang := 0; lang < 2; lang++ {
			a.nativeCN.selectBoard(mode, lang)
			a.fourGeometry()
			var bs, esc string
			for _, k := range a.nativeCN.spec.Keys {
				switch k.extra.up.Value {
				case "delete":
					bs = k.ID
				case "escape":
					esc = k.ID
				}
			}
			if bs == "" || esc == "" {
				t.Fatalf("missing gesture %d %d", mode, lang)
			}
			before := len(s.hostKeys)
			h, _ := beginHold(t, a, bs)
			x, y := h.g.x, h.g.y
			height := h.g.area.B - h.g.area.T
			a.move(1, x, y-height/4)
			a.tickHold(h.next)
			if !h.aiming || len(s.hostKeys) != before {
				t.Fatal("deleted on approach")
			}
			target := h.g.floatBox()
			if target.T < 0 || target.B <= target.T || target.B > h.g.area.T {
				t.Fatal(target)
			}
			// Reach the lower extension of Del, then slide over its label.
			a.move(1, x, h.g.area.T+height/10)
			if !h.g.forward {
				t.Fatal("missed Del skirt")
			}
			a.move(1, x, (target.T+target.B)/2)
			a.tickHold(h.next.Add(-time.Millisecond))
			if len(s.hostKeys) != before {
				t.Fatal("before dwell")
			}
			for i := 0; i < 3; i++ {
				a.tickHold(h.next)
			}
			a.up(1, x, (target.T+target.B)/2)
			a.tickHold(h.next)
			if fmt.Sprint(s.hostKeys[before:]) != "[Delete Delete Delete]" || a.hold != nil {
				t.Fatal(s.hostKeys)
			}
			x, y = nativePoint(t, a, esc)
			a.down(1, x, y)
			g := a.nativeCN.contacts[1]
			if g == nil || !g.escPopup || a.hold != nil {
				t.Fatal("no floating Esc")
			}
			g.started = time.Now().Add(-fourDelay)
			b := g.floatBox()
			a.move(1, x, (b.T+b.B)/2)
			if !g.escHover {
				t.Fatal("missing Esc hover")
			}
			a.up(1, x, (b.T+b.B)/2)
			if a.nativeCN.four.mode != mode || len(s.hostKeys) != before+3 {
				t.Fatal("Esc triggered base key")
			}
		}
	}
}
func TestFourHoldFloatEscClears(t *testing.T) {
	a, s := holdFixture(t)
	nativeTap(t, a, findFour(t, a, "N09"))
	if !a.hasLocalInput() {
		t.Fatal("no composition")
	}
	x, y := nativePoint(t, a, findFour(t, a, "Tab"))
	a.down(1, x, y)
	g := a.nativeCN.contacts[1]
	g.started = time.Now().Add(-fourDelay)
	b := g.floatBox()
	a.up(1, x, (b.T+b.B)/2)
	if a.hasLocalInput() || len(s.hostKeys) != 0 {
		t.Fatal("Esc failed to clear", s.hostKeys)
	}
}
func TestFourHoldChooseOnce(t *testing.T) {
	for _, stop := range []string{"leave", "switch", "release", "quick", "slide", "cancel", "back"} {
		t.Run(stop, func(t *testing.T) {
			a, s := holdFixture(t)
			x, y := nativePoint(t, a, findFour(t, a, "Backspace"))
			a.down(1, x, y)
			h := a.hold
			b := h.g.floatBox()
			ty := (b.T + b.B) / 2
			if stop != "quick" {
				a.tickHold(h.next)
			}
			want := "[Delete]"
			if stop == "back" {
				a.tickHold(h.next)
				want = "[Backspace]"
			}
			a.move(1, x, ty)
			switch stop {
			case "leave":
				a.tickHold(h.next)
				a.move(1, x, y)
				a.move(1, x, ty)
			case "switch":
				a.tickHold(h.next)
				a.autoFocusChanged()
			case "cancel":
				a.move(1, x, y)
				want = "[]"
			case "slide":
				a.tickHold(h.next)
				a.tickHold(h.next)
				want = "[Delete Delete]"
			}
			a.up(1, x, ty)
			a.tickHold(h.next)
			if fmt.Sprint(s.hostKeys) != want || a.hold != nil {
				t.Fatal(s.hostKeys)
			}
		})
	}
}
func TestFourHoldShiftDelete(t *testing.T) {
	for _, stop := range []string{"liftShift", "liftBack", "leaveShift", "switch", "early", "short", "latch", "third"} {
		t.Run(stop, func(t *testing.T) {
			a, s := holdFixture(t)
			sx, sy := nativePoint(t, a, findFour(t, a, "Shift"))
			x, y := nativePoint(t, a, findFour(t, a, "Backspace"))
			a.down(2, sx, sy)
			if stop == "latch" {
				a.up(2, sx, sy)
			}
			a.down(1, x, y)
			h := a.hold
			if h == nil {
				t.Fatal("no chord")
			}
			if stop == "latch" {
				if h.shift != nil || h.g.forward {
					t.Fatal("latched Shift turned into Del")
				}
				a.up(1, x, y)
				if fmt.Sprint(s.hostKeys) != "[Backspace]" {
					t.Fatal(s.hostKeys)
				}
				return
			}
			if h.shift == nil || !h.g.forward {
				t.Fatal("missing chord")
			}
			want := "[Delete Delete]"
			switch stop {
			case "early":
				want = "[]"
			case "short":
				want = "[Delete]"
			default:
				a.tickHold(h.next)
				a.tickHold(h.next)
			}
			switch stop {
			case "liftShift", "early":
				a.up(2, sx, sy)
			case "leaveShift":
				a.move(2, x, y)
			case "switch":
				a.autoFocusChanged()
			case "third":
				a.down(3, -1, -1)
			default:
				a.up(1, x, y)
			}
			a.tickHold(h.next)
			a.up(1, x, y)
			a.up(2, sx, sy)
			if fmt.Sprint(s.hostKeys) != want || a.hold != nil || a.nativeCN.latched["Shift"] {
				t.Fatal(s.hostKeys)
			}
		})
	}
}
