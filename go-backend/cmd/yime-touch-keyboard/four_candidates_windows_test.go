//go:build windows && (amd64 || arm64)

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/tsaanghwang/Yime/go-backend/internal/keyboardlab"
)

func longGridFixture(t *testing.T, a *ui, mode int) {
	t.Helper()
	var rows strings.Builder
	for i := 0; i < 83; i++ {
		fmt.Fprintf(&rows, "长表%02d\tz\t%d\n", i, 200-i)
	}
	a.preview = previewWithRows(t, rows.String())
	attachFour(t, a)
	a.nativeCN.selectBoard(mode, 0)
	a.fourGeometry()
	previewAction(t, a.preview, "input", "z", "")
}
func gridCenter(b rect) (int32, int32) { return (b.L + b.R) / 2, (b.T + b.B) / 2 }
func gridTap(a *ui, box rect) {
	x, y := gridCenter(box)
	a.down(1, x, y)
	a.up(1, x, y)
}
func gridToggle(t *testing.T, a *ui, side int) {
	t.Helper()
	f := a.nativeCN.four
	if f.mode != wide56 {
		gridTap(a, f.compactToggles()[side])
		return
	}
	for _, k := range a.nativeCN.spec.Keys {
		if k.Action.Value == "candidateToggle" {
			if side == 0 {
				nativeTap(t, a, k.ID)
				return
			}
			side--
		}
	}
	t.Fatal("missing toggle")
}

func TestFourGridEveryPage(t *testing.T) {
	for _, mode := range []int{wide56, compact48, symbols48} {
		a := nativeCNFixture(t)
		longGridFixture(t, a, mode)
		p := a.preview
		if err := p.page(1); err != nil {
			t.Fatal(err)
		}
		before := p.stamp()
		gridToggle(t, a, 0)
		b := a.currentGrid()
		if b == nil || !b.more || len(b.items) >= 83 {
			t.Fatalf("open mode %d: %s", mode, a.touchMessage)
		}
		if mode == wide56 {
			nativeTap(t, a, findFour(t, a, "Page Down"))
			if b.first() != 18 {
				t.Fatal("page down", b.offset)
			}
			nativeTap(t, a, findFour(t, a, "Page Up"))
			if b.first() != 0 {
				t.Fatal("page up")
			}
		}
		for n := 0; n < 20; n++ {
			x, y := gridCenter(b.cell(b.first() + b.cols*(b.rows-1)))
			end := y - int32(b.rowHeight()*3.9)
			a.down(3, x, y)
			a.move(3, x, end)
			a.up(3, x, end)
			if n == 0 && b.first() == 0 {
				t.Fatal("drag did not advance")
			}
			if !b.more && b.limit() == len(b.items) {
				break
			}
		}
		if b.more || len(b.items) != 83 || b.limit() != 83 {
			t.Fatalf("end: %d %d %s", len(b.items), b.limit(), a.touchMessage)
		}
		for i, item := range b.items {
			if item.text != fmt.Sprintf("长表%02d", i) || item.page != i/9 {
				t.Fatalf("page order %d %+v", i, item)
			}
		}
		gridTap(a, b.cell(83)) // unused last slot covers keys
		if p.stamp() != before || p.snapshot.State.PageNumber != 1 || len(p.editor.text) != 0 {
			t.Fatal("browsing altered composition")
		}
		x, y := gridCenter(b.panel)
		old := b.offset
		if !a.gridWheel(120, x, y) || b.offset >= old {
			t.Fatal("wheel")
		}
		gridToggle(t, a, 1)
		if a.currentGrid() != nil || p.stamp() != before || p.snapshot.State.PageNumber != 1 {
			t.Fatal("collapse changed page")
		}
		gridToggle(t, a, 1)
		b = a.currentGrid()
		for b.more || b.limit() < len(b.items) {
			start := b.first()
			if err := a.scrollGrid(b.rows); err != nil || b.first() <= start {
				t.Fatal("cannot reach last page", err)
			}
		}
		x, y = gridCenter(b.cell(82))
		a.down(4, x, y)
		a.up(4, x, y)
		a.up(4, x, y)
		if string(p.editor.text) != "长表82" || a.currentGrid() != nil || p.snapshot.State.RawInput != "" {
			t.Fatalf("last selection: %q %s", string(p.editor.text), a.touchMessage)
		}
	}
}

func TestFourGridStaleAndCancel(t *testing.T) {
	for _, action := range []string{"cancel", "session", "wheel", "switch", "drag", "collapse"} {
		a := nativeCNFixture(t)
		longGridFixture(t, a, wide56)
		gridToggle(t, a, 0)
		b := a.currentGrid()
		x, y := gridCenter(b.cell(3))
		a.down(6, x, y)
		switch action {
		case "cancel":
			a.cancel()
		case "session":
			if err := a.preview.dispatch(keyboardlab.Event{Type: "clear"}); err != nil {
				t.Fatal(err)
			}
			if _, err := a.preview.sessions.(candidateReader).CandidatePage(b.stamp.session, b.stamp.revision, 0); err == nil {
				t.Fatal("old reader survived")
			}
		case "wheel":
			a.gridWheel(-120, x, y)
		case "switch":
			a.nativeCN.selectBoard(compact48, 0)
		case "drag":
			a.move(6, x+16, y)
		case "collapse":
			if err := a.toggleGrid(); err != nil {
				t.Fatal(err)
			}
		}
		a.up(6, x, y)
		if len(a.preview.editor.text) != 0 {
			t.Fatalf("stale commit after %s", action)
		}
	}
}

func TestFourGridInstalledSelection(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	s := &autoUITestSession{}
	a, _ := autoUIFixture(t, func(hostTarget) (frontendSession, error) { return s, nil })
	attachFour(t, a)
	a.o.Preview, a.o.TrayPreview, a.o.NativeCN = false, false, true
	settleAutoUI(t, a, time.Now(), func() bool { return a.tsf == s })
	previewAction(t, a.preview, "input", "p", "")
	gridToggle(t, a, 0)
	b := a.currentGrid()
	if b == nil || len(b.items) != 15 {
		t.Fatal(a.touchMessage)
	}
	x, y := gridCenter(b.cell(12))
	a.down(9, x, y)
	a.move(9, x, y-45)
	a.up(9, x, y-45)
	if s.edits != 0 {
		t.Fatal("drag caused host write")
	}
	a.down(3, x, y)
	a.up(3, x, y)
	a.up(3, x, y)
	if s.edits != 1 || s.texts[0] != b.items[12].text || len(a.preview.editor.text) != 0 {
		t.Fatalf("wrong host commit %v %s", s.texts, a.touchMessage)
	}
	previewAction(t, a.preview, "input", "p", "")
	gridToggle(t, a, 1)
	a.down(5, x, y)
	a.autoFocusChanged()
	a.up(5, x, y)
	if a.currentGrid() != nil || s.edits != 1 {
		t.Fatal("old grid survived focus change")
	}
}

func TestFourGridConfirmAndCompactSwipe(t *testing.T) {
	for _, mode := range []int{wide56, compact48} {
		a := nativeCNFixture(t)
		longGridFixture(t, a, mode)
		gridToggle(t, a, 1)
		if err := a.scrollGrid(3); err != nil {
			t.Fatal(err)
		}
		grid := a.currentGrid()
		want := grid.items[grid.first()].text
		nativeTap(t, a, findFour(t, a, "空格"))
		if string(a.preview.editor.text) != want || a.currentGrid() != nil {
			t.Fatal("Space did not confirm first visible item")
		}
	}
	a := nativeCNFixture(t)
	longGridFixture(t, a, compact48)
	for step, i := range []int{0, 3, 6, 9, 6, 3, 0} {
		start, _ := a.compactRange()
		if start+9*a.preview.snapshot.State.PageNumber != i || len(a.preview.editor.text) != 0 {
			t.Fatal("compact strip", i, start)
		}
		x, y := gridCenter(a.nativeCandidateBox(start, 9))
		dx := int32(-30)
		if step >= 3 {
			dx = 30
		}
		a.down(3, x, y)
		a.up(3, x+dx, y)
	}
}

func TestFourGridDictionary(t *testing.T) {
	data := os.Getenv("YIME_TEST_FOUR_DATA")
	if data == "" {
		t.Skip("optional checked four-board dictionary")
	}
	rt, err := keyboardlab.OpenRuntime(filepath.Join("..", "..", ".."), data)
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	a := nativeCNFixture(t)
	attachFour(t, a)
	p, err := newPreview(rt.Sessions, rt.LayoutID, true)
	if err != nil {
		t.Fatal(err)
	}
	a.preview = p
	// This path has no standalone dictionary row. Verify that the real
	// composer publishes a selectable sentence on both surfaces.
	for _, grid := range []bool{false, true} {
		p.editor = previewEditor{}
		for _, key := range "nihauwuoheNhau" {
			previewAction(t, p, "input", string(key), "")
			state := p.snapshot.State
			if len(state.Candidates) == 0 || len(p.editor.text) != 0 {
				t.Fatalf("missing prefix candidate or early commit at %q", state.RawInput)
			}
		}
		const want = "你好我很好"
		state := p.snapshot.State
		if len(p.editor.text) != 0 || state.Sentence == nil || len(state.Sentence.Segments) < 2 || len(state.Candidates) != 1 || state.Candidates[0].Text != want {
			t.Fatalf("sentence strip: %+v", state)
		}
		old := p.candidate(0)
		previewAction(t, p, "backspace", "", "")
		if p.selectCandidate(old) == nil || len(p.editor.text) != 0 {
			t.Fatal("stale sentence accepted")
		}
		previewAction(t, p, "input", "u", "")
		if grid {
			gridToggle(t, a, 0)
			b := a.currentGrid()
			if b == nil || len(b.items) != 1 {
				t.Fatal("sentence grid missing", a.touchMessage)
			}
			gridTap(a, b.cell(0))
		} else {
			gridTap(a, a.nativeCandidateBox(0, 1))
		}
		if string(p.editor.text) != want || p.snapshot.State.RawInput != "" {
			t.Fatalf("sentence grid=%v text=%q %s", grid, string(p.editor.text), a.touchMessage)
		}
		t.Logf("composed sentence grid=%v corrected and selected once: %s", grid, want)
	}

	for _, mode := range keyboardlab.Modes() {
		if err := p.switchMode(mode); err != nil {
			t.Fatal(err)
		}
		p.editor = previewEditor{}
		for i := 1; i <= 27; i++ {
			label := fmt.Sprintf("N%02d", i)
			previewAction(t, p, "input", a.nativeCN.codes[label], "")
			if !p.snapshot.State.HasNext {
				previewAction(t, p, "clear", "", "")
				continue
			}
			gridToggle(t, a, 0)
			b := a.currentGrid()
			if b == nil {
				t.Fatal(a.touchMessage)
			}
			if err := a.scrollGrid(b.rows); err != nil {
				t.Fatal(err)
			}
			last := b.limit() - 1
			t.Logf("%s %s: %d loaded, selecting #%d", mode, label, len(b.items), last+1)
			gridTap(a, b.cell(last))
			if last < 9 || string(p.editor.text) != b.items[last].text {
				t.Fatal("dictionary selection mismatch", a.touchMessage)
			}
			break
		}
		if p.snapshot.State.RawInput != "" || len(p.editor.text) == 0 {
			t.Fatal("no cross-page selection", mode)
		}
	}
}

func TestFourGridRender(t *testing.T) {
	dir := os.Getenv("YIME_TEST_FOUR_RENDER")
	if dir == "" {
		t.Skip("optional render directory")
	}
	a, _ := trayFixture(t, true)
	a.stopAutoFocus()
	a.host, a.follow = nil, nil
	a.o.InstalledTSF = false
	defer a.nativeCN.fonts.close()
	for _, mode := range []int{wide56, compact48} {
		longGridFixture(t, a, mode)
		if !a.resize() {
			t.Fatal("resize")
		}
		for _, view := range []string{"closed", "expanded", "scrolled"} {
			if view == "expanded" {
				gridToggle(t, a, 0)
			}
			if view == "scrolled" {
				if err := a.scrollGrid(4); err != nil {
					t.Fatal(err)
				}
			}
			if err := a.screenshot(filepath.Join(dir, fmt.Sprintf("grid%d-%s.png", mode, view))); err != nil {
				t.Fatal(err)
			}
		}
		a.nativeCN.fonts.close()
	}
}
