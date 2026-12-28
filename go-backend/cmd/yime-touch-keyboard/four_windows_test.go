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
			peer = next
			touchKey(t, a, 1, "Ctrl")()
			touchKey(t, a, 1, "strip.v")()
			if fmt.Sprint(first.hostKeys) != "[CtrlV]" || a.tsf != nil || a.host.blocked != tc.review || a.nativeCN.ctrlActive() {
				t.Fatalf("keys=%v connected=%t review=%t status=%s", first.hostKeys, a.tsf != nil, a.host.blocked, a.status)
			}
			*target = old.target
			if a.host.valid(old) {
				t.Fatal("focus return revived old ticket")
			}
			if tc.review {
				a.pollAutoFocus(now.Add(time.Second))
				if !a.host.blocked || a.follow.pending {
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
