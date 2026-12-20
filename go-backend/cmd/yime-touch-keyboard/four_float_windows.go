//go:build windows && (amd64 || arm64)

package main

import "time"

// Keep the target on the original key's horizontal axis, even on a
// horizontally stretched keyboard. Its skirt lets a finger see the label.
func (g *nativeCNContact) floatBox() rect {
	b := g.area
	h := b.B - b.T
	b.B = b.T - h/12
	b.T = max(0, b.B-h*3/4)
	return b
}

func (g *nativeCNContact) overFloat(x, y int32) bool {
	b := g.floatBox()
	h := g.area.B - g.area.T
	b.B = g.area.T + h/6
	return inside(b, x, y) && (g.y-y)*100 >= 32*h
}

// A hold can choose exactly one direction. Leave the original contact
// revoked after leaving an armed target, even if the pointer comes back.
func (a *ui) moveDeletion(g *nativeCNContact, x, y int32) bool {
	h := a.hold
	if h == nil {
		return false
	}
	cancel := func() {
		h.g.consumed = true
		a.stopHold()
		a.invalidate()
	}
	if h.shift == g {
		if !inside(g.area, x, y) {
			g.left = true
			cancel()
		}
		return true
	}
	if h.g != g || h.composing || (h.action.Value != "backspace" && h.action.Value != "delete") {
		return false
	}
	if h.shift != nil {
		if !inside(g.area, x, y) {
			cancel()
		}
		return true
	}
	if g.forward {
		if !g.overFloat(x, y) {
			cancel()
		}
		return true
	}
	if g.consumed {
		// The first Backspace has already started. No direction change.
		return false
	}
	if g.overFloat(x, y) {
		g.forward = true
		h.showDel, h.aiming = true, false
		h.action = a.nativeCN.spec.Keys[g.key].extra.up
		h.next = time.Now().Add(delDwell)
		if earliest := g.started.Add(fourDelay); h.next.Before(earliest) {
			h.next = earliest
		}
		a.scheduleHold(time.Until(h.next))
		a.invalidate()
		return true
	}
	if x >= g.area.L && x < g.area.R && y >= g.floatBox().T &&
		(g.y-y)*100 >= 18*(g.area.B-g.area.T) {
		if !h.aiming {
			h.aiming, h.showDel = true, true
			if a.h != 0 {
				U("KillTimer").Call(a.h, fourRepeatTimer)
			}
			a.invalidate()
		}
		return true
	}
	if h.aiming {
		cancel()
		return true
	}
	return false
}

func (a *ui) drawFloatingKey(dc uintptr, g *nativeCNContact, label string, selected bool) {
	b := g.floatBox()
	background, ink := uint32(0x396661), uint32(0xffffff)
	if selected {
		background, ink = 0xffce77, 0x142422
	}
	fill(dc, b, nativeBGR(0x102626))
	fill(dc, rect{b.L + 2, b.T + 2, b.R - 2, b.B - 2}, nativeBGR(background))
	f := a.nativeCN.fonts
	nativeDrawCaption(dc, label, b, ink, f.control, f.top)
}
