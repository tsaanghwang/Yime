//go:build windows && (amd64 || arm64)

package main

import (
	"errors"
	tk "github.com/tsaanghwang/Yime/go-backend/internal/touchkeyboard"
	"github.com/tsaanghwang/Yime/go-backend/internal/tsffrontend"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Legacy fixtures have no four-board surface. Do not let their reset button
// substitute for evidence. Model a later terminal outcome and a separate review.
func simulateReviewedCompletion(t *testing.T, a *ui) {
	t.Helper()
	if a.bindHost() == nil || !a.host.blocked || a.host.pending == nil {
		t.Fatal("ordinary rebind unlocked")
	}
	a.resumeAutoFocus(a.host.pending)
	if !a.host.blocked {
		t.Fatal("unknown unlocked")
	}
	a.host.pending.terminal = true
	a.resumeAutoFocus(a.host.pending)
	if a.host.blocked {
		t.Fatal("review failed")
	}
}

func guardedFixture(t *testing.T, dir string) (*deliveryGate, func()) {
	t.Helper()
	target := hostTarget{1, 2, 3, 4}
	g := &deliveryGate{current: func() hostTarget { return target }}
	finish := runGuard(dir, g)
	if !g.blocked {
		if err := g.bind(target); err != nil {
			finish()
			t.Fatal(err)
		}
	}
	return g, finish
}

func TestRunGuard(t *testing.T) {
	for mode, value := range map[string]string{"settled": settledRecord, "legacy-dirty": "YIME1-D", "pending": pendingRecord, "corrupt": settledRecord + "!", "empty": ""} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, recordFile), []byte(value), 0600); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 2; i++ {
				g, finish := guardedFixture(t, dir)
				if g.blocked != (mode != "settled") || g.acknowledge(g.pending) {
					t.Fatal("incorrect restart state")
				}
				other, closeOther := guardedFixture(t, dir)
				closeOther()
				if !other.blocked {
					t.Fatal("concurrent owner")
				}
				finish()
			}
		})
	}
}

func TestGuardWriteFailure(t *testing.T) {
	dir := t.TempDir()
	g, finish := guardedFixture(t, dir)
	defer finish()
	if g.blocked {
		t.Fatal("blocked on startup")
	}
	// Force an actual failure to create the pre-dispatch record.
	if err := os.Mkdir(filepath.Join(dir, recordFile), 0700); err != nil {
		t.Fatal(err)
	}
	calls := 0
	g.send = func(hostTarget, tk.Output) error { calls++; return nil }
	ticket := g.ticket()
	var notSent hostEditNotSent
	if err := g.deliver(ticket, "first", tk.Output{Text: "a"}); !errors.As(err, &notSent) || calls != 0 || !g.blocked {
		t.Fatal("failed persistence allowed send")
	}
	if g.deliver(ticket, "next", tk.Output{Text: "b"}) == nil || calls != 0 {
		t.Fatal("follow-up escaped pause")
	}
}

func TestGuardRecovery(t *testing.T) {
	for _, mode := range []string{"confirmed", "not-sent", "unknown", "applied-focus-change", "ack-failure"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			g, finish := guardedFixture(t, dir)
			calls := 0
			g.send = func(hostTarget, tk.Output) error {
				calls++
				switch mode {
				case "not-sent":
					return hostEditNotSent{errors.New("before transport")}
				case "unknown":
					return errors.New("reply lost")
				case "applied-focus-change", "ack-failure":
					g.invalidate("changed after applied reply")
				}
				return nil
			}
			ticket := g.ticket()
			err := g.deliver(ticket, "one", tk.Output{Text: "a"})
			if (err == nil) != (mode == "confirmed") || calls != 1 {
				t.Fatal("wrong delivery outcome")
			}
			if mode == "unknown" || mode == "applied-focus-change" || mode == "ack-failure" {
				if !g.blocked || g.bind(g.current()) == nil || g.acknowledge(&reviewEvent{terminal: true}) || !g.blocked {
					t.Fatal("unverified recovery")
				}
				if mode == "ack-failure" {
					g.store.(*diskDelivery).record.Close()
				}
				e := g.pending
				if g.acknowledge(e) != (mode == "applied-focus-change") || g.acknowledge(e) {
					t.Fatal("review did not require matched terminal evidence and durable settlement")
				}
				if calls != 1 || g.valid(ticket) {
					t.Fatal("review replay or stale ticket")
				}
				if mode == "applied-focus-change" {
					if g.bindAutomatic(g.current()) != nil {
						t.Fatal("cannot reconnect")
					}
					g.send = func(hostTarget, tk.Output) error { calls++; return nil }
					if g.deliver(g.ticket(), "fresh", tk.Output{Text: "a"}) != nil || calls != 2 {
						t.Fatal("fresh delivery failed")
					}
				}
			}
			finish()
			next, closeNext := guardedFixture(t, dir)
			defer closeNext()
			if next.blocked != (mode == "unknown" || mode == "ack-failure") {
				t.Fatal("wrong durable outcome")
			}
		})
	}
}

func TestReviewHideAndTrayReturn(t *testing.T) {
	a, _ := trayFixture(t, true)
	attachFour(t, a)
	a.host.pause(false)
	for _, mode := range [][2]int{{wide56, 0}, {wide56, 1}, {compact48, 0}, {symbols48, 0}} {
		a.nativeCN.selectBoard(mode[0], mode[1])
		for _, quiet := range []bool{false, true} {
			f := a.nativeCN.four
			f.noBand = quiet
			a.sizeFour(rect{0, 0, 1920, 1080})
			a.fourGeometry()
			a.trayCommand(trayDock)
			if !a.reviewing() {
				t.Fatal("dock cleared uncertainty")
			}
			gridTap(a, f.reviewLayout().hide)
			assertTrayVisibility(t, a, trayUserHidden)
			a.showKeyboard()
			assertTrayVisibility(t, a, trayVisible)
			if !a.reviewing() || a.canContinue() {
				t.Fatal("hide cleared uncertainty")
			}
		}
	}
}

func TestGuardCrash(t *testing.T) {
	const key = "YIME_FIXTURE_CRASH_DIR"
	const stage = "YIME_FIXTURE_CRASH_STAGE"
	if dir := os.Getenv(key); dir != "" {
		g, finish := guardedFixture(t, dir)
		defer finish()
		if g.blocked {
			os.Exit(3)
		}
		mode := os.Getenv(stage)
		if mode == "idle" {
			os.Exit(17)
		}
		g.send = func(hostTarget, tk.Output) error {
			if mode == "inflight" {
				os.Exit(18)
			}
			return nil
		}
		if g.deliver(g.ticket(), "one", tk.Output{Text: "a"}) != nil {
			os.Exit(4)
		}
		os.Exit(17)
	}
	for _, mode := range []string{"idle", "settled-idle", "inflight"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			child := exec.Command(os.Args[0], "-test.run=^TestGuardCrash$")
			child.Env = append(os.Environ(), key+"="+dir, stage+"="+mode)
			code := 17
			if mode == "inflight" {
				code = 18
			}
			if err, ok := child.Run().(*exec.ExitError); !ok || err.ExitCode() != code {
				t.Fatalf("wrong crash site: %v", err)
			}
			if mode == "inflight" {
				b, err := os.ReadFile(filepath.Join(dir, recordFile))
				if target, id, ok := readSlot(b); err != nil || !ok || target != (hostTarget{1, 2, 3, 4}) || len(id) != 32 {
					t.Fatal("no pre-send record")
				}
			}
			for i := 0; i < 2; i++ {
				g, finish := guardedFixture(t, dir)
				if g.blocked != (mode == "inflight") {
					t.Fatal("incorrect crash recovery")
				}
				count := 0
				g.send = func(hostTarget, tk.Output) error { count++; return nil }
				if mode == "inflight" {
					if g.acknowledge(g.pending) || g.bindAutomatic(g.current()) == nil || g.deliver(g.ticket(), "two", tk.Output{Text: "x"}) == nil || count != 0 {
						t.Fatal("unknown action unlocked")
					}
				} else if err := g.deliver(g.ticket(), "two", tk.Output{Text: "x"}); err != nil || count != 1 {
					t.Fatal("idle crash prevented fresh input")
				}
				finish()
			}
		})
	}
}

func TestReviewInstalledFourNoBand(t *testing.T) {
	a, _ := trayFixture(t, true)
	attachFour(t, a)
	v := a.nativeCN
	if v.prefs.cmd(3) != "reviewHelp" {
		t.Fatal("installed settings still expose the status band")
	}
	a.host.pause(false)
	a.host.legacyPending = true
	for _, mode := range [][2]int{{wide56, 0}, {wide56, 1}, {compact48, 0}, {symbols48, 0}} {
		v.selectBoard(mode[0], mode[1])
		a.sizeFour(rect{0, 0, 1920, 1080})
		a.fourGeometry()
		if v.four.bandHeight() != 0 || !v.four.pullGear(200, 0) || a.reviewCaption().label != "旧记录无法核验" {
			t.Fatal("installed layout, move gesture or legacy pause missing", mode)
		}
		gridTap(a, v.four.reviewLayout().confirm)
		if a.trayToggleTitle() != "收起键盘（保留暂停）" {
			t.Fatal("ambiguous pause action")
		}
		gridTap(a, v.four.reviewLayout().hide)
		if a.trayToggleTitle() != "显示核对卡（输入已暂停）" {
			t.Fatal("missing tray reminder")
		}
		a.showKeyboard()
		if !a.reviewing() || a.reviewCaption().ready || !a.host.legacyPending {
			t.Fatal("tray return lost pause")
		}
	}
}

// Use an isolated real slot. Check the durable pending/settled ordering at
// the actual dispatch and host release boundaries, not just return values.
func TestDelivery32OrderAndRefusal(t *testing.T) {
	const id = "abcdef0123456789abcdef0123456789"
	for _, mode := range []string{"done", "none", "busy", "lost", "handoff", "release-lost", "flush-failure"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			g, finish := guardedFixture(t, dir)
			defer finish()
			d := g.store.(*diskDelivery)
			reserves, writes, releases := 0, 0, 0
			g.reserve = func() (string, error) { reserves++; return id, nil }
			verify := func(expect string) {
				buf := make([]byte, slotSize)
				if _, err := d.record.ReadAt(buf, 0); err != nil {
					t.Fatal(err)
				}
				origin, rid, ok := readSlot(buf)
				if !ok || rid != expect || (expect != "" && origin != g.current()) {
					t.Fatal("disk order", rid)
				}
			}
			g.send = func(_ hostTarget, o tk.Output) error {
				verify(id)
				if o.Text != "字" {
					t.Fatal("unexpected handoff")
				}
				if mode == "none" {
					return tsffrontend.ErrNotExecuted
				}
				if mode == "busy" {
					return tsffrontend.ErrInTransit
				}
				writes++
				switch mode {
				case "lost":
					return errors.New("lost response")
				case "handoff":
					return hostActionSettled{&tsffrontend.ActionSettledError{Delivered: true}}
				case "flush-failure":
					d.record.Close()
				}
				return nil
			}
			g.release = func(rid string) error {
				releases++
				if rid != id {
					t.Fatal("wrong settlement")
				}
				verify("")
				if mode == "release-lost" {
					return errors.New("lost ACK")
				}
				return nil
			}
			ticket := g.ticket()
			for _, k := range []string{"Backspace", "CtrlV", "ArrowLeft"} {
				if g.deliver(ticket, k, tk.Output{Key: k}) != tsffrontend.ErrNoTerminalCapability || reserves != 0 || d.record != nil || g.blocked || !g.valid(ticket) {
					t.Fatal("application capability refusal")
				}
			}
			err := g.deliver(ticket, "one", tk.Output{Text: "字"})
			if reserves != 1 || (err == nil) != (mode == "done") || g.deliver(ticket, "one", tk.Output{Text: "字"}) == nil || reserves != 1 {
				t.Fatal("replayed")
			}
			if mode == "done" || mode == "none" || mode == "release-lost" {
				if g.blocked || releases != 1 {
					t.Fatal("release")
				}
			} else if !g.blocked || g.recoveryID != id || releases != 0 || g.pending.running != (mode == "busy") || g.acknowledge(g.pending) {
				t.Fatal("pending lost")
			}
			if mode == "release-lost" {
				if g.unreleasedID != id || g.bind(g.current()) != nil {
					t.Fatal("missing release retry")
				}
				if g.deliver(g.ticket(), "new", tk.Output{Text: "字"}) == nil || releases != 2 || reserves != 1 || writes != 1 {
					t.Fatal("ACK failure repeated mutation")
				}
			}
			if (mode == "none" || mode == "busy") != (writes == 0) || writes > 1 {
				t.Fatal("write count")
			}
		})
	}
}
