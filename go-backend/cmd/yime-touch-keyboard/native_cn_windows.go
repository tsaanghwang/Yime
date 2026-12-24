//go:build windows && (amd64 || arm64)

package main

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/tsaanghwang/Yime/go-backend/internal/keyboardlab"
	tk "github.com/tsaanghwang/Yime/go-backend/internal/touchkeyboard"
)

type nativeCNAction struct{ Kind, Value string }
type nativeCNLayer struct {
	Legend string
	Action nativeCNAction
	Popup  []nativeCNAction
}
type nativeCNKey struct {
	extra                           capInfo
	ID, Legend, Phase1, DisplayRole string
	RectU                           []float64
	Layers                          map[string]nativeCNLayer
	Action                          nativeCNAction
}
type nativeCNContract struct {
	Keys               []nativeCNKey
	LayerByState       map[string]map[string]string
	LockKeyTransitions map[string]map[string]string
}
type nativeCNContact struct {
	shortcut                    string
	owner                       *nativeCNContact
	popupShown                  bool
	forward, escPopup, escHover bool
	consumed                    bool // A repeat or cancellation owns UP, including any late swipe.
	grid                        *candidateGrid
	startRow                    float64
	toggle                      bool
	delay                       time.Duration
	moved                       bool
	key, candidate              int
	area                        rect
	x, y                        int32
	left, used                  bool
	mod, layer                  string
	alt                         bool
	stamp                       previewStamp
	delivery                    deliveryTicket
	generation                  uint64
	started                     time.Time
	popup                       []nativeCNAction
}

const (
	nativeCandidateCollapsedU = .5
	nativeCandidateExpandedU  = .65
	nativeCNPopupTimer        = 7749
)
const nativeCNPopupDelay = 420 * time.Millisecond

type nativeCNView struct {
	prefs     fourPreferences
	four      *fourBoards
	spec      nativeCNContract
	palette   keyboardlab.CNPhase1Palette
	fonts     nativeCNFonts
	codes     map[string]string
	contacts  map[uint32]*nativeCNContact
	latched   map[string]bool
	lock      string
	workWidth int
	expanded  bool
}

func newNativeCNView(root, layoutID string) (*nativeCNView, error) {
	raw, codes, palette, err := keyboardlab.ReadCNPhase1(root, layoutID)
	if err != nil {
		return nil, err
	}
	v := &nativeCNView{codes: codes, palette: palette}
	if err := json.Unmarshal(raw, &v.spec); err != nil {
		return nil, err
	}
	for i, k := range v.spec.Keys {
		// The installed frontend owns the tray. Isolated previews keep
		// the original taskbar behavior without changing the shared layout.
		if k.ID == "CN.CTL.hideToTray" && k.Action == (nativeCNAction{Kind: "command", Value: "hideToTray"}) && k.Phase1 == "deferred" {
			v.spec.Keys[i].Phase1 = "preview"
		}
		q := k.RectU
		if len(q) != 4 || q[0] < 0 || q[1] < 0 || q[2] <= 0 || q[3] <= 0 || q[0]+q[2] > 18 || q[1]+q[3] > 5.5 {
			return nil, fmt.Errorf("invalid native matrix geometry: %s", k.ID)
		}
		for _, other := range v.spec.Keys[:i] {
			p := other.RectU
			if q[0] < p[0]+p[2] && p[0] < q[0]+q[2] && q[1] < p[1]+p[3] && p[1] < q[1]+q[3] {
				return nil, fmt.Errorf("overlapping native matrix keys: %s and %s", k.ID, other.ID)
			}
		}
	}
	v.cancel()
	return v, nil
}

func (v *nativeCNView) cancel() {
	v.prefs.key = 0
	if v.four != nil {
		v.four.grid = nil
		v.four.stripStart = 0
		v.four.closing = 0
		v.four.drag = nil
		v.four.lastTap = fourTap{}
	}
	v.contacts = make(map[uint32]*nativeCNContact)
	v.latched = make(map[string]bool)
	v.lock = "unlocked"
}
func (v *nativeCNView) modifiers() (shift, alt bool) {
	shift, alt = v.latched["Shift"], v.latched["AltGr"]
	for _, g := range v.contacts {
		if !g.left {
			shift = shift || g.mod == "Shift"
			alt = alt || g.mod == "AltGr"
		}
	}
	return
}
func (v *nativeCNView) layer(shift, alt bool) string {
	if v.four != nil {
		if shift || v.lock == "shiftLock" {
			return "topLeft"
		}
		return "bottomLeft"
	}
	m := "plain"
	if shift && alt {
		m = "ShiftAndAltGr"
	} else if shift {
		m = "Shift"
	} else if alt {
		m = "AltGr"
	}
	return v.spec.LayerByState[v.lock][m]
}

func (a *ui) nativeBox(x, y, w, h float64) rect {
	if f := a.nativeCN.four; f != nil {
		return f.box(x, y, w, h)
	}
	uY := tk.UnitMM * a.ppm
	uX := uY
	if a.o.NativeCNWide && a.nativeCN.workWidth > 2*a.border {
		uX = float64(a.nativeCN.workWidth-2*a.border) / 18
	}
	xAt := func(v float64) int32 { return int32(a.border) + int32(math.Round(v*uX)) }
	yAt := func(v float64) int32 { return int32(math.Round(v * uY)) }
	return rect{xAt(x), yAt(y), xAt(x + w), yAt(y + h)}
}
func (a *ui) nativeKeyBox(k nativeCNKey) rect {
	q := k.RectU
	return a.nativeBox(q[0], q[1], q[2], q[3])
}
func (a *ui) nativeCandidateBox(i, count int) rect {
	if f := a.nativeCN.four; f != nil && f.mode != wide56 {
		start, end := a.compactRange()
		if i < start || i >= end {
			return rect{}
		}
		w := 6.4 / float64(end-start)
		return f.box(1.8+float64(i-start)*w, 0, w, 1)
	}
	if a.nativeCN.expanded {
		return a.nativeBox(1.5+float64(i%3)*5, float64(i/3)*nativeCandidateExpandedU, 5, nativeCandidateExpandedU)
	}
	w := 15 / float64(max(count, 1))
	return a.nativeBox(1.5+float64(i)*w, 0, w, nativeCandidateCollapsedU)
}
func (a *ui) nativeDown(id uint32, x, y int32) {
	if a.nativeCN.prefs.open {
		a.fourPrefDown(id, x, y)
		return
	}
	v := a.nativeCN
	if h := a.hold; h != nil {
		h.g.consumed = true
		a.stopHold()
		a.invalidate()
	}
	if a.edits.trace != nil {
		switch {
		case a.hostBusy:
			a.traceUI("busy")
		case a.host != nil && a.host.blocked:
			a.traceUI("paused")
		case a.preview.fault:
			a.traceUI("unbound")
		}
	}
	if a.hostBusy || a.autoMinimized || v.contacts[id] != nil {
		return
	}
	if a.reviewDown(id, x, y) {
		return
	}
	if f := v.four; f != nil && f.noBand && a.o.InstalledTSF && (a.preview.fault || a.tsf == nil) && inside(f.reviewStrip(), x, y) {
		return
	}
	if f := v.four; f != nil {
		if f.drag != nil {
			f.lastTap = fourTap{}
			f.drag.moved = true
			return
		}
		if y >= 0 && y < f.bandHeight() {
			if len(v.contacts) == 0 && a.h != 0 {
				f.drag = &fourDrag{id: id, anchor: point{x, y}, work: currentMonitor(a.h).Work, started: time.Now()}
			}
			return
		}
		f.lastTap = fourTap{}
	}
	g := &nativeCNContact{key: -1, candidate: -1, x: x, y: y, stamp: a.preview.stamp(), generation: a.cancelGeneration}
	if a.host != nil {
		g.delivery = a.host.ticket()
	}
	if v.four != nil {
		if a.gridDown(g, x, y) {
			if len(v.contacts) == 0 {
				v.contacts[id] = g
				a.invalidate()
			}
			return
		}
		for _, other := range v.contacts {
			if other.grid != nil || other.toggle {
				return
			}
		}
		if v.four.grid != nil && inside(v.four.candidateStrip(), x, y) {
			return
		}
	}
	if a.preview.candidatesEnabled() && (v.four == nil || v.four.grid == nil) {
		n := len(a.preview.snapshot.State.Candidates)
		for i := 0; i < n; i++ {
			box := a.nativeCandidateBox(i, n)
			if inside(box, x, y) {
				g.candidate, g.area = i, box
				v.contacts[id] = g
				a.invalidate()
				return
			}
		}
	}
	for i, k := range v.spec.Keys {
		if k.extra.idle && a.preview.snapshot.State.RawInput != "" {
			continue
		}
		box := a.nativeKeyBox(k)
		if k.Phase1 == "deferred" || !inside(box, x, y) || (a.preview.fault && !a.nativeControlWhileUnbound(k)) {
			continue
		}
		g.key, g.area = i, box
		g.delay = nativeCNPopupDelay
		if v.four != nil {
			g.delay = fourDelay
			for _, other := range v.contacts {
				if other.key == i || other.popupReady() {
					return
				}
			}
		}
		switch k.Action.Value {
		case "shiftLeft", "shiftRight":
			g.mod = "Shift"
		case "ctrl":
			if !a.o.InstalledTSF || v.four == nil {
				return
			}
			g.mod = "Ctrl"
		case "altGrLeft", "altGrRight":
			g.mod = "AltGr"
		}
		if a.o.InstalledTSF && v.four != nil && g.mod != "" {
			if g.mod == "Ctrl" {
				delete(v.latched, "Shift")
			} else {
				delete(v.latched, "Ctrl")
			}
			if len(v.contacts) != 0 {
				for _, c := range v.contacts {
					c.consumed = true
				}
				clear(v.latched)
				a.invalidate()
				return
			}
		}
		if g.mod == "" {
			// A displaced modifier or another target must not turn an
			// intended shortcut into ordinary text or a bare delete.
			if a.o.InstalledTSF && v.four != nil {
				for _, c := range v.contacts {
					if c.shortcut != "" || (c.mod != "" && (c.left || c.consumed)) {
						c.consumed = true
						clear(v.latched)
						a.invalidate()
						return
					}
				}
			}
			shift, alt := v.modifiers()
			g.layer, g.alt = v.layer(shift, alt), alt
			g.popup = k.Layers[g.layer].Popup
			if a.o.InstalledTSF && v.four != nil && k.extra.up.Value == "escape" && len(v.contacts) == 0 {
				g.escPopup = true
				g.popup = []nativeCNAction{k.extra.up}
			}
			if a.o.InstalledTSF && v.four != nil {
				a.captureShortcut(g, k, shift)
			}
			g.started = time.Now()
			if len(g.popup) > 0 && a.h != 0 {
				U("SetTimer").Call(a.h, nativeCNPopupTimer, uintptr(g.delay.Milliseconds()), 0)
			}
			clear(v.latched)
			for _, held := range v.contacts {
				if held.mod != "" {
					held.used = true
				}
			}
		}
		v.contacts[id] = g
		if !g.consumed {
			a.armHold(id, g, k)
		}
		a.invalidate()
		return
	}
}
func (a *ui) nativeMove(id uint32, x, y int32) {
	if a.nativeCN.prefs.open {
		m := &a.nativeCN.prefs
		if m.key > 0 && (id != m.id || !inside(m.box(m.key-1), x, y)) {
			m.key = 0
		}
		return
	}
	if a.review.pressed && a.review.id == id && !inside(a.review.button, x, y) {
		a.review.pressed = false
	}
	if f := a.nativeCN.four; f != nil && f.drag != nil {
		if f.drag.id == id {
			f.moveWindow(a.h, x, y)
		}
		return
	}
	if g := a.nativeCN.contacts[id]; g != nil {

		v := a.nativeCN
		if f := v.four; f != nil && f.noBand && g.key >= 0 && g.key < len(v.spec.Keys) && v.spec.Keys[g.key].Action.Value == "settings" {
			if len(v.contacts) != 1 || a.review.pressed || a.hostBusy || g.generation != a.cancelGeneration || g.stamp != a.preview.stamp() {
				g.consumed = true
				return
			}
			if !g.consumed && a.h != 0 && f.pullGear(x-g.x, y-g.y) {
				g.consumed = true
				delete(v.contacts, id)
				f.lastTap = fourTap{}
				f.drag = &fourDrag{id: id, anchor: point{g.x, g.y}, work: currentMonitor(a.h).Work, started: time.Now(), moved: true}
				f.moveWindow(a.h, x, y)
				a.invalidate()
				return
			}
		}
		if g.grid != nil {
			a.gridMove(g, x, y)
			return
		}
		if g.toggle {
			if !g.left && (!inside(g.area, x, y) || math.Hypot(float64(x-g.x), float64(y-g.y)) > 7) {
				g.left = true
				a.invalidate()
			}
			return
		}
		if g.popupReady() {
			if !g.popupShown {
				g.popupShown = true
				a.invalidate()
			}
			if g.escPopup {
				if selected := g.overFloat(x, y); selected != g.escHover {
					g.escHover = selected
					a.invalidate()
				}
			} else if a.nativeCN.four == nil {
				a.invalidate()
			}
			return
		}
		if a.nativeCN.four != nil && g.key >= 0 {
			if a.moveDeletion(g, x, y) {
				return
			}
			if a.o.InstalledTSF && (g.mod == "Shift" || g.mod == "Ctrl") {
				// Drifting inside Shift before the second finger lands
				// does not release it. Leaving its cap cancels it for good.
				if !g.left && !inside(g.area, x, y) {
					g.left = true
					a.invalidate()
				}
				return
			}
			if math.Hypot(float64(x-g.x), float64(y-g.y)) > .32*float64(g.area.B-g.area.T) {
				g.moved = true
			}
			if a.hold != nil && a.hold.g == g && (g.moved || !inside(g.area, x, y)) {
				g.moved = true // Only a pre-repeat, valid slide can still fire.
				a.stopHold()
				a.invalidate()
			}
			return
		}
		if !g.left && (!inside(g.area, x, y) || g.candidate >= 0 && math.Hypot(float64(x-g.x), float64(y-g.y)) > 7) {
			g.left = true
			a.invalidate()
		}
	}
}
func (a *ui) nativeUp(id uint32, x, y int32) {
	if a.nativeCN.prefs.open {
		a.fourPrefUp(id, x, y)
		return
	}
	if a.reviewUp(id, x, y) {
		return
	}
	// This also runs inside the host IPC message pump. Never drop the
	// release of a held key merely because a status/key request is busy.
	if g := a.nativeCN.contacts[id]; g != nil {
		if h := a.hold; h != nil {
			if h.shift == g {
				h.g.consumed = true
				a.stopHold()
			} else if h.g == g {
				a.moveDeletion(g, x, y)
				if h.aiming {
					g.moved = true
				}
				a.stopHold()
			}
		}
		if g.consumed || a.hostBusy {
			delete(a.nativeCN.contacts, id)
			a.invalidate()
			return
		}
	}
	if f := a.nativeCN.four; f != nil && f.drag != nil {
		if f.drag.id == id {
			f.moveWindow(a.h, x, y)
			if f.drag != nil {
				f.finishBand(a.h, time.Now())
			}
		}
		return
	}
	if a.hostBusy {
		a.traceUI("busy")
		return
	}
	v := a.nativeCN
	g := v.contacts[id]
	if g == nil {
		return
	}
	if !g.forward {
		a.nativeMove(id, x, y)
		if g.consumed {
			if f := v.four; f != nil && f.drag != nil && f.drag.id == id {
				f.finishBand(a.h, time.Now())
			}
			delete(v.contacts, id)
			a.invalidate()
			return
		}
	}
	delete(v.contacts, id)
	defer a.invalidate()
	if a.edits.trace != nil {
		stage := "release"
		if g.candidate >= 0 {
			stage = "release-candidate"
		} else if g.key >= 0 && v.spec.Keys[g.key].Action.Value == "backspace" {
			stage = "release-backspace"
		}
		a.edits.action = a.traceUI(stage)
		defer func() { a.traceUI("end"); a.edits.action = 0 }()
	}
	if g.stamp != a.preview.stamp() || g.generation != a.cancelGeneration {
		a.traceUI("stale")
		return
	}
	if g.toggle {
		if !g.left {
			a.nativeFeedback(a.toggleGrid(), true)
		}
		return
	}
	if g.grid != nil && (g.left || g.candidate < 0 || a.currentGrid() != g.grid) {
		if g.moved && a.currentGrid() == g.grid {
			g.grid.offset = math.Round(g.grid.offset)
		}
		return
	}
	if a.host != nil && (g.key < 0 || !a.nativeWindowControl(v.spec.Keys[g.key]) ||
		g.escPopup && (g.popupReady() || g.moved)) {
		a.hostBusy = true
		defer func() { a.hostBusy = false }()
		if !a.validateNativeCNHost(g) {
			a.traceUI("validation-failed")
			return
		}
	}
	if g.candidate >= 0 {
		if g.grid != nil {
			a.nativeFeedback(a.chooseGrid(g.grid, g.candidate), true)
		} else if !g.left {
			a.nativeFeedback(a.preview.selectCandidate(a.preview.candidate(g.candidate)), true)
		} else if math.Abs(float64(x-g.x)) > 7 {
			delta := 1
			if x > g.x {
				delta = -1
			}
			a.nativeError(a.swipeCandidates(delta))
		}
		return
	}
	if g.shortcut != "" {
		if !g.left && !g.moved && v.ownsShortcut(g) {
			a.nativeFeedback(a.nativeAction(nativeCNAction{"shortcut", g.shortcut}, g.stamp), true)
		}
		return
	}
	if g.forward {
		a.nativeFeedback(a.nativeAction(v.spec.Keys[g.key].extra.up, g.stamp), true)
		return
	}
	if g.popupReady() {
		if g.escPopup {
			if g.overFloat(x, y) {
				a.nativeFeedback(a.nativeAction(g.popup[0], g.stamp), true)
			}
			return
		}
		for i, p := range g.popup {
			if inside(a.nativePopupBox(g, i), x, y) {
				a.nativeFeedback(a.nativeAction(p, g.stamp), true)
				return
			}
		}
		return
	}
	if v.four != nil && g.moved {
		if act := v.spec.Keys[g.key].slide(g, x, y); act.Kind != "" {
			a.nativeFeedback(a.nativeAction(act, g.stamp), true)
		}
		return
	}
	if g.left {
		return
	}
	if g.mod != "" {
		if !g.used {
			v.latched[g.mod] = !v.latched[g.mod]
			a.nativeFeedback(nil, true)
		}
		return
	}
	k := v.spec.Keys[g.key]
	if k.Action.Value == "levelLock" {
		if v.four != nil {
			if v.lock == "shiftLock" {
				v.lock = "unlocked"
			} else {
				v.lock = "shiftLock"
			}
			clear(v.contacts)
			a.nativeFeedback(nil, true)
			return
		}
		gesture := "tap"
		if g.alt {
			gesture = "AltGrTap"
		}
		v.lock = v.spec.LockKeyTransitions[v.lock][gesture]
		for pid, p := range v.contacts {
			if p.mod == "" {
				delete(v.contacts, pid)
			}
		}
		a.nativeFeedback(nil, true)
		return
	}
	action := k.Action
	if k.Layers != nil {
		action = k.Layers[g.layer].Action
	}
	if action.Kind == "" {
		return // no action on contradictory modifiers
	}
	a.nativeFeedback(a.nativeAction(action, g.stamp), action.Value != "hideToTray")
}

func (g *nativeCNContact) popupReady() bool {
	return !g.left && !g.moved && len(g.popup) > 0 && time.Since(g.started) >= g.delay
}
func (a *ui) nativePopupBox(g *nativeCNContact, i int) rect {
	q := a.nativeCN.spec.Keys[g.key].RectU
	w := float64(len(g.popup))
	width := 18.
	if f := a.nativeCN.four; f != nil {
		width, _ = f.dimensions()
	}
	x := math.Max(0, math.Min(width-w, q[0]+q[2]/2-w/2))
	y := q[1] - .65
	if y < 0 {
		y = q[1] + q[3]
	}
	return a.nativeBox(x+float64(i), y, 1, .65)
}
func (a *ui) nativeWindowControl(k nativeCNKey) bool {
	if a.nativeCN != nil && a.nativeCN.four != nil && (k.Action.Value == "language" || k.Action.Value == "size" || k.Action.Value == "symbols") {
		return true
	}
	return k.Action.Value == "hideToTray" || k.Action.Value == "settings" || k.Action.Value == "candidateToggle"
}

func (a *ui) nativeControlWhileUnbound(k nativeCNKey) bool {
	if a.o.InstalledTSF && a.nativeCN != nil && a.nativeCN.four != nil {
		return a.nativeWindowControl(k)
	}
	return k.Action.Value == "hideToTray" || ((a.demo != nil || a.o.InstalledTSF) && k.Action.Value == "settings")
}

func (a *ui) validateNativeCNHost(g *nativeCNContact) bool {
	// This branch may never dispatch to the local editor or the legacy emitter.
	if !a.o.InstalledTSF || a.follow == nil {
		return false
	}
	if !pumpHostMessages() || g.generation != a.cancelGeneration || !a.host.valid(g.delivery) {
		a.autoFocusChanged()
		return false
	}
	if !a.validateAutoFocus(g.delivery, g.generation) || g.stamp != a.preview.stamp() {
		return false
	}
	a.hostSink(g.delivery, g.generation)
	return a.preview.emit != nil
}

func (a *ui) nativeError(err error) {
	if err != nil {
		a.touchMessage = err.Error()
		return
	}
	a.touchMessage = ""
}
func (a *ui) nativeFeedback(err error, click bool) {
	if a.host != nil && err != nil && a.preview.fault {
		a.loseHostFocus("TSF edit not confirmed; do not replay")
	}
	a.nativeError(err)
	if err == nil && click && !a.preview.fault {
		a.acceptedInputSerial++
		a.clickFeedback()
	}
}

func (a *ui) nativeAction(action nativeCNAction, stamp previewStamp) error {
	p, v := a.preview, a.nativeCN
	if a.reviewing() && (action.Kind != "command" || (action.Value != "settings" && action.Value != "size" && action.Value != "symbols" && action.Value != "candidateToggle" && action.Value != "language" && action.Value != "hideToTray")) {
		return nil
	}
	if stamp != p.stamp() {
		return nil
	}
	if v.four != nil {
		if handled, err := a.fourAction(action); handled {
			return err
		}
	}
	switch action.Kind {
	case "encode":
		return p.dispatch(keyboardlab.Event{Type: "input", Code: v.codes[action.Value]})
	case "literal":
		if p.snapshot.State.RawInput != "" {
			return fmt.Errorf("请先确认或取消组合")
		}
		// The lab service intentionally accepts only ASCII literal events.
		// As in the browser, Unicode symbols go to the isolated editor, not the coding engine.
		if a.o.InstalledTSF {
			if p.emit == nil || p.fault {
				return fmt.Errorf("TSF document is not ready")
			}
			return p.emitEdit(tk.Output{Text: action.Value})
		}
		if p.emit != nil || p.bridge != nil {
			return fmt.Errorf("literal editing is not enabled for the native CN own TSF test")
		}
		p.editor.insert(action.Value)
		return nil
	case "command":
		switch action.Value {
		case "hideToTray":
			if a.h != 0 {
				a.hideKeyboard(trayUserHidden)
			}
			return nil
		case "settings":
			if a.demo != nil && p.fault {
				return a.rebindOwnDemo()
			}
			if a.o.InstalledTSF && a.host != nil && a.host.blocked {
				if !a.reviewing() {
					a.resumeAutoFocus()
				}
				return nil
			}
			if a.h != 0 {
				wasWide := a.o.NativeCNWide
				a.o.NativeCNWide = !wasWide
				if !a.resize() {
					a.o.NativeCNWide = wasWide
					return fmt.Errorf("当前屏幕放不下校准键高")
				}
			}
			return nil
		case "candidateToggle":
			v.expanded = !v.expanded
			clear(v.contacts)
			return nil
		case "pageUp":
			return p.page(-1)
		case "pageDown":
			return p.page(1)
		case "space", "enter":
			key := "Space"
			if action.Value == "enter" {
				key = "Enter"
			}
			return p.apply(tk.Output{Action: tk.Action{Type: "confirm", Key: key}, Zone: "main"}, stamp)
		case "escape":
			return p.dispatch(keyboardlab.Event{Type: "clear"})
		case "backspace":
			return p.apply(tk.Output{Action: tk.Action{Type: "backspace"}, Zone: "main"}, stamp)
		case "selectionMode":
			if p.navigationEnabled() {
				a.navSelecting = !a.navSelecting
			}
			return nil
		case "selectAll", "delete", "home", "end", "arrowLeft", "arrowRight":
			keys := map[string]string{"selectAll": "SelectAll", "delete": "Delete", "home": "Home", "end": "End", "arrowLeft": "ArrowLeft", "arrowRight": "ArrowRight"}
			return p.navigate(keys[action.Value], a.navSelecting, stamp)
		case "tab":
			return p.apply(tk.Output{Action: tk.Action{Type: "local", Key: "Tab"}, Zone: "main"}, stamp)
		}
	}
	return nil
}

func (a *ui) drawNativeCN(dc uintptr, r rect) {
	v, p := a.nativeCN, a.preview
	if v.four != nil {
		a.drawFour(dc, r)
		return
	}
	fill(dc, r, nativeBGR(v.palette.Background))
	unit := tk.UnitMM * a.ppm
	fonts := &v.fonts
	fonts.ensure(unit)
	G("SetBkMode").Call(dc, 1)
	old, _, _ := G("SelectObject").Call(dc, a.font)
	defer G("SelectObject").Call(dc, old)
	s, alt := v.modifiers()
	layer := v.layer(s, alt)
	txt := func(label string, b rect, c uintptr, flags uintptr) {
		G("SetTextColor").Call(dc, c)
		text(dc, label, b, flags|drawTextNoPrefix)
	}
	state := p.snapshot.State
	for _, k := range v.spec.Keys {
		b := nativeCapBox(a.nativeKeyBox(k), unit)
		face := v.palette.Keys[k.ID]
		if k.Action.Value == "levelLock" {
			switch v.lock {
			case "shiftLock":
				face = 0xea580c
			case "altGrLock":
				face = 0x0078d4
			}
		}
		nativeDrawCap(dc, b, face, unit)
		captionFont := fonts.control
		if k.RectU[3] <= .5 {
			captionFont = fonts.top
		}
		switch {
		case k.Phase1 == "deferred":
			nativeDrawCaption(dc, k.Legend, b, 0x777777, captionFont, a.font)
		case k.Layers != nil:
			for _, name := range []string{"topLeft", "bottomLeft", "bottomRight"} {
				l := k.Layers[name]
				label := l.Legend
				if l.Action.Kind == "encode" && a.glyphs[l.Action.Value] != "" {
					label = a.glyphs[l.Action.Value]
				}
				if name == layer || (layer == "reject" && name == "bottomLeft") {
					font, fallback := fonts.center, a.font
					if l.Action.Kind == "encode" && label != l.Legend && a.glyphFont != 0 {
						font, fallback = fonts.glyph, a.glyphFont
					}
					color := uint32(0xffffff)
					if name == "topLeft" {
						color = 0xb2ff59
					} else if name == "bottomRight" {
						color = 0x38bdf8
					}
					nativeDrawCaption(dc, label, b, color, font, fallback)
					continue
				}
				t := b
				c := nativeBGR(0xb2ff59)
				if name == "bottomRight" {
					t.L = (t.L + t.R) / 2
					t.T = (t.T + t.B) / 2
					c = nativeBGR(0x38bdf8)
				} else {
					t.R = (t.L + t.R) / 2
					if name == "bottomLeft" {
						t.T = (t.T + t.B) / 2
					} else {
						t.B = (t.T + t.B) / 2
					}
				}
				if v.lock != "unlocked" {
					c = 0x777777
				}
				txt(label, t, c, 0x25)
			}
		case k.DisplayRole == "compositionAndCandidate":
			top, bot := b, b
			top.B = (b.T + b.B) / 2
			bot.T = top.B
			nativeDrawCaption(dc, state.RawInput, top, 0xffffff, fonts.top, a.font)
			if len(state.Candidates) > 0 {
				nativeDrawCaption(dc, state.Candidates[0].Text, bot, 0xdaf0d8, fonts.top, a.font)
			}
		case k.DisplayRole == "status":
			msg := "Local preview"
			if a.touchMessage != "" {
				msg = a.touchMessage
			}
			if a.demo != nil {
				msg = a.status
				if a.touchMessage != "" {
					msg = a.touchMessage
				}
				if out := a.demo.client.last.ReadbackText; out != "" {
					msg += " | " + out
				}
			} else if a.o.InstalledTSF {
				msg = a.status
				if a.touchMessage != "" {
					msg = a.touchMessage
				}
			} else if out := p.editor.display(); out != "" {
				msg += " | " + out
			}
			nativeDrawCaption(dc, msg, b, 0xffffff, fonts.top, a.font)
		default:
			label := k.Legend
			switch k.Action.Value {
			case "levelLock":
				label = map[string]string{"unlocked": "Level Lock", "shiftLock": "Shift Lock", "altGrLock": "AltGr Lock"}[v.lock]
			case "candidateToggle":
				label = "⋯"
				if v.expanded {
					label = "⋮⋮⋮"
				}
			}
			if k.Action.Value == "pageUp" || k.Action.Value == "pageDown" {
				nativeDrawCaptionBlock(dc, strings.Replace(label, " ", "\n", 1), b, 0xffffff, captionFont, a.font, true)
			} else {
				nativeDrawCaption(dc, label, b, 0xffffff, captionFont, a.font)
			}
		}
	}
	candidateRowU := nativeCandidateCollapsedU
	if v.expanded {
		candidateRowU = nativeCandidateExpandedU
	}
	candidateRowPx := int32(math.Floor(candidateRowU * unit))
	for i, c := range state.Candidates {
		b := a.nativeCandidateBox(i, len(state.Candidates))
		fill(dc, rect{b.L + 1, b.T + 1, b.R - 1, b.B - 1}, 0x333842)
		fonts.drawCandidate(dc, c.Text, b, candidateRowPx)
	}
	for _, g := range v.contacts {
		if g.stamp != p.stamp() || !g.popupReady() {
			continue
		}
		for i, item := range g.popup {
			b := a.nativePopupBox(g, i)
			fill(dc, rect{b.L + 1, b.T + 1, b.R - 1, b.B - 1}, 0x52496b)
			nativeDrawCaption(dc, item.Value, b, 0xffffff, fonts.control, a.font)
		}
	}
}
