//go:build windows && (amd64 || arm64)

package main

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/tsaanghwang/Yime/go-backend/internal/keyboardlab"
	tk "github.com/tsaanghwang/Yime/go-backend/internal/touchkeyboard"
)

func nativeCNFixture(t *testing.T) *ui {
	t.Helper()
	root := filepath.Join("..", "..", "..")
	b, err := tk.Load(filepath.Join(root, "prototypes", "touch-terminal", "data", "physical-layout.json"))
	if err != nil {
		t.Fatal(err)
	}
	n, err := newNativeCNView(root, b.LayoutID)
	if err != nil {
		t.Fatal(err)
	}
	b.Bounds.Width, b.Bounds.Height = 18, 5.5
	n.workWidth = 1800
	return &ui{o: options{NativeCN: true}, s: tk.NewState(b), ppm: 4, border: 4, nativeCN: n, preview: previewFixture(t)}
}
func nativePoint(t *testing.T, a *ui, id string) (int32, int32) {
	t.Helper()
	for _, k := range a.nativeCN.spec.Keys {
		if k.ID == id {
			b := a.nativeKeyBox(k)
			return (b.L + b.R) / 2, (b.T + b.B) / 2
		}
	}
	t.Fatalf("missing %s", id)
	return 0, 0
}
func nativeTap(t *testing.T, a *ui, id string) {
	t.Helper()
	x, y := nativePoint(t, a, id)
	a.down(1, x, y)
	a.up(1, x, y)
}
func TestNativeCNGeometryAndLocks(t *testing.T) {
	a := nativeCNFixture(t)
	if len(a.nativeCN.spec.Keys) != 88 {
		t.Fatal("wrong inventory")
	}
	w, h, top := a.windowGeometry(a.ppm)
	a.o.NativeCNWide = true
	ww, hh, tt := a.windowGeometry(a.ppm)
	if w == ww || h != hh || top != 0 || tt != 0 {
		t.Fatalf("unexpected sizing %d %d %d %d %d %d", w, h, top, ww, hh, tt)
	}
	for _, step := range []struct {
		alt         bool
		lock, layer string
	}{
		{false, "shiftLock", "topLeft"}, {true, "altGrLock", "bottomRight"}, {false, "shiftLock", "topLeft"}, {false, "unlocked", "bottomLeft"}, {true, "altGrLock", "bottomRight"}, {true, "unlocked", "bottomLeft"},
	} {
		if step.alt {
			nativeTap(t, a, "CN.CTL.altGrLeft")
		}
		nativeTap(t, a, "CN.CTL.levelLock")
		if a.nativeCN.lock != step.lock || a.nativeCN.layer(false, false) != step.layer {
			t.Fatal(step, a.nativeCN.lock)
		}
	}
	nativeTap(t, a, "CN.CTL.altGrLeft")
	nativeTap(t, a, "CN.SOUND.M06")
	if got := string(a.preview.editor.text); got != "%" {
		t.Fatalf("AltGr must emit literal %%: %q", got)
	}
}
func TestNativeCNCandidateStaleAndDragNeverCommit(t *testing.T) {
	a := nativeCNFixture(t)
	if err := a.preview.dispatch(keyboardlab.Event{Type: "input", Code: "a"}); err != nil {
		t.Fatal(err)
	}
	n := len(a.preview.snapshot.State.Candidates)
	if n == 0 {
		t.Fatal("missing fixture candidate")
	}
	b := a.nativeCandidateBox(0, n)
	x, y := (b.L+b.R)/2, (b.T+b.B)/2
	a.down(1, x, y)
	a.move(1, x+12, y)
	a.up(1, x, y)
	a.down(2, x, y)
	a.cancel()
	a.up(2, x, y)
	if len(a.preview.editor.text) != 0 {
		t.Fatal("drag or stale release committed")
	}
	a.down(3, x, y)
	a.up(3, x, y)
	out := string(a.preview.editor.text)
	a.up(3, x, y)
	if out == "" || string(a.preview.editor.text) != out {
		t.Fatal("tap did not commit exactly once")
	}
}
func TestNativeCNPopupAndLiteralGuard(t *testing.T) {
	a := nativeCNFixture(t)
	for _, k := range a.nativeCN.spec.Keys {
		pop := k.Layers["bottomRight"].Popup
		if len(pop) == 0 {
			continue
		}
		nativeTap(t, a, "CN.CTL.altGrLeft")
		x, y := nativePoint(t, a, k.ID)
		a.down(5, x, y)
		g := a.nativeCN.contacts[5]
		if g == nil {
			t.Fatal("popup contact missing")
		}
		g.started = time.Now().Add(-time.Second)
		box := a.nativePopupBox(g, 0)
		a.up(5, (box.L+box.R)/2, (box.T+box.B)/2)
		if got := string(a.preview.editor.text); got != pop[0].Value {
			t.Fatalf("popup got %q", got)
		}
		if err := a.preview.dispatch(keyboardlab.Event{Type: "input", Code: "a"}); err != nil {
			t.Fatal(err)
		}
		err := a.nativeAction(nativeCNAction{"literal", "%"}, a.preview.stamp())
		if err == nil || a.preview.snapshot.State.RawInput != "a" || string(a.preview.editor.text) != pop[0].Value {
			t.Fatal("literal confirmed composition")
		}
		return
	}
	t.Fatal("no contract popup")
}

func TestNativeCNControlLegends(t *testing.T) {
	a := nativeCNFixture(t)
	want := map[string]string{
		"settings": "\u2699", "emoji": "\u263a", "voiceInput": "\U0001f3a4",
		"home": "\u21e4", "arrowLeft": "\u2190", "arrowUp": "\u2191",
		"arrowDown": "\u2193", "arrowRight": "\u2192", "end": "\u21e5",
	}
	for _, k := range a.nativeCN.spec.Keys {
		if label, ok := want[k.Action.Value]; ok {
			if k.Legend != label {
				t.Errorf("%s legend = %q, want %q", k.ID, k.Legend, label)
			}
			delete(want, k.Action.Value)
		}
	}
	if len(want) != 0 {
		t.Fatalf("missing controls: %v", want)
	}
}
