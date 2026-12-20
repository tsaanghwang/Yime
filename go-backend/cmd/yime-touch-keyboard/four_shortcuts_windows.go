//go:build windows && (amd64 || arm64)

package main

import "fmt"

func (v *nativeCNView) ctrlActive() bool {
	if v.latched["Ctrl"] {
		return true
	}
	for _, c := range v.contacts {
		if c.mod == "Ctrl" && !c.left && !c.consumed {
			return true
		}
	}
	return false
}

func shiftedArrow(key string) string {
	switch key {
	case "arrowLeft":
		return "ShiftLeft"
	case "arrowRight":
		return "ShiftRight"
	case "rowUp":
		return "ShiftUp"
	case "rowDown":
		return "ShiftDown"
	}
	return ""
}

// Freeze the command at target DOWN. Never reinterpret a cancelled chord
// as a plain letter, a deletion, a swipe or the start of a composition.
func (a *ui) captureShortcut(g *nativeCNContact, k nativeCNKey, shift bool) {
	v := a.nativeCN
	ctrl := v.ctrlActive()
	arrow := shiftedArrow(k.Action.Value)
	mod := "Shift"
	if ctrl {
		mod = "Ctrl"
	} else if !shift || arrow == "" {
		return
	}
	g.popup = nil
	g.escPopup = false
	g.consumed = true
	if a.hasLocalInput() {
		a.nativeError(fmt.Errorf("请先确认或取消组码"))
		return
	}
	if ctrl && (shift || k.extra.shortcut == "") {
		a.nativeError(fmt.Errorf("Ctrl 仅支持 A、C、X、V、Z、Y、S"))
		return
	}
	for _, c := range v.contacts {
		if len(v.contacts) != 1 || c.mod != mod || c.left || c.consumed ||
			c.stamp != g.stamp || c.delivery != g.delivery || c.generation != g.generation {
			return
		}
		g.owner = c
	}
	g.shortcut = arrow
	if ctrl {
		g.shortcut = "Ctrl" + k.extra.shortcut
	}
	g.consumed = false
}

func (v *nativeCNView) ownsShortcut(g *nativeCNContact) bool {
	if g.owner == nil {
		return len(v.contacts) == 0
	}
	if g.owner.left || g.owner.consumed || len(v.contacts) != 1 {
		return false
	}
	for _, c := range v.contacts {
		return c == g.owner
	}
	return false
}
