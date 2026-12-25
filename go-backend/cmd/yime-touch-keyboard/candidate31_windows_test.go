//go:build windows && (amd64 || arm64)

package main

import (
	"errors"
	tk "github.com/tsaanghwang/Yime/go-backend/internal/touchkeyboard"
	"os"
	"path/filepath"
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
	assertTrayVisibility(t, a, trayUserHidden)
	if calls != 1 {
		t.Fatal("hiding after activation failure retried activation")
	}
	a.trayCallback(0, trayIconID<<16|0x400)
	if calls != 2 || a.tray.activationFailed || a.tsf != nil || a.autoMinimized {
		t.Fatal("click did not enable disconnected tray")
	}
	a.host.pause(false)
	event := a.host.pending
	a.trayCallback(0, trayIconID<<16|0x400)
	assertTrayVisibility(t, a, trayUserHidden)
	if calls != 2 || !a.host.blocked || a.host.pending != event {
		t.Fatal("hide disturbed pending operation")
	}
	a.trayCallback(0, trayIconID<<16|0x400)
	if calls != 3 || !a.host.blocked || a.host.pending != event || a.host.acknowledge(event) {
		t.Fatal("activation released review")
	}
}

func TestTrayDisconnectedHideAndRepeat(t *testing.T) {
	for _, v4 := range []bool{true, false} {
		name := "legacy"
		if v4 {
			name = "v4"
		}
		t.Run(name, func(t *testing.T) {
			a, _ := trayFixture(t, true)
			a.loseHostFocus("disconnected")
			a.tray.version4 = v4
			calls := 0
			a.tray.activate = func() error { calls++; return nil }
			click := func(id uintptr) {
				if v4 {
					// Explorer may report raw mouse events as well as NIN_SELECT.
					for _, event := range []uintptr{0x201, 0x202, 0x203, 0x400} {
						windowProc(a.h, wmTray, 0, id<<16|event)
					}
				} else {
					windowProc(a.h, wmTray, id, 0x202)
				}
			}
			assertTrayVisibility(t, a, trayVisible)
			for i := 0; i < 3; i++ {
				click(trayIconID + 1)
				assertTrayVisibility(t, a, trayVisible)
				click(trayIconID)
				assertTrayVisibility(t, a, trayUserHidden)
				click(trayIconID + 1)
				// A late profile hint after a rapid hide must not undo the click.
				a.followTrayProfile(time.Now(), trayActivation{1, 7, 3, 4}, true)
				assertTrayVisibility(t, a, trayUserHidden)
				if calls != i || a.tsf != nil || a.autoFocusAllowed() {
					t.Fatal("disconnected hide attempted to activate or bind")
				}
				click(trayIconID)
				assertTrayVisibility(t, a, trayVisible)
				if calls != i+1 || a.tsf != nil || a.host.target.Window != 0 {
					t.Fatal("show must request activation once and wait for a fresh binding")
				}
			}
		})
	}
}

func TestTrayHideDuringActivation(t *testing.T) {
	a, _ := trayFixture(t, true)
	a.closeKeyboard()
	a.host.pause(false)
	event := a.host.pending
	calls := 0
	a.tray.activate = func() error {
		calls++
		// The COM activation can pump a second selection before it returns.
		windowProc(a.h, wmTray, 0, trayIconID<<16|0x400)
		return nil
	}
	windowProc(a.h, wmTray, 0, trayIconID<<16|0x400)
	assertTrayVisibility(t, a, trayUserHidden)
	if calls != 1 || a.hostBusy || !a.host.blocked || a.host.pending != event || a.tsf != nil {
		t.Fatal("rapid hide reactivated, rebound or lost protection")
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
func TestCandidate31TrayUsesFreshTarget(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	old, fresh := &autoUITestSession{}, &autoUITestSession{}
	seen := make(chan hostTarget, 3)
	dst := hostTarget{Window: 21, Focus: 22, Process: 23, Thread: 24}
	a, cur := autoUIFixture(t, func(got hostTarget) (frontendSession, error) {
		seen <- got
		if got == dst {
			return fresh, nil
		}
		return old, nil
	})
	attachFour(t, a)
	a.o.Preview, a.o.TrayPreview = false, false
	a.o.NativeCN = true
	origin := *cur
	now := time.Now()
	// A has an outstanding probe when the tray opens. Focus changes to B
	// during activation, with no foreground notification until the next poll.
	a.follow.start(now, origin, nil)
	if <-seen != origin {
		t.Fatal("wrong original target")
	}
	calls := 0
	a.autoMinimized = true
	a.tray = &keyboardTray{visibility: trayUserHidden, registered: true, version4: true, activate: func() error {
		calls++
		*cur = dst
		return nil
	}}
	a.trayCallback(0, trayIconID<<16|0x400)
	if calls != 1 || a.tsf != nil || a.host.target.Window != 0 || *cur != dst {
		t.Fatal("cached target restored")
	}
	settleAutoUI(t, a, now.Add(time.Second), func() bool { return a.tsf == fresh })
	if <-seen != dst || a.host.target != dst || calls != 1 {
		t.Fatal("did not bind only the new foreground")
	}
	if _, edits, _ := old.counts(); edits != 0 {
		t.Fatal("old window edited")
	}
	if _, edits, _ := fresh.counts(); edits != 0 {
		t.Fatal("tray activation sent text")
	}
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
	if a.host.deliver(a.host.ticket(), "one", tk.Output{Text: "字"}) == nil || !a.host.blocked {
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

func TestCandidate31LegacyMigration(t *testing.T) {
	for _, state := range []string{pendingRecord, settledRecord} {
		dir := t.TempDir()
		path := filepath.Join(dir, recordFile)
		if err := os.WriteFile(path, []byte(state), 0600); err != nil {
			t.Fatal(err)
		}
		for run := 0; run < 2; run++ {
			g, closeGuard := guardedFixture(t, dir)
			calls := 0
			g.send = func(hostTarget, tk.Output) error { calls++; return nil }
			if state == pendingRecord {
				if !g.legacyPending || !g.blocked || g.store != nil || g.recoveryID != "" {
					t.Fatal("legacy identity fabricated")
				}
				g.pending.terminal = true // unrelated completion cannot authorize migration
				if g.acknowledge(g.pending) || g.bindAutomatic(g.current()) == nil || g.deliver(g.ticket(), "attempt", tk.Output{Text: "a"}) == nil || calls != 0 {
					t.Fatal("legacy bypass")
				}
			} else if g.blocked || g.deliver(g.ticket(), "new", tk.Output{Text: "a"}) != nil || calls != 1 {
				t.Fatal("clean first delivery")
			}
			closeGuard()
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if state == pendingRecord && string(data) != pendingRecord {
				t.Fatal("old record altered")
			}
			if state == settledRecord {
				if _, id, ok := readSlot(data); !ok || id != "" {
					t.Fatal("clean conversion")
				}
			}
		}
	}
}
