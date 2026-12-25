//go:build windows && (amd64 || arm64)

package main

import (
	"errors"
	tk "github.com/tsaanghwang/Yime/go-backend/internal/touchkeyboard"
	"runtime"
	"testing"
	"time"
)

func TestTrayExplicitActivationOnly(t *testing.T) {
	a, _ := trayFixture(t, true)
	a.closeKeyboard()
	calls := 0
	a.tray.activate = func() error { calls++; return errors.New("profile unavailable") }
	a.pollTray(time.Now())
	if calls != 0 {
		t.Fatal("passive activation")
	}
	a.trayCallback(0, trayIconID<<16|0x400)
	if calls != 1 || !a.tray.activationFailed || a.tsf != nil || a.host.target.Window != 0 {
		t.Fatal("activation failure was treated as binding")
	}
	a.tray.activate = func() error { calls++; return nil }
	a.trayCallback(0, trayIconID<<16|0x400)
	if calls != 2 || a.tray.activationFailed || a.tsf != nil || a.autoMinimized {
		t.Fatal("click did not enable disconnected tray")
	}
	a.host.pause(false)
	event := a.host.pending
	a.closeKeyboard()
	a.trayCallback(0, trayIconID<<16|0x400)
	if calls != 3 || !a.host.blocked || a.host.pending != event || a.host.acknowledge(event) {
		t.Fatal("activation released review")
	}
}

type terminalFixture struct {
	autoUITestSession
	proof string
}

func (s *terminalFixture) VerifyTerminal(id string) error {
	if id != s.proof || id == "" {
		return errors.New("unverified")
	}
	return nil
}
func TestCandidate31RestartAndReview(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	dir := t.TempDir()
	next := &terminalFixture{}
	a, cur := autoUIFixture(t, func(hostTarget) (frontendSession, error) { return next, nil })
	attachFour(t, a)
	a.o.Preview, a.o.TrayPreview = false, false
	a.o.NativeCN = true
	closeGuard := runGuard(dir, a.host)
	if err := a.host.bind(*cur); err != nil {
		t.Fatal(err)
	}
	sends := 0
	a.host.send = func(hostTarget, tk.Output) error { sends++; return errors.New("unknown") }
	if a.host.deliver(a.host.ticket(), "one", tk.Output{Key: "CtrlV"}) == nil || !a.host.blocked {
		t.Fatal("unlatched")
	}
	id, origin := a.host.recoveryID, *cur
	closeGuard()
	a.host = &deliveryGate{current: func() hostTarget { return *cur }}
	defer runGuard(dir, a.host)()
	if !a.host.blocked || a.host.recoveryID != id || id == "" || a.host.reviewTarget != origin {
		t.Fatal("restart lost origin")
	}
	now := time.Now()
	poll := func() {
		now = now.Add(2 * time.Second)
		settleAutoUI(t, a, now, func() bool { return !a.follow.pending })
	}
	tap := func() { gridTap(a, a.nativeCN.four.reviewLayout().confirm) }
	poll()
	tap()
	if a.canContinue() || !a.host.blocked {
		t.Fatal("bind or early click released")
	}
	next = &terminalFixture{proof: id}
	poll()
	if !a.canContinue() || !a.host.blocked {
		t.Fatal("proof requires fresh click")
	}
	next = &terminalFixture{}
	tap()
	if !a.follow.pending || !a.host.blocked {
		t.Fatal("no final validation")
	}
	settleAutoUI(t, a, now, func() bool { return !a.follow.pending })
	if a.canContinue() || !a.host.blocked {
		t.Fatal("confirmation without fresh proof")
	}
	next = &terminalFixture{proof: id}
	poll()
	tap()
	cur.Focus++
	a.autoFocusChanged()
	settleAutoUI(t, a, now, func() bool { return !a.follow.pending })
	if a.canContinue() || !a.host.blocked {
		t.Fatal("foreign focus accepted")
	}
	*cur = origin
	a.autoFocusChanged()
	poll()
	if !a.host.blocked || !a.canContinue() {
		t.Fatal("A/B/A lost review")
	}
	tap()
	settleAutoUI(t, a, now, func() bool { return !a.host.blocked })
	if sends != 1 || a.host.recoveryID != "" {
		t.Fatal("replay or stale ID")
	}
}
func TestCandidate31TornSlot(t *testing.T) {
	buf := slot("YIME3-P", hostTarget{1, 2, 3, 4}, []byte("0123456789abcdef"))
	for i := range buf {
		buf[i] ^= 1
		if _, _, ok := readSlot(buf); ok {
			t.Fatal(i)
		}
		buf[i] ^= 1
	}
}
