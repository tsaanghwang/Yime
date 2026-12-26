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
				verify(id)
				if d.pending[:7] != "YIME3-R" {
					t.Fatal("release before durable settlement")
				}
				if mode == "release-lost" {
					return errors.New("lost ACK")
				}
				return nil
			}
			ticket := g.ticket()
			for _, k := range []string{"CtrlX", "CtrlZ", "CtrlY", "CtrlS"} {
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

// Real process exits between durable settlement and the ACK. Neither an
// unrelated host nor a failed cleanup may consume this operation on restart.
func TestGuardReleaseCrash32(t *testing.T) {
	const key = "YIME_TEST_RELEASE_CRASH32"
	const id = "0123456789abcdef0123456789abcdef"
	if dir := os.Getenv(key); dir != "" {
		g, finish := guardedFixture(t, dir)
		defer finish()
		g.reserve = func() (string, error) { return id, nil }
		g.send = func(hostTarget, tk.Output) error { return nil }
		g.release = func(string) error { os.Exit(23); return nil }
		g.deliver(g.ticket(), "first", tk.Output{Text: "字"})
		os.Exit(24)
	}
	dir := t.TempDir()
	child := exec.Command(os.Args[0], "-test.run=^TestGuardReleaseCrash32$")
	child.Env = append(os.Environ(), key+"="+dir)
	if err, ok := child.Run().(*exec.ExitError); !ok || err.ExitCode() != 23 {
		t.Fatal("crash site", err)
	}
	target := hostTarget{1, 2, 3, 4}
	hostHasProof := true
	for _, stage := range []string{"other-host", "other-document", "request-lost", "ack-lost", "disk-write-failed", "released"} {
		g, closeGuard := guardedFixture(t, dir)
		if g.unreleasedID != id || g.unreleasedTarget != target || g.blocked || g.recoveryID != "" {
			closeGuard()
			t.Fatal("lost durable release", stage)
		}
		if stage == "other-host" {
			g.current = func() hostTarget { return hostTarget{5, 6, 7, 8} }
			_ = g.bind(g.current())
		}
		releases, writes, reserves := 0, 0, 0
		g.reserve = func() (string, error) { reserves++; return "1123456789abcdef0123456789abcdef", nil }
		g.send = func(_ hostTarget, o tk.Output) error {
			writes++
			if o.Text != "新" {
				t.Fatal("replay")
			}
			return nil
		}
		g.release = func(rid string) error {
			releases++
			if releases == 1 && rid != id {
				t.Fatal("wrong id")
			}
			switch stage {
			case "other-document", "request-lost":
				if !hostHasProof {
					t.Fatal("premature release")
				}
				return errors.New(stage)
			case "ack-lost":
				hostHasProof = false
				return errors.New(stage)
			case "disk-write-failed":
				if hostHasProof {
					t.Fatal("ACK loss simulated incorrectly")
				}
				g.store.(*diskDelivery).record.Close()
			case "released":
				if hostHasProof {
					t.Fatal("missing idempotent retry")
				}
			}
			return nil
		}
		err := g.deliver(g.ticket(), "new", tk.Output{Text: "新"})
		closeGuard()
		if stage == "released" {
			if err != nil || releases != 2 || writes != 1 || reserves != 1 {
				t.Fatal(stage, err, releases, writes, reserves)
			}
		} else if err == nil || writes != 0 || reserves != 0 || (stage == "other-host") != (releases == 0) {
			t.Fatal(stage)
		}
	}
	b, err := os.ReadFile(filepath.Join(dir, recordFile))
	if err != nil || string(b) != string(slot("YIME3-C", hostTarget{}, nil)) {
		t.Fatal("not clear")
	}
}

func TestGuardReviewRelease32(t *testing.T) {
	const id = "abcde12345abcde12345abcde1234500"
	dir := t.TempDir()
	g, finish := guardedFixture(t, dir)
	g.reserve = func() (string, error) { return id, nil }
	g.send = func(hostTarget, tk.Output) error { return tsffrontend.ErrUnverified }
	if g.deliver(g.ticket(), "text", tk.Output{Text: "字"}) == nil || g.acknowledge(g.pending) {
		t.Fatal("unknown settled")
	}
	finish()
	g, finish = guardedFixture(t, dir)
	g.reserve = func() (string, error) { t.Fatal("unexpected reservation"); return "", nil }
	if !g.blocked || g.recoveryID != id || g.unreleasedID != "" || g.acknowledge(g.pending) {
		t.Fatal("lost pending")
	}
	g.pending.terminal = true
	if !g.acknowledge(g.pending) || g.unreleasedID != id {
		t.Fatal("review lost id")
	}
	finish()
	g, finish = guardedFixture(t, dir)
	defer finish()
	if g.blocked || g.recoveryID != "" || g.unreleasedID != id {
		t.Fatal("review after restart")
	}
	if g.finishRelease(g.current(), func(rid string) error {
		if rid != id {
			t.Fatal("wrong id")
		}
		return nil
	}) != nil || g.unreleasedID != "" {
		t.Fatal("release-only restart")
	}
}

func TestR2ClosedProofAfterCrash(t *testing.T) {
	const key = "YIME_TEST_R2_EXIT_DIR"
	const id = "0123456789abcdef0123456789abcdef"
	endpoint := [32]byte{91, 31}
	if dir := os.Getenv(key); dir != "" {
		g, finish := guardedFixture(t, dir)
		defer finish()
		g.origin = endpoint
		g.reserve = func() (string, error) { return id, nil }
		g.send = func(hostTarget, tk.Output) error { return tsffrontend.ErrReviewRequired }
		if g.deliver(g.ticket(), "one", tk.Output{Key: "ShiftLeft"}) == nil || !g.blocked {
			os.Exit(21)
		}
		os.Exit(22)
	}
	dir := t.TempDir()
	child := exec.Command(os.Args[0], "-test.run=^TestR2ClosedProofAfterCrash$")
	child.Env = append(os.Environ(), key+"="+dir)
	if err, ok := child.Run().(*exec.ExitError); !ok || err.ExitCode() != 22 {
		t.Fatal("crash site", err)
	}
	for _, stage := range []string{"refuse", "disk", "confirm"} {
		g, finish := guardedFixture(t, dir)
		g.reserve = func() (string, error) { t.Fatal("no re-reserve"); return "", nil }
		g.send = func(hostTarget, tk.Output) error { t.Fatal("replayed edit"); return nil }
		e := g.pending
		proof := tsffrontend.TerminalProof{ID: id, Endpoint: endpoint, Receipt: "closed32r2-" + id}
		if !g.blocked || g.origin != endpoint || e == nil || g.observeProof(proof, e) || !g.observeProof(proof, nil) || g.acknowledge(e) {
			t.Fatal("automatic recovery", stage)
		}
		for _, bad := range []tsffrontend.TerminalProof{
			{ID: id, Endpoint: endpoint, Receipt: "done32r2-" + id},
			{ID: id, Endpoint: [32]byte{91}, Receipt: proof.Receipt},
			{ID: id, Endpoint: endpoint, Receipt: "closed32-" + id},
			{ID: id + "0", Endpoint: endpoint, Receipt: proof.Receipt},
		} {
			if g.observeProof(bad, e) || g.acknowledge(e) {
				t.Fatal("mismatch accepted")
			}
		}
		if g.observeProof(proof, &reviewEvent{}) {
			t.Fatal("obsolete gesture")
		}
		if stage != "refuse" {
			if !g.observeProof(proof, e) {
				t.Fatal("recheck")
			}
			if stage == "disk" {
				g.store.(*diskDelivery).record.Close()
			}
			if g.acknowledge(e) != (stage == "confirm") || g.acknowledge(e) {
				t.Fatal("acknowledge", stage)
			}
		}
		finish()
		b, err := os.ReadFile(filepath.Join(dir, recordFile))
		want := "YIME4-P"
		if stage == "confirm" {
			want = "YIME4-R"
		}
		if err != nil || len(b) != boundSize || string(b[:7]) != want {
			t.Fatal("durable phase", stage)
		}
		for i := range b {
			b[i] ^= 1
			if _, _, ok := readSlot(b); ok {
				t.Fatal("torn record", i)
			}
			b[i] ^= 1
		}
	}
}

func TestR2RejectUnboundOldRecords(t *testing.T) {
	for _, state := range []string{"YIME3-P", "YIME3-R"} {
		dir := t.TempDir()
		before := slot(state, hostTarget{1, 2, 3, 4}, []byte("0123456789abcdef"))
		path := filepath.Join(dir, recordFile)
		if err := os.WriteFile(path, before, 0600); err != nil {
			t.Fatal(err)
		}
		g, finish := guardedFixture(t, dir)
		a := &ui{host: g}
		a.enableGuardedDelivery()
		if !g.blocked || !g.legacyPending || g.acknowledge(g.pending) {
			t.Fatal("old record promoted")
		}
		finish()
		after, err := os.ReadFile(path)
		if err != nil || string(before) != string(after) {
			t.Fatal("changed old record")
		}
	}
}

type exitFixture struct {
	signaled      bool
	waits, closes int
}

func (p *exitFixture) Exited() bool {
	p.waits++
	return p.signaled
}

func (p *exitFixture) Close() { p.closes++ }

func TestR2ReleaseNeedsOriginalExitOrACK(t *testing.T) {
	const id = "0123456789abcdef0123456789abcdef"
	origin := [32]byte{9, 2}
	for _, mode := range []string{"ack", "exit", "pid-reuse", "foreign-id", "foreign-activation", "foreign-target", "restart", "clipboard", "pending", "r-write", "damaged", "pending-on-disk"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			g, finish := guardedFixture(t, dir)
			defer func() { finish() }()
			proc := &exitFixture{}
			original := g.current()
			g.reserve = func() (string, error) {
				g.origin = origin
				g.witness = &releaseWitness{id, original, origin, proc}
				return id, nil
			}
			writes := 0
			g.send = func(hostTarget, tk.Output) error {
				writes++
				if mode == "pending" {
					return tsffrontend.ErrReviewRequired
				}
				if mode == "r-write" {
					g.store.(*diskDelivery).record.Close()
				}
				return nil
			}
			acks := 0
			g.release = func(got string) error {
				acks++
				if got != id {
					t.Fatal("wrong operation")
				}
				if mode == "ack" {
					return nil
				}
				return tsffrontend.ErrUnverified
			}
			action := tk.Output{Text: "x"}
			if mode == "clipboard" {
				action = tk.Output{Key: "CtrlC"}
			}
			err := g.deliver(g.ticket(), "one", action)
			if writes != 1 || (err == nil) != (mode == "ack") {
				t.Fatal("unexpected initial delivery", err)
			}
			if mode == "ack" {
				if acks != 1 || proc.waits != 0 || proc.closes != 1 || g.unreleasedID != "" {
					t.Fatal("ACK must win")
				}
				return
			}
			proc.signaled = mode != "pid-reuse"
			if mode == "pending" || mode == "r-write" {
				if !g.blocked || g.recoveryID != id || g.unreleasedID != "" || acks != 0 || proc.waits != 0 || g.acknowledge(g.pending) {
					t.Fatal("process evidence affected pending edit")
				}
				finish()
				g, finish = guardedFixture(t, dir)
				if !g.blocked || g.recoveryID != id || g.origin != origin || g.witness != nil {
					t.Fatal("pending lost")
				}
				return
			}
			if acks != 1 || g.unreleasedID != id || g.blocked {
				t.Fatal("lost R")
			}
			switch mode {
			case "foreign-id":
				g.witness.id = "1123456789abcdef0123456789abcdef"
			case "foreign-activation":
				g.witness.endpoint[0]++
			case "foreign-target":
				g.witness.target.Thread++
			case "restart":
				finish()
				g, finish = guardedFixture(t, dir)
				if g.witness != nil || proc.closes != 1 {
					t.Fatal("reopened PID after restart")
				}
			case "damaged", "pending-on-disk":
				d := g.store.(*diskDelivery)
				body := []byte(d.pending)
				if mode == "damaged" {
					body[80] ^= 1
				} else {
					body = boundSlot("YIME3-P", original, body[7:23], origin)
				}
				if err := d.write(string(body)); err != nil {
					t.Fatal(err)
				}
			}
			other := original
			other.Window++
			g.current = func() hostTarget { return other }
			err = g.finishRelease(other, func(string) error {
				t.Fatal("foreign ACK attempted")
				return nil
			})
			if (err == nil) != (mode == "exit") || writes != 1 {
				t.Fatal("wrong release decision", mode, err)
			}
			if mode == "exit" {
				if g.unreleasedID != "" || proc.closes != 1 || g.witness != nil {
					t.Fatal("witness retained")
				}
			} else if g.unreleasedID != id || g.origin != origin {
				t.Fatal("cleanup obligation lost")
			}
			finish()
			finish = func() {}
			b, err := os.ReadFile(filepath.Join(dir, recordFile))
			if err != nil {
				t.Fatal(err)
			}
			if mode == "exit" {
				if string(b) != string(slot("YIME3-C", hostTarget{}, nil)) {
					t.Fatal("missing durable clean slot")
				}
			} else if len(b) != boundSize || (mode == "pending-on-disk" && string(b[:7]) != "YIME4-P") ||
				(mode != "pending-on-disk" && string(b[:7]) != "YIME4-R") {
				t.Fatal("unexpected slot rewrite")
			}
		})
	}
}
