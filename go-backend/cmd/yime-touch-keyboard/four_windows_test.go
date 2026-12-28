//go:build windows && (amd64 || arm64)

package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/tsaanghwang/Yime/go-backend/internal/tsffrontend"
)

func TestFourInstalledActions(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	s := &autoUITestSession{}
	a, _ := autoUIFixture(t, func(hostTarget) (frontendSession, error) { return s, nil })
	attachFour(t, a)
	a.o.Preview, a.o.TrayPreview = false, false
	a.o.NativeCN = true
	settleAutoUI(t, a, time.Now(), func() bool { return a.tsf == s })
	tap := func(label string) { nativeTap(t, a, findFour(t, a, label)) }
	tap("strip.a")
	tap("Shift")
	tap("N10")
	tap("中文")
	tap("q")
	tap("q")
	tap("Backspace")
	tap("⌨")
	tap("符")
	tap("÷")
	tap("返回")
	tap("⌨")
	tap("↑")
	if got := fmt.Sprint(s.texts); got != "[a  q q  ÷ ]" || fmt.Sprint(s.keys) != "[ PairDouble   Backspace  LineUp]" || s.edits != 7 || len(a.preview.editor.text) != 0 {
		t.Fatalf("%q %q %s", s.texts, s.keys, a.touchMessage)
	}
	// Paired marks and text stay TSF edits. Only the edit keys are key events.
	if fmt.Sprint(s.hostKeys) != "[Backspace LineUp]" {
		t.Fatalf("wrong route: %v", s.hostKeys)
	}
	tap("英文")
	for _, lang := range []string{"中文", "英文"} {
		before := s.edits
		for _, label := range []string{"⇤", "←", "↑", "↓", "→", "⇥", "Page Up", "Page Down"} {
			tap(label)
		}
		if s.edits != before+8 || fmt.Sprint(s.keys[before:]) != "[LineStart ArrowLeft LineUp LineDown ArrowRight LineEnd PageUp PageDown]" {
			t.Fatalf("navigation %s: %v", lang, s.keys[before:])
		}
		tap(lang)
	}
	tap("N09")
	tap("Page Down")
	tap("Page Up")
	tap("⇤")
	if s.edits != 23 || a.preview.snapshot.State.RawInput == "" {
		t.Fatal("raw codes must not go to host")
	}
	if len(s.hostKeys) != 18 {
		t.Fatalf("navigation must use the key route: %v", s.hostKeys)
	}
	a.autoFocusChanged()
	tap("strip.b")
	if s.edits != 23 || a.preview.snapshot.State.RawInput != "" {
		t.Fatal("focus loss did not revoke composition")
	}
}

// The application owns what a delivered key does. The frontend only separates
// delivered, known not delivered, and unknown.
func TestFourHostKeyOutcomes(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	first, second := &autoUITestSession{}, &autoUITestSession{}
	next := frontendSession(first)
	a, _ := autoUIFixture(t, func(hostTarget) (frontendSession, error) { return next, nil })
	attachFour(t, a)
	a.o.Preview, a.o.TrayPreview = false, false
	a.o.NativeCN = true
	now := time.Now()
	settleAutoUI(t, a, now, func() bool { return a.tsf == first })
	tap := func(label string) { nativeTap(t, a, findFour(t, a, label)) }
	set := func(s *autoUITestSession, err error) { s.mu.Lock(); s.keyErr = err; s.mu.Unlock() }

	for _, noOp := range []error{tsffrontend.ErrKeyExpired, tsffrontend.ErrKeyModifierHeld, tsffrontend.ErrKeyNotSent} {
		set(first, noOp)
		tap("←")
		if a.tsf != first || a.host.blocked || a.preview.fault || a.touchMessage != noOp.Error() {
			t.Fatalf("an undelivered key must keep the session: %v / %s", noOp, a.touchMessage)
		}
	}
	set(first, nil)
	tap("←")
	tap("strip.a")
	if fmt.Sprint(first.keys) != "[ArrowLeft ArrowLeft ArrowLeft ArrowLeft ]" || first.texts[4] != "a" || len(first.hostKeys) != 4 || a.host.blocked || a.touchMessage != "" {
		t.Fatalf("a fresh tap after an undelivered key: %v %q %s", first.keys, first.texts, a.touchMessage)
	}

	// Delivered, then the target changed. Known outcome, so no review.
	set(first, &tsffrontend.KeySettledError{Delivered: true})
	next = second
	tap("Backspace")
	if a.host.blocked || a.tsf != nil || first.edits != 6 {
		t.Fatal("a settled key must end the session without review")
	}
	settleAutoUI(t, a, now.Add(2*time.Second), func() bool { return a.tsf == second })
	if second.edits != 0 {
		t.Fatal("the new session replayed the settled key")
	}
	tap("→")
	if fmt.Sprint(second.hostKeys) != "[ArrowRight]" || a.host.blocked {
		t.Fatalf("a fresh key after recovery: %v", second.hostKeys)
	}

	// A lost receipt may mean the application received the key. Stop.
	set(second, errors.New("lost key receipt"))
	tap("Backspace")
	if !a.host.blocked || second.edits != 2 {
		t.Fatal("an unknown key outcome must wait for review")
	}
	tap("←")
	tap("strip.a")
	if second.edits != 2 {
		t.Fatal("input continued after an unknown key outcome")
	}
}

type pasteFocusSession struct {
	*autoUITestSession
	target *hostTarget
}

func (s *pasteFocusSession) Key(key string) error {
	err := s.autoUITestSession.Key(key)
	s.target.Focus++ // First local focus check after Key sees a different target.
	return err
}

func TestFourPasteReceiptThenFocusChange(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		review bool
	}{
		{"delivered", nil, false},
		{"not-sent", tsffrontend.ErrKeyNotSent, false},
		{"lost", errors.New("lost key receipt"), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			first := &pasteFocusSession{autoUITestSession: &autoUITestSession{keyErr: tc.err}}
			next := &autoUITestSession{}
			var peer frontendSession = first
			a, target := autoUIFixture(t, func(hostTarget) (frontendSession, error) { return peer, nil })
			first.target = target
			attachFour(t, a)
			a.o.Preview, a.o.TrayPreview, a.o.NativeCN = false, false, true
			now := time.Now()
			settleAutoUI(t, a, now, func() bool { return a.tsf == first })
			old := a.host.ticket()
			a.host.unknownCounts = map[string]uint64{"Ctrl+V": 2}
			peer = next
			touchKey(t, a, 1, "Ctrl")()
			touchKey(t, a, 1, "strip.v")()
			if fmt.Sprint(first.hostKeys) != "[CtrlV]" || a.tsf != nil || a.host.blocked != tc.review || a.nativeCN.ctrlActive() {
				t.Fatalf("keys=%v connected=%t review=%t status=%s", first.hostKeys, a.tsf != nil, a.host.blocked, a.status)
			}
			wantTarget, wantCount, wantOutcome := hostTarget{}, uint64(2), "已交付；重新连接"
			if tc.review {
				wantTarget, wantCount, wantOutcome = old.target, 3, "待核对"
			} else if tc.err != nil {
				wantOutcome = "明确未执行"
			}
			if a.host.reviewTarget != wantTarget || a.host.unknownCounts["Ctrl+V"] != wantCount ||
				a.host.lastAction != "Ctrl+V" || a.host.lastOutcome != wantOutcome {
				t.Fatalf("review target=%v counts=%v outcome=%s", a.host.reviewTarget, a.host.unknownCounts, a.host.lastOutcome)
			}
			*target = old.target
			if a.host.valid(old) {
				t.Fatal("focus return revived old ticket")
			}
			if tc.review {
				a.pollAutoFocus(now.Add(time.Second))
				if !a.host.blocked || a.host.reviewTarget != old.target || a.host.unknownCounts["Ctrl+V"] != 3 {
					t.Fatal("lost receipt allowed rediscovery")
				}
				return
			}
			settleAutoUI(t, a, now.Add(2*time.Second), func() bool { return a.tsf == next })
			if next.edits != 0 || first.edits != 1 || a.host.valid(old) {
				t.Fatal("rediscovery replayed paste or revived old ticket")
			}
			touchKey(t, a, 1, "strip.a")()
			if fmt.Sprint(next.texts) != "[a]" {
				t.Fatal("fresh input failed after rediscovery")
			}
		})
	}
}

// Independent snapshots of the reviewed Yime-Touch-Preview.html boards array.
// Compare every rectangle, KLE legend, character-key flag and homing mark.
func TestFourReviewedBoards(t *testing.T) {
	a := nativeCNFixture(t)
	attachFour(t, a)
	pages := a.nativeCN.four.pages
	for i, want := range []string{
		"eddddb38c047326c1eabe8151e13b9b59dc057c5a4c3b7148fc4fa98676020a0",
		"451d6b81b6770fecdecbffb742371814a8a2b19ab3091d1c31b9cea3818c9f72",
		"540b0aa743faf9763870004873b37c8124f62879d5d12e5d8efe963d948b79f2",
		"190f77b1fbab5c721d8140b74924b87811259a25a6d82c3a9125bf043ff392d0",
	} {
		keys := [][]nativeCNKey{pages[0][0], pages[0][1], pages[1][0], pages[2][0]}[i]
		h := sha256.New()
		for _, k := range keys {
			if k.extra.idle {
				continue
			}
			label := k.Legend
			switch label {
			case "Tab":
				label = "↑ Esc\nTab"
			case "Backspace":
				label = "↑ Del\nBackspace"
			case "空格", "Space":
				label = "⎵"
			}
			q := k.RectU
			cap, home := 0, 0
			if k.Layers != nil {
				cap = 1
			}
			if k.extra.home {
				home = 1
			}
			fmt.Fprintf(h, "%g,%g,%g,%g:%s%d%d\n", q[0], q[1], q[2], q[3], label, cap, home)
		}
		if got := fmt.Sprintf("%x", h.Sum(nil)); got != want {
			t.Errorf("board %s changed: %s", trayBoards[i], got)
		}
	}
}

func attachFour(t *testing.T, a *ui) {
	t.Helper()
	v, err := newTrayView(filepath.Join("..", "..", ".."), a.s.Board.LayoutID, a.o.InstalledTSF)
	if err != nil {
		t.Fatal(err)
	}
	a.nativeCN = v
	a.o.TrayPreview = true
	a.o.Preview = true
	v.selectBoard(0, 0)
	a.sizeFour(rect{0, 0, 1920, 1080})
	a.fourGeometry()
}
func findFour(t *testing.T, a *ui, label string) string {
	t.Helper()
	for _, k := range a.nativeCN.spec.Keys {
		if label == k.Legend || label == k.ID || k.Layers["bottomLeft"].Legend == label {
			return k.ID
		}
	}
	t.Fatalf("missing %s", label)
	return ""
}
func TestFourBoardSwitchAndActions(t *testing.T) {
	a := nativeCNFixture(t)
	attachFour(t, a)
	f := a.nativeCN.four
	tap := func(s string) { nativeTap(t, a, findFour(t, a, s)) }
	swipe := func(s string, dir int32) {
		x, y := nativePoint(t, a, findFour(t, a, s))
		a.down(1, x, y)
		a.up(1, x, y+dir*int32(f.unitY*.55))
	}
	output := func(s string) {
		t.Helper()
		if got := string(a.preview.editor.text); got != s {
			t.Fatalf("got %q; want %q; %s", got, s, a.touchMessage)
		}
	}
	tap("strip.a")
	swipe("strip.b", -1)
	tap("Shift")
	tap("strip.c")
	swipe("N03", -1)
	swipe("N02", -1)
	swipe("N07", -1)
	swipe("N09", -1)
	swipe("N17", 1)
	output("aBC、，。¹₋")
	tap("Shift")
	tap("N10")
	tap("strip.d")
	tap("Shift")
	tap("N10")
	tap("strip.e")
	output("aBC、，。¹₋“d”e")
	tap("中文")
	tap("strip.±")
	tap("Shift Lock")
	tap("q")
	tap("q")
	tap("Shift Lock")
	tap("u")
	tap("◌̈")
	tap("◌̌")
	output("aBC、，。¹₋“d”e±QQǚ")
	tap("⌨")
	tap("q")
	tap("⇧")
	tap("a")
	swipe("2", 1)
	tap("符")
	tap("/")
	tap("英")
	tap("、")
	output("aBC、，。¹₋“d”e±QQǚqA₂/、")
	tap("返回")
	swipe("N09", -1)
	tap("⌨")
	output("aBC、，。¹₋“d”e±QQǚqA₂/、、")
	if f.mode != 0 || f.lang != 0 {
		t.Fatal("wrong return language or page")
	}
	tap("N09")
	raw := a.preview.snapshot.State.RawInput
	if raw == "" {
		t.Fatal("no composition", a.touchMessage)
	}
	tap("⌨")
	tap("符")
	tap("中")
	tap("+")
	if a.preview.snapshot.State.RawInput != raw {
		t.Fatal("lost pending raw input")
	}
	swipe("返回", -1)
	if a.preview.snapshot.State.RawInput != "" {
		t.Fatal("Esc did not cancel")
	}
	tap("返回")
	tap("⌨")
	tap("←")
	swipe("Backspace", -1)
	output("aBC、，。¹₋“d”e±QQǚqA₂/、")
}
func TestFourLongPress(t *testing.T) {
	a := nativeCNFixture(t)
	attachFour(t, a)
	nativeTap(t, a, findFour(t, a, "中文"))
	nativeTap(t, a, findFour(t, a, "Shift"))
	x, y := nativePoint(t, a, findFour(t, a, "="))
	a.down(1, x, y)
	g := a.nativeCN.contacts[1]
	if g.delay != 460*time.Millisecond || len(g.popup) != 1 {
		t.Fatal(g)
	}
	g.started = time.Now().Add(-time.Second)
	b := a.nativePopupBox(g, 0)
	a.up(1, (b.L+b.R)/2, (b.T+b.B)/2)
	if string(a.preview.editor.text) != "±" {
		t.Fatal("wrong popup")
	}
}
func TestFourBoardDimensions(t *testing.T) {
	a := nativeCNFixture(t)
	attachFour(t, a)
	w, h, _ := a.fourGeometry()
	a.o.NativeCNWide = true
	ww, hh, _ := a.fourGeometry()
	if ww != 1920 || ww <= w || h != hh {
		t.Fatal(w, h, ww, hh)
	}
	f := a.nativeCN.four
	a.sizeFour(rect{0, 0, 680, 940})
	w, h, _ = a.fourGeometry()
	if w != 680 || f.mode != compact48 || len(a.nativeCN.spec.Keys) != 60 {
		t.Fatal(w, h, f.mode)
	}
	a.sizeFour(rect{0, 0, 720, 940})
	w, h, _ = a.fourGeometry()
	if w != 720 || f.mode != wide56 || len(f.pages[0][0]) != 82+26 || len(f.pages[0][1]) != 82+20 {
		t.Fatal(w, h, f.mode)
	}
}
func TestFourTrayAndRender(t *testing.T) {
	a, _ := trayFixture(t, true)
	a.stopAutoFocus()
	a.host, a.follow = nil, nil
	a.o.InstalledTSF = false
	attachFour(t, a)
	defer a.nativeCN.fonts.close()
	for i, label := range []string{"cn13", "en14a", "compact01", "symbols05", "symbols05en", "compact01en"} {
		a.nativeCN.selectBoard([]int{0, 0, 1, 2, 2, 1}[i], []int{0, 1, 0, 0, 1, 1}[i])
		if dir := os.Getenv("YIME_TEST_FOUR_RENDER"); dir != "" {
			if !a.resize() {
				t.Fatal("resize")
			}
			if err := a.screenshot(filepath.Join(dir, label+".png")); err != nil {
				t.Fatal(err)
			}
		}
		nativeTap(t, a, findFour(t, a, "⌧"))
		assertTrayVisibility(t, a, trayUserHidden)
		a.trayCallback(0, trayIconID<<16|0x400)
		assertTrayVisibility(t, a, trayVisible)
	}
}

func TestFourPanelPending(t *testing.T) {
	a, _ := trayFixture(t, true)
	attachFour(t, a)
	a.nativeCN.selectBoard(wide56, 0)
	a.fourGeometry()
	a.host.blocked = true
	old := a.host.current()
	a.host.reviewTarget = old
	a.host.send = nil
	tap := func(cmd string) {
		for _, key := range a.nativeCN.spec.Keys {
			if key.Action.Value == cmd && key.Action.Kind == "command" {
				touchKey(t, a, 7, key.ID)()
				return
			}
		}
		t.Fatal("missing ", cmd)
	}
	for i := 0; i < 4; i++ {
		oldWidth := a.o.NativeCNWide
		tap("settings")
		m := &a.nativeCN.prefs
		if !m.open || oldWidth != a.o.NativeCNWide {
			t.Fatal("gear")
		}
		m.bounds = rect{0, 0, 1200, 640}
		for j := 1; j < len(fourPrefKeys); j++ {
			gridTap(a, m.box(j))
		}
		if !a.host.blocked || !m.open || a.nativeCN.lock == "shiftLock" || a.o.NativeCNWide != oldWidth || a.nativeCN.four.mode != wide56 || a.nativeCN.four.lang != i%2 || a.preferredHostMode != "" {
			t.Fatal("read only")
		}
		x, y := gridCenter(m.box(0))
		a.down(51, x, y)
		a.move(51, x, y+300)
		a.up(51, x, y)
		if !m.open {
			t.Fatal("stale release")
		}
		gridTap(a, m.box(0))
		if m.open || !a.host.blocked {
			t.Fatal("return")
		}
		tap("language")
		if a.nativeCN.four.lang != (i+1)%2 {
			t.Fatal("language")
		}
		tap("ctrl")
		if !a.host.blocked || a.host.reviewTarget != old || len(a.nativeCN.contacts) > 0 || len(a.nativeCN.latched) > 0 || a.host.valid(a.host.ticket()) {
			t.Fatal("gate")
		}
	}
}

func TestFourBoardsPending(t *testing.T) {
	a, _ := trayFixture(t, true)
	attachFour(t, a)
	a.nativeCN.selectBoard(wide56, 0)
	a.fourGeometry()
	a.host.blocked = true
	a.host.send = nil
	old := a.host.current()
	a.host.reviewTarget = old
	check := func(mode int) {
		if a.nativeCN.four.mode != mode || !a.host.blocked || a.host.reviewTarget != old || a.host.valid(a.host.ticket()) || len(a.nativeCN.contacts) > 0 || a.currentGrid() != nil || a.preview.snapshot.State.RawInput != "" {
			t.Fatal("guard", mode, a.nativeCN.four.mode)
		}
	}
	for i := 0; i < 6; i++ {
		gridToggle(t, a, i%2)
		check(wide56)
		touchKey(t, a, 7, "⌨")()
		check(compact48)
		gridTap(a, a.nativeCN.four.candidateStrip())
		check(compact48)
		touchKey(t, a, 7, "符")()
		check(symbols48)
		gridTap(a, a.nativeCN.four.candidateStrip())
		check(symbols48)
		touchKey(t, a, 7, "返回")()
		check(compact48)
		touchKey(t, a, 7, "⌨")()
		check(wide56)
	}
}

func TestFourProtectedGrid(t *testing.T) {
	for _, mode := range []int{wide56, compact48, symbols48} {
		a, _ := trayFixture(t, true)
		longGridFixture(t, a, mode)
		gridToggle(t, a, 0)
		b := a.currentGrid()
		if b == nil {
			t.Fatal("missing fixture grid")
		}
		before := a.preview.stamp()
		a.host.blocked = true
		a.host.send = nil
		a.host.reviewTarget = a.host.current()
		gridTap(a, b.cell(0))
		gridToggle(t, a, 1)
		if !a.host.blocked || a.preview.stamp() != before || a.currentGrid() != b || len(a.nativeCN.contacts) != 0 {
			t.Fatal("grid changed", mode)
		}
	}
}

func TestFourStyle(t *testing.T) {
	a, _ := trayFixture(t, true)
	attachFour(t, a)
	a.nativeCN.selectBoard(wide56, 0)
	a.fourGeometry()
	m := &a.nativeCN.prefs
	a.host.blocked = true
	a.host.send = nil
	a.host.reviewTarget = a.host.current()
	m.open = true
	for _, b := range []rect{{0, 0, 843, 639}, {0, 0, 2993, 1033}} {
		m.bounds = b
		for _, page := range []int{0, 1, 2, 3, 4} {
			m.page = min(page, 3)
			m.pad = page == 4
			for i := 0; i < 29; i++ {
				if m.cmd(i) == "" {
					continue
				}
				x, y := gridCenter(m.box(i))
				for j := 0; j < 29; j++ {
					if inside(m.box(j), x, y) != (i == j) {
						t.Fatal("box", i, j)
					}
				}
			}
		}
		m.pad = false
		gridTap(a, m.box(11))
		if m.page != 1 {
			t.Fatal("tab")
		}
		a.o.KeySound = "click"
		for i := 1; i <= 9; i++ {
			gridTap(a, m.box(i))
		}
		if !a.host.blocked || m.blue || a.o.KeySound != "click" {
			t.Fatal("readonly")
		}
		gridTap(a, m.box(12))
		gridTap(a, m.box(2))
		if !m.ruler || !m.open || !a.host.blocked {
			t.Fatal("ruler")
		}
		gridTap(a, m.box(10))
	}
	for _, k := range []string{"ocean", "fontM", "candL", "sound"} {
		if !a.fourStyleChoice(k) {
			t.Fatal(k)
		}
	}
	if !m.blue || m.face != 1 || m.candPx(100) != 100 || a.o.KeySound != "off" || !a.host.blocked {
		t.Fatal("style")
	}
}

func TestFourCal(t *testing.T) {
	a, _ := trayFixture(t, true)
	attachFour(t, a)
	a.h = 0
	a.ppm = 9
	a.host.blocked = true
	m := &a.nativeCN.prefs
	m.open = true
	m.bounds = rect{0, 0, 2993, 1033}
	gridTap(a, m.box(13))
	if m.page != 3 {
		t.Fatal("tab")
	}
	for i := 1; i <= 7; i++ {
		gridTap(a, m.box(i))
	}
	if m.symbols || m.pad || a.ppm != 9 || !a.host.blocked {
		t.Fatal("read only")
	}
	for _, k := range []string{"plus", "physicalReset", "measure", "measure:9", "measure:0", "measure:apply"} {
		if !m.fourCalibrate(a, k) {
			t.Fatal(k)
		}
	}
	if a.ppm != 10 || m.pad {
		t.Fatal("calibration")
	}
	m.digits = "0"
	if m.fourCalibrate(a, "measure:apply") || a.ppm != 10 {
		t.Fatal("bad input")
	}
	m.fourCalibrate(a, "physicalReset")
	if a.ppm != 9 || !a.host.blocked {
		t.Fatal("reset")
	}
}

func TestFourSizing(t *testing.T) {
	m := fourPreferences{}
	if m.cmd(1) != "symbols26" || m.cmd(2) != "ids26" || m.cmd(3) != "developer" {
		t.Fatal("display")
	}
	m.page = 3
	for i, k := range []string{"back", "zoomTab", "fitTab", "physicalTab", "minus", "reset", "plus", "", "", ""} {
		if m.cmd(i) != k {
			t.Fatal(i, k)
		}
	}
	m.pad = true
	for i := 1; i <= 9; i++ {
		if m.cmd(i) != "" {
			t.Fatal("hidden button")
		}
	}
}

func TestFourWidth(t *testing.T) {
	a, _ := trayFixture(t, true)
	attachFour(t, a)
	a.h = 0
	a.ppm = 8.576
	a.host.blocked = true
	a.host.send = nil
	v := a.nativeCN
	f := v.four
	for _, width := range []int{5120, 2994, 2993, 2992, 2400, 1920, 1600} {
		a.sizeFour(rect{0, 0, int32(width), 2160})
		v.selectBoard(wide56, 0)
		a.fourAdjustWidth("reset")
		w, h, _ := a.fourGeometry()
		if !a.fourAdjustWidth("width") {
			t.Fatal("fit")
		}
		ww, hh, _ := a.fourGeometry()
		if ww != width || hh != h || width < 2993 && f.unitX != f.unitY || width >= 2993 && w != 2993 {
			t.Fatal(width, w, h, ww, hh)
		}
		if width > 3100 {
			if !a.fourAdjustWidth("plus") {
				t.Fatal("height")
			}
			a.fourAdjustWidth("reset")
		}
		if !a.fourAdjustWidth("minus") && width > 2993 {
			t.Fatal("minus")
		}
		x, y, _ := a.fourGeometry()
		if x != ww || y > hh || width == 5120 && y >= hh {
			t.Fatal(x, y)
		}
		if v.prefs.delta[0] != 0 && !a.fourAdjustWidth("plus") {
			t.Fatal("plus")
		}
		v.selectBoard(compact48, 0)
		a.fourAdjustWidth("minus")
		v.selectBoard(wide56, 0)
		r, ry, _ := a.fourGeometry()
		if r != width || ry != hh {
			t.Fatal("switch")
		}
		a.fourAdjustWidth("reset")
		if !a.o.NativeCNWide {
			t.Fatal("reset affected fit")
		}
		a.fourAdjustWidth("width")
		rw, rh, _ := a.fourGeometry()
		if rw != w || rh != h || a.o.NativeCNWide || a.ppm != 8.576 || !a.host.blocked {
			t.Fatal("reset")
		}
		t.Log(width, w, h, ww, hh, x, y, rw, rh)
	}
}

func TestFourSplit(t *testing.T) {
	a, _ := trayFixture(t, true)
	attachFour(t, a)
	a.h = 0
	a.ppm = 8.576
	a.sizeFour(rect{0, 0, 5120, 2160})
	v := a.nativeCN
	v.selectBoard(wide56, 0)
	m := &v.prefs
	m.open = true
	m.page = 3
	m.bounds = rect{0, 0, 2993, 1033}
	a.host.blocked = true
	a.host.send = nil
	for i := 1; i <= 3; i++ {
		gridTap(a, m.box(i))
		if m.section != i-1 {
			t.Fatal("section")
		}
		for j := 4; j <= 6; j++ {
			gridTap(a, m.box(j))
		}
	}
	if m.pad || a.ppm != 8.576 || a.o.NativeCNWide || m.delta[0] != 0 || !a.host.blocked {
		t.Fatal("read only")
	}
	a.fourAdjustWidth("plus")
	a.fourAdjustWidth("width")
	m.digits = "99"
	m.base = a.ppm
	if !m.fourCalibrate(a, "measure:apply") || a.ppm <= m.base || m.delta[0] != 1 || !a.o.NativeCNWide {
		t.Fatal("physical")
	}
	calibrated := a.ppm
	a.fourAdjustWidth("reset")
	if a.ppm != calibrated || m.delta[0] != 0 || !a.o.NativeCNWide {
		t.Fatal("zoom")
	}
	a.fourAdjustWidth("width")
	if a.ppm != calibrated || a.o.NativeCNWide {
		t.Fatal("width")
	}
	m.fourCalibrate(a, "physicalReset")
	if a.ppm != 8.576 || !a.host.blocked {
		t.Fatal("restore")
	}
}

func TestFourDeveloper(t *testing.T) {
	a, _ := trayFixture(t, true)
	attachFour(t, a)
	a.h = 0
	a.ppm = 8.576
	a.sizeFour(rect{0, 0, 5120, 2160})
	v := a.nativeCN
	v.selectBoard(wide56, 0)
	m := &v.prefs
	m.developer = true
	if m.cmd(1) != "quiet" || m.cmd(3) != "" {
		t.Fatal("developer routing")
	}
	f := v.four
	w, h, _ := a.fourGeometry()
	bh := int(f.bandHeight())
	f.noBand = true
	x, y, _ := a.fourGeometry()
	if x != w || f.bandHeight() != 0 || bh <= 0 || h-y < bh-1 || h-y > bh+1 {
		t.Fatal(w, h, x, y, bh)
	}
}

func TestFourGearDrag(t *testing.T) {
	f := &fourBoards{unitY: 160}
	if f.pullGear(100, 0) {
		t.Fatal("status enabled")
	}
	f.noBand = true
	if f.pullGear(8, 8) || !f.pullGear(-30, 0) || !f.pullGear(0, 30) {
		t.Fatal("gear threshold")
	}
}

func TestFourTrio(t *testing.T) {
	a, _ := trayFixture(t, true)
	attachFour(t, a)
	a.h = 0
	a.ppm = 8.576
	v := a.nativeCN
	f := v.four
	f.noBand = true
	for mode := 0; mode < 3; mode++ {
		for lang := 0; lang < 2; lang++ {
			v.selectBoard(mode, lang)
			a.sizeFour(rect{0, 0, 5120, 2160})
			a.fourGeometry()
			bar := f.reviewStrip()
			gears := 0
			for _, k := range v.spec.Keys {
				if k.Action.Value != "settings" && k.Action.Value != "hideToTray" {
					continue
				}
				b := a.nativeKeyBox(k)
				if k.Action.Value == "settings" {
					gears++
				}
				if b.L < bar.R && bar.L < b.R && b.T < bar.B && bar.T < b.B {
					t.Fatalf("overlap %d %d %v %v", mode, lang, bar, b)
				}
			}
			if gears != 1 {
				t.Fatal(mode, lang, gears)
			}
		}
	}
}

// The settings panel is not an acknowledgement. A verified read-only probe
// permits the independent button on the original target; it never sends an
// edit, unlocks another document, or revives the old gesture.
func TestFourReviewAndSettingsShareProtection(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	first := &autoUITestSession{keyErr: errors.New("host receipt unknown")}
	second := &autoUITestSession{}
	next := frontendSession(first)
	a, current := autoUIFixture(t, func(hostTarget) (frontendSession, error) { return next, nil })
	attachFour(t, a)
	a.o.Preview, a.o.TrayPreview = false, false
	a.o.NativeCN = true
	now := time.Now()
	settleAutoUI(t, a, now, func() bool { return a.tsf == first })
	origin := *current
	tap := func(label string) { nativeTap(t, a, findFour(t, a, label)) }
	tap("Backspace")
	if !a.host.blocked || a.host.reviewTarget != origin || first.edits != 1 {
		t.Fatal("missing original review")
	}
	next = second
	*current = hostTarget{31, 32, 33, 34}
	a.autoFocusChanged()
	settleAutoUI(t, a, now.Add(2*time.Second), func() bool { return a.review.ok && a.review.target == *current })
	if a.reviewReady() || a.tsf != nil || !a.host.blocked {
		t.Fatal("foreign probe unlocked input")
	}
	a.review.button = rect{15, 15, 90, 60}
	gridTap(a, a.review.button)
	if !a.host.blocked {
		t.Fatal("foreign acknowledgement unlocked")
	}
	tap("Backspace")
	if _, edits, _ := second.counts(); edits != 0 {
		t.Fatal("foreign edit")
	}
	*current = origin
	a.autoFocusChanged()
	settleAutoUI(t, a, now.Add(4*time.Second), func() bool { return a.reviewReady() })
	// Open/close through the real gear, then toggle the original developer preference.
	for _, key := range a.nativeCN.spec.Keys {
		if key.Action.Value == "settings" {
			nativeTap(t, a, key.ID)
			break
		}
	}
	m := &a.nativeCN.prefs
	if !m.open || !a.host.blocked {
		t.Fatal("settings acknowledged unknown delivery")
	}
	m.bounds = rect{0, 0, 1200, 640}
	gridTap(a, m.box(3))
	gridTap(a, m.box(1))
	if !a.nativeCN.four.noBand || !a.host.blocked {
		t.Fatal("hide band cleared protection or did not toggle")
	}
	gridTap(a, m.box(0))
	if m.open || !a.host.blocked {
		t.Fatal("settings return cleared protection")
	}
	// Make the button available in the same candidate region used by drawFour.
	bar := a.nativeCN.four.reviewStrip()
	bar.L += (bar.R - bar.L) / 2
	a.review.button = bar
	x, y := gridCenter(bar)
	a.down(71, x, y)
	a.move(71, bar.L-2, y)
	a.up(71, x, y)
	if !a.host.blocked {
		t.Fatal("drag into confirmation acknowledged")
	}
	a.review.button = bar
	gridTap(a, bar)
	if a.host.blocked || a.host.reviewTarget != (hostTarget{}) {
		t.Fatal("explicit review did not clear latch")
	}
	settleAutoUI(t, a, now.Add(6*time.Second), func() bool { return a.tsf == second })
	if _, edits, _ := second.counts(); edits != 0 {
		t.Fatal("review replayed old action")
	}
	tap("strip.a")
	if _, edits, _ := second.counts(); edits != 1 {
		t.Fatal("new gesture not delivered")
	}
}
