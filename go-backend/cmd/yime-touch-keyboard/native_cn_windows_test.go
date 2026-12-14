//go:build windows && (amd64 || arm64)

package main

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/tsaanghwang/Yime/go-backend/internal/keyboardlab"
	bridge "github.com/tsaanghwang/Yime/go-backend/internal/touchhostbridge"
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

func TestNativeCNKeycapStyleAndSound(t *testing.T) {
	a := nativeCNFixture(t)
	p := a.nativeCN.palette
	if len(p.Keys) != 88 || p.Background != 0x030303 ||
		p.Keys["CN.CTL.settings"] != 0x222222 ||
		p.Keys["CN.CTL.home"] != 0x222222 ||
		p.Keys["CN.SOUND.M06"] != 0x333333 {
		t.Fatalf("unexpected layout palette: %v", p)
	}
	box := rect{0, 0, 76, 76}
	if cap := nativeCapBox(box, 76); cap.L <= box.L || cap.T <= box.T || cap.R >= box.R || cap.B >= box.B {
		t.Fatal("keycap gap must inset paint without changing the hit rectangle")
	}
	sizes := nativeCapFontSizes(76)
	if sizes[0] <= sizes[1] || sizes[1] <= sizes[2] || sizes[2] >= 38 {
		t.Fatalf("invalid central/control/half-key font sizes: %v", sizes)
	}

	clicks := countKeyClicks(a, true)
	x, y := nativePoint(t, a, "CN.SOUND.M06")
	a.down(1, x, y)
	if *clicks != 0 {
		t.Fatal("key clicked before release")
	}
	a.up(1, x, y)
	a.up(1, x, y)
	if *clicks != 1 || a.preview.snapshot.State.RawInput == "" {
		t.Fatal("accepted key must click exactly once")
	}

	nativeTap(t, a, "CN.CTL.altGrLeft")
	nativeTap(t, a, "CN.SOUND.M06") // literal is rejected during an unconfirmed combination
	nativeTap(t, a, "CN.CTL.emoji") // deferred key
	a.down(2, x, y)
	a.move(2, -10, -10)
	a.up(2, x, y)
	if *clicks != 2 {
		t.Fatalf("rejected, deferred or cancelled gestures clicked; total %d", *clicks)
	}

	nativeTap(t, a, "CN.CTL.escape")
	if *clicks != 3 {
		t.Fatal("accepted function key did not click")
	}
	a.o.KeySound = "off"
	nativeTap(t, a, "CN.SOUND.M06")
	if *clicks != 3 {
		t.Fatal("local sound setting did not silence the keyboard")
	}
}

func TestNativeCNKeycapsRenderCenteredLayers(t *testing.T) {
	a := nativeCNFixture(t)
	root := filepath.Join("..", "..", "..")
	private, err := loadPrivateFont(filepath.Join(root, "go-backend", "input_methods", "yime", "data", "fonts", "YinYuan-Regular.ttf"))
	if err != nil {
		t.Fatal(err)
	}
	defer private.Close()
	a.glyphs, err = loadPreviewGlyphs(root)
	if err != nil {
		t.Fatal(err)
	}
	size := int32(-15)
	a.font, _, _ = G("CreateFontW").Call(uintptr(size), 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 5, 0, ptr(str("Segoe UI")))
	a.glyphFont, _, _ = G("CreateFontW").Call(uintptr(size), 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 5, 0, ptr(str("YinYuan")))
	defer G("DeleteObject").Call(a.font)
	defer G("DeleteObject").Call(a.glyphFont)
	defer a.nativeCN.fonts.close()
	w, h, _ := a.windowGeometry(a.ppm)
	d := newKeycapDIB(t, int32(w), int32(h))
	bounds := rect{0, 0, int32(w), int32(h)}
	x, y := nativePoint(t, a, "CN.SOUND.M06")
	sx, sy := nativePoint(t, a, "CN.CTL.settings")
	for _, tc := range []struct {
		lock string
		ink  uint32
	}{{"unlocked", 0xffffff}, {"shiftLock", 0xb2ff59}, {"altGrLock", 0x38bdf8}} {
		a.nativeCN.lock = tc.lock
		a.drawNativeCN(d.dc, bounds)
		G("GdiFlush").Call()
		pixel := func(x, y int32) uint32 { return d.pixels[y*d.width+x] & 0xffffff }
		ink := func(cx, cy, radius int32, want uint32) int32 {
			top, bottom := cy+radius+1, cy-radius-1
			for yy := cy - radius; yy <= cy+radius; yy++ {
				for xx := cx - radius; xx <= cx+radius; xx++ {
					if pixel(xx, yy) == want {
						top, bottom = min(top, yy), max(bottom, yy)
					}
				}
			}
			return bottom - top + 1
		}
		if got := ink(x, y, 21, tc.ink); got < 7 {
			t.Errorf("%s large central glyph missing or too small: %d pixels; font sizes=%v", tc.lock, got, a.nativeCN.fonts.sizes)
		}
		if got := ink(sx, sy, 17, 0xffffff); got < 7 || got > 24 {
			t.Fatalf("half-height settings glyph outside ink size range: %d", got)
		}
		if pixel(0, sy) != 0x030303 || pixel(sx-12, sy-12) != 0x222222 || pixel(x-28, y+26) != 0x333333 {
			t.Fatal("background gap or exact JSON key face colors lost in rendering")
		}
	}
}

func TestNativeCNPagingPositionAndDirection(t *testing.T) {
	a := nativeCNFixture(t)
	ux, uy := nativePoint(t, a, "CN.CTL.pageUp")
	dx, dy := nativePoint(t, a, "CN.CTL.pageDown")
	if ux >= dx || uy != dy {
		t.Fatal("Page Up must be to the left of Page Down on the same row")
	}
	if err := a.preview.dispatch(keyboardlab.Event{Type: "input", Code: "p"}); err != nil {
		t.Fatal(err)
	}
	if !a.preview.snapshot.State.HasNext || a.preview.snapshot.State.HasPrevious {
		t.Fatal("expected first page of multipage candidates")
	}
	before := a.preview.snapshot.State.Candidates[0].Text
	a.down(1, dx, dy)
	a.up(1, dx, dy)
	if !a.preview.snapshot.State.HasPrevious || a.preview.snapshot.State.Candidates[0].Text == before {
		t.Fatal("the right paging key did not advance candidates")
	}
	a.down(1, ux, uy)
	a.up(1, ux, uy)
	if a.preview.snapshot.State.HasPrevious || a.preview.snapshot.State.Candidates[0].Text != before {
		t.Fatal("the left paging key did not return to the original page")
	}
}

func TestNativeCNCandidateTextFillsRowWithoutOverflow(t *testing.T) {
	a := nativeCNFixture(t)
	d := newKeycapDIB(t, 220, 150)
	var fonts nativeCNFonts
	defer fonts.close()
	G("SetBkMode").Call(d.dc, 1)
	var previousInk int32
	for _, expanded := range []bool{false, true} {
		a.nativeCN.expanded = expanded
		b := a.nativeCandidateBox(0, 9)
		row := b.B - b.T
		box := rect{10, 12, 172, 12 + row}
		for _, label := range []string{"\u4e2d\u6587", "\u4e2d\u6587\u5019\u9009\u957f\u77ed\u4e0d\u540c\u606f\u663e\u793a\u6d4b\u8bd5"} {
			fill(d.dc, rect{0, 0, d.width, d.height}, 0)
			fonts.drawCandidate(d.dc, label, box, row)
			G("GdiFlush").Call()
			top, bottom := d.height, int32(-1)
			for y := int32(0); y < d.height; y++ {
				for x := int32(0); x < d.width; x++ {
					if d.pixels[y*d.width+x]&0xffffff == 0 {
						continue
					}
					if !inside(box, x, y) {
						t.Fatalf("candidate ink escaped row: (%d,%d) box=%+v", x, y, box)
					}
					top, bottom = min(top, y), max(bottom, y)
				}
			}
			ink := bottom - top + 1
			if ink <= 15 || top <= box.T || bottom >= box.B-1 {
				t.Fatalf("candidate not enlarged or clipped: ink=%d row=%d span=%d..%d", ink, row, top, bottom)
			}
			if label == "\u4e2d\u6587" {
				if ink <= previousInk {
					t.Fatal("the taller expanded row should permit larger text")
				}
				previousInk = ink
			}
		}
		a.o.NativeCNWide = true
		widened := a.nativeCandidateBox(0, 9)
		a.o.NativeCNWide = false
		if widened.T != b.T || widened.B != b.B {
			t.Fatal("horizontal widen changed candidate row height")
		}
	}
}

func TestNativeCNBridgeTargetsAndStaleContact(t *testing.T) {
	a := nativeCNFixture(t)
	root, data := bridgeUIData(t)
	bodies := map[string]string{}
	target := "A"
	bind := func(name string, epoch uint64) {
		p, err := newBridgePreview(root, data, bridge.Focus{Context: name, Epoch: epoch}, func(c bridge.Commit) (bridge.Outcome, error) {
			bodies[name] += c.Text
			return bridge.Applied, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(p.retire)
		a.preview = p
		a.cancel()
		p.bridge.before = func() error {
			if target != name {
				p.retire()
				a.cancel()
				return fmt.Errorf("test focus changed")
			}
			return nil
		}
	}
	bind("A", 1)
	start := func() (int32, int32, string) {
		for _, k := range a.nativeCN.spec.Keys {
			if l := k.Layers["bottomLeft"]; l.Action.Kind == "encode" && a.nativeCN.codes[l.Action.Value] == "a" {
				nativeTap(t, a, k.ID)
				break
			}
		}
		if len(a.preview.snapshot.State.Candidates) == 0 {
			t.Fatal("native candidate list missing")
		}
		q := a.nativeCandidateBox(0, len(a.preview.snapshot.State.Candidates))
		return (q.L + q.R) / 2, (q.T + q.B) / 2, a.preview.snapshot.State.Candidates[0].Text
	}
	x, y, expected := start()
	a.down(9, x, y)
	a.up(9, x, y)
	a.up(9, x, y)
	if bodies["A"] != expected || len(a.preview.editor.text) != 0 {
		t.Fatal("candidate did not commit exactly once through the bridge")
	}
	x, y, _ = start()
	a.down(9, x, y)
	target = "B"
	a.up(9, x, y)
	if bodies["B"] != "" || bodies["A"] != expected {
		t.Fatal("stale contact reached the old or new document")
	}
	bind("B", 2)
	a.up(9, x, y)
	x, y, next := start()
	a.down(9, x, y)
	a.up(9, x, y)
	if bodies["B"] != next || bodies["A"] != expected {
		t.Fatal("fresh B contact did not write just B")
	}
}
