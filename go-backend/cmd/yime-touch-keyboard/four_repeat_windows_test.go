//go:build windows && (amd64 || arm64)

package main

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/tsaanghwang/Yime/go-backend/internal/tsffrontend"
)

type holdSession struct {
	*autoUITestSession
	during func()
	status func()
	tokens []uint64
}

func (s *holdSession) HeldKey(key string, window, token, started, action uint64) error {
	if token == 0 || started == 0 || window == 0 {
		return errors.New("missing hold")
	}
	s.tokens = append(s.tokens, token)
	if s.during != nil {
		s.during()
	}
	return s.Key(key)
}
func (s *holdSession) Status() error {
	if s.status != nil {
		s.status()
	}
	return s.autoUITestSession.Status()
}
func holdFixture(t *testing.T) (*ui, *holdSession) {
	t.Helper()
	s := &holdSession{autoUITestSession: &autoUITestSession{}}
	a, _ := autoUIMessageFixture(t, s, &autoUITestSession{})
	attachFour(t, a)
	a.o.Preview, a.o.TrayPreview, a.o.NativeCN = false, false, true
	a.host.send = a.sendInstalledEdit
	t.Cleanup(a.cancel)
	return a, s
}
func beginHold(t *testing.T, a *ui, label string) (*fourHold, func()) {
	t.Helper()
	x, y := nativePoint(t, a, findFour(t, a, label))
	a.down(1, x, y)
	if a.hold == nil {
		t.Fatalf("no hold %q: %s", label, a.touchMessage)
	}
	if h := a.hold; h.action.Value == "backspace" && !h.composing {
		a.tickHold(h.next)
		if !h.showDel || h.g.consumed {
			t.Fatal("expected direction choice")
		}
	}
	return a.hold, func() { a.up(1, x, y) }
}
func TestFourHoldFiveKeys(t *testing.T) {
	a, s := holdFixture(t)
	for _, lang := range []string{"中文", "英文"} {
		for _, label := range []string{"Backspace", "←", "→", "↑", "↓"} {
			h, up := beginHold(t, a, label)
			before := len(s.hostKeys)
			now := h.next
			a.tickHold(now.Add(-time.Millisecond))
			if len(s.hostKeys) != before {
				t.Fatal("too early")
			}
			for i := 0; i < 4; i++ {
				a.tickHold(now)
				if a.hold != h || len(s.hostKeys) != before+i+1 || s.tokens[before+i] != uint64(h.token) {
					t.Fatalf("repeat %s %d %v %s", label, i, s.hostKeys, a.touchMessage)
				}
				a.tickHold(now)
				now = now.Add(repeatInterval)
			}
			up()
			a.tickHold(now)
			if len(s.hostKeys) != before+4 || a.hold != nil || len(a.nativeCN.contacts) != 0 {
				t.Fatal("late key")
			}
			if token, _, _ := U("GetPropW").Call(a.h, ptr(str(holdProperty))); token != 0 {
				t.Fatal("token after release")
			}
		}
		nativeTap(t, a, findFour(t, a, lang))
	}
	if fmt.Sprint(s.hostKeys[:20]) != "[Backspace Backspace Backspace Backspace ArrowLeft ArrowLeft ArrowLeft ArrowLeft ArrowRight ArrowRight ArrowRight ArrowRight LineUp LineUp LineUp LineUp LineDown LineDown LineDown LineDown]" || len(a.host.seen) != 40 {
		t.Fatalf("wrong keys/duplicate IDs: %v", s.hostKeys)
	}
}
func TestFourHoldRealTimer(t *testing.T) {
	// Hidden window, actual Windows timers and message pump, fake host. No SendInput.
	a, s := holdFixture(t)
	_, up := beginHold(t, a, "Backspace")
	until := time.Now().Add(3 * time.Second)
	for len(s.hostKeys) < 3 && time.Now().Before(until) {
		pumpHostMessages()
		time.Sleep(time.Millisecond)
	}
	up()
	count := len(s.hostKeys)
	until = time.Now().Add(100 * time.Millisecond)
	for time.Now().Before(until) {
		pumpHostMessages()
		time.Sleep(time.Millisecond)
	}
	if count < 3 || len(s.hostKeys) != count {
		t.Fatalf("count at UP %d, after %v", count, s.hostKeys)
	}
}
func TestFourHoldCancelAndGestures(t *testing.T) {
	a, s := holdFixture(t)
	x, y := nativePoint(t, a, findFour(t, a, "Backspace"))
	swipe := y - int32(a.nativeCN.four.unitY*.65)
	h, _ := beginHold(t, a, "Backspace")
	a.move(1, x, swipe)
	a.tickHold(h.next)
	a.up(1, x, swipe)
	h, up := beginHold(t, a, "Backspace")
	up()
	a.tickHold(h.next)
	h, _ = beginHold(t, a, "Backspace")
	a.tickHold(h.next)
	a.move(1, x, swipe)
	a.tickHold(h.next)
	a.up(1, x, swipe)
	if fmt.Sprint(s.hostKeys) != "[Delete Backspace Backspace]" {
		t.Fatalf("tap/swipe %v", s.hostKeys)
	}
	h, up = beginHold(t, a, "←")
	a.tickHold(h.next)
	nativeTapID := uint32(2)
	x, y = nativePoint(t, a, findFour(t, a, "→"))
	a.down(nativeTapID, x, y)
	a.tickHold(h.next)
	up()
	a.up(nativeTapID, x, y)
	if fmt.Sprint(s.hostKeys[3:]) != "[ArrowLeft ArrowRight]" {
		t.Fatal(s.hostKeys)
	}
	for _, key := range []string{"Page Up", "Page Down", "⇤", "⇥", "Tab", "Enter", "N09"} {
		x, y := nativePoint(t, a, findFour(t, a, key))
		a.down(1, x, y)
		if a.hold != nil {
			t.Fatal("unexpected repeat", key)
		}
		a.nativeCN.cancel()
	}
	nativeTap(t, a, findFour(t, a, "N09"))
	nativeTap(t, a, findFour(t, a, "N09"))
	if a.preview.snapshot.State.RawInput == "" {
		t.Fatal("expected composition")
	}
	h, up = beginHold(t, a, "Backspace")
	for i := 0; i < 6; i++ {
		a.tickHold(h.next)
	}
	up()
	if len(s.keys) != 5 || a.preview.snapshot.State.RawInput != "" {
		t.Fatal("raw backspace should stay local")
	}
}
func TestFourHoldCompact(t *testing.T) {
	a, s := holdFixture(t)
	for _, mode := range []int{compact48, symbols48} {
		for lang := 0; lang < 2; lang++ {
			a.nativeCN.selectBoard(mode, lang)
			a.fourGeometry()
			key := ""
			for _, k := range a.nativeCN.spec.Keys {
				if k.Action.Value == "backspace" {
					key = k.ID
					break
				}
			}
			if key == "" {
				t.Fatal("missing backspace")
			}
			h, up := beginHold(t, a, key)
			a.tickHold(h.next)
			a.tickHold(h.next)
			up()
		}
	}
	if len(s.hostKeys) != 8 {
		t.Fatal(s.hostKeys)
	}
}
func TestFourHoldSameWindowReturn(t *testing.T) {
	a, s := holdFixture(t)
	h, up := beginHold(t, a, "Backspace")
	a.tickHold(h.next)
	a.autoFocusChanged()
	// Reuse the HWND but never the old contact or the old client.
	other := &holdSession{autoUITestSession: &autoUITestSession{}}
	a.follow = newFocusFollower(func(hostTarget) (frontendSession, error) { return other, nil })
	settleAutoUI(t, a, time.Now(), func() bool { return a.tsf == other })
	a.tickHold(h.next)
	up()
	if len(s.hostKeys) != 1 || len(other.hostKeys) != 0 {
		t.Fatal("repeated in another area")
	}
	fresh, lift := beginHold(t, a, "Backspace")
	// An old WM_TIMER can arrive just after the new DOWN. Use the actual
	// arrival time, not the first contact's simulated future deadline.
	a.tickHold(fresh.g.started.Add(time.Millisecond))
	if len(other.hostKeys) != 0 || fresh.token == h.token {
		t.Fatal("stale timer or contact")
	}
	a.tickHold(fresh.next)
	lift()
	if len(other.hostKeys) != 1 {
		t.Fatal("fresh hold not accepted")
	}
}
func TestFourHoldStops(t *testing.T) {
	for _, kind := range []string{"cancel", "switch", "status", "release-status", "release-key", "expired", "unknown", "host-press", "minimize", "rebind"} {
		t.Run(kind, func(t *testing.T) {
			a, s := holdFixture(t)
			x, y := nativePoint(t, a, findFour(t, a, "Backspace"))
			a.down(0, x, y)
			h := a.hold
			up := func() { a.up(0, x, y) }
			a.tickHold(h.next) // reveal Del, without deleting
			a.tickHold(h.next)
			if len(s.hostKeys) != 1 {
				t.Fatal("first tick")
			}
			want := 1
			window := a.h
			release := func() {
				// Target only the unshown fixture. No system input injection.
				if ok, _, err := U("PostMessageW").Call(window, 0x0202, 0, uintptr(y)<<16|uintptr(x)); ok == 0 {
					t.Errorf("post simulated release: %v", err)
				}
			}
			switch kind {
			case "cancel":
				a.cancel()
			case "switch":
				a.autoFocusChanged()
			case "status":
				s.failStatus(errors.New("stale-generation"))
			case "minimize":
				a.suspendForMinimize()
			case "rebind":
				if err := a.host.bind(a.host.current()); err != nil {
					t.Fatal(err)
				}
			case "release-status":
				s.status = release
			case "release-key":
				want = 2
				s.during = func() {
					release()
					deadline := time.Now().Add(time.Second)
					for time.Now().Before(deadline) {
						if token, _, _ := U("GetPropW").Call(window, ptr(str(holdProperty))); token == 0 {
							return
						}
						time.Sleep(time.Millisecond)
					}
					t.Error("contact not revoked while waiting on host")
				}
				s.keyErr = tsffrontend.ErrHoldStopped
			case "expired":
				s.keyErr = tsffrontend.ErrKeyExpired
				want = 2
			case "host-press":
				s.keyErr = tsffrontend.ErrHoldStopped
				want = 2
			case "unknown":
				s.keyErr = errors.New("receipt lost")
				want = 2
			}
			a.tickHold(h.next)
			a.tickHold(h.next.Add(time.Second))
			up()
			if len(s.hostKeys) != want || a.hold != nil || a.host.blocked != (kind == "unknown") {
				t.Fatalf("attempts %v blocked %t", s.hostKeys, a.host.blocked)
			}
		})
	}
}
