//go:build windows && (amd64 || arm64)

package main

import (
	"fmt"
	"testing"
	"time"
)

// Disable the ordinary timer. Stationary frames alone must be able to
// drive the popup and repeat through the UI message queue.
func TestFourHoldFrameDeadline(t *testing.T) {
	for _, label := range []string{"Backspace", "←", "→", "↑", "↓"} {
		t.Run(label, func(t *testing.T) {
			a, s := holdFixture(t)
			x, y := nativePoint(t, a, findFour(t, a, label))
			nativePenFrame(a, 5, 2, x, y)
			h := a.hold
			if h == nil {
				t.Fatal("not armed")
			}
			step := func() {
				U("KillTimer").Call(a.h, fourRepeatTimer)
				h.next = time.Now().Add(-time.Millisecond)
				for i := 0; i < 12; i++ {
					nativePenFrame(a, 5, 1, x, y)
				}
				if !h.wakePending || a.hold != h {
					t.Fatal("missing wake")
				}
				pumpHostMessages()
				if h.wakePending || a.hold != h {
					t.Fatal("lost contact")
				}
			}
			if label == "Backspace" {
				step()
				if !h.showDel || len(s.hostKeys) != 0 {
					t.Fatal("popup must precede deletion")
				}
			}
			for n := 1; n <= 3; n++ {
				step()
				if len(s.hostKeys) != n {
					t.Fatal("duplicate/missing repeat", s.hostKeys)
				}
			}
			h.next = time.Now().Add(-time.Millisecond)
			nativePenFrame(a, 5, 1, x, y)
			nativePenFrame(a, 5, 4, x, y)
			// Reuse the pointer ID before the old wake reaches the window.
			nativePenFrame(a, 5, 2, x, y)
			fresh := a.hold
			pumpHostMessages()
			if len(s.hostKeys) != 3 || fresh == nil || fresh.token == h.token || fresh.g.consumed || fresh.showDel {
				t.Fatal("stale wake")
			}
		})
	}
}

func TestFourHoldTimerAndQueuedFrame(t *testing.T) {
	a, s := holdFixture(t)
	x, y := nativePoint(t, a, findFour(t, a, "←"))
	a.down(0, x, y)
	h := a.hold
	if h == nil {
		t.Fatal("not armed")
	}
	now := time.Now()
	h.next = now
	a.wakeHoldAfterFrame(now)
	// The normal timer wins. The queued notification is drained by the
	// status check and must not start a second request during delivery.
	a.tickHold(now)
	pumpHostMessages()
	if len(s.hostKeys) != 1 || a.hold != h || h.wakePending {
		t.Fatal("duplicate due signal", s.hostKeys)
	}
	// The next due wake is followed by a queued release. The preflight
	// pump must revoke it before it can reach the host.
	h.next = time.Now()
	a.wakeHoldAfterFrame(h.next)
	if !h.wakePending {
		t.Fatal("missing queued tick")
	}
	if ok, _, _ := U("PostMessageW").Call(a.h, 0x0202, 0, uintptr(y)<<16|uintptr(x)); ok == 0 {
		t.Fatal("release post failed")
	}
	pumpHostMessages()
	if len(s.hostKeys) != 1 || a.hold != nil {
		t.Fatal("release lost", s.hostKeys)
	}
}

func TestFourHoldShiftDrift(t *testing.T) {
	a, s := holdFixture(t)
	sx, sy := nativePoint(t, a, findFour(t, a, "Shift"))
	x, y := nativePoint(t, a, findFour(t, a, "Backspace"))
	a.down(4, sx, sy)
	// Drift on the broad Shift cap, never leaving it.
	sx = a.nativeCN.contacts[4].area.R - 3
	a.move(4, sx, sy)
	a.down(5, x, y)
	h := a.hold
	if h == nil || h.shift == nil {
		t.Fatal("lost Shift inside cap")
	}
	a.tickHold(h.next)
	a.tickHold(h.next)
	a.up(5, x, y)
	a.tickHold(h.next)
	if shift, _ := a.nativeCN.modifiers(); !shift {
		t.Fatal("Shift lost before UP")
	}
	a.up(4, sx, sy)
	if fmt.Sprint(s.hostKeys) != "[Delete Delete]" || a.nativeCN.latched["Shift"] {
		t.Fatal(s.hostKeys)
	}
}

func TestFourHoldWakeRevocation(t *testing.T) {
	for _, stop := range []string{"cancel", "focus", "shiftUp", "drag", "replacement"} {
		t.Run(stop, func(t *testing.T) {
			a, s := holdFixture(t)
			sx, sy := nativePoint(t, a, findFour(t, a, "Shift"))
			x, y := nativePoint(t, a, findFour(t, a, "Backspace"))
			a.down(4, sx, sy)
			a.down(5, x, y)
			h := a.hold
			h.next = time.Now().Add(-time.Millisecond)
			a.wakeHoldAfterFrame(time.Now())
			switch stop {
			case "cancel":
				a.cancel()
			case "focus":
				a.autoFocusChanged()
			case "shiftUp":
				a.up(4, sx, sy)
			case "drag":
				a.move(5, sx, sy)
			case "replacement":
				a.down(6, -1, -1)
			}
			pumpHostMessages()
			a.up(5, x, y)
			a.up(4, sx, sy)
			if a.hold != nil || len(s.hostKeys) != 0 {
				t.Fatal("late delivery", s.hostKeys)
			}
		})
	}
}
