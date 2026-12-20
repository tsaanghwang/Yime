//go:build windows && (amd64 || arm64)

package main

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
)

func touchKey(t *testing.T, a *ui, id uint32, label string) func() {
	t.Helper()
	x, y := nativePoint(t, a, findFour(t, a, label))
	a.down(id, x, y)
	return func() { a.up(id, x, y) }
}

func TestFourCtrlShortcuts(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	a, s := holdFixture(t)
	for _, lang := range []int{0, 1} {
		a.nativeCN.selectBoard(wide56, lang)
		a.fourGeometry()
		for _, held := range []bool{false, true} {
			for _, letter := range []string{"A", "C", "X", "V", "Z", "Y", "S"} {
				targets := []string{strings.ToLower(letter)}
				if lang == 0 {
					cap := ""
					for _, k := range a.nativeCN.spec.Keys {
						if !k.extra.idle && k.extra.shortcut == letter {
							cap = k.ID
						}
					}
					targets = []string{cap, "strip." + strings.ToLower(letter)}
				}
				for _, target := range targets {
					before := s.edits
					release := touchKey(t, a, 9, "Ctrl")
					if !held {
						release()
					}
					if !a.nativeCN.ctrlActive() {
						t.Fatal("missing Ctrl state")
					}
					up := touchKey(t, a, 1, target)
					if a.hold != nil || s.edits != before {
						t.Fatal("shortcut repeated or sent on DOWN")
					}
					up()
					if held {
						release()
					}
					if s.edits != before+1 || len(s.hostKeys) != s.edits || s.hostKeys[before] != "Ctrl"+letter || a.hasLocalInput() || a.nativeCN.ctrlActive() {
						t.Fatalf("lang=%d held=%t target=%s: %v %s", lang, held, target, s.hostKeys, a.touchMessage)
					}
				}
			}
		}
	}
	touchKey(t, a, 1, "Ctrl")()
	touchKey(t, a, 1, "Ctrl")()
	touchKey(t, a, 1, "c")()
	if s.texts[len(s.texts)-1] != "c" {
		t.Fatal("cancelled Ctrl still active")
	}
}

func TestFourShiftSelection(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	a, s := holdFixture(t)
	for _, mode := range []int{wide56, compact48, symbols48} {
		for lang := 0; lang < 2; lang++ {
			a.nativeCN.selectBoard(mode, lang)
			shift := "Shift"
			if mode != wide56 {
				shift = "idle.1"
			}
			a.fourGeometry()
			for _, item := range [][2]string{{"←", "ShiftLeft"}, {"→", "ShiftRight"}, {"↑", "ShiftUp"}, {"↓", "ShiftDown"}} {
				for _, held := range []bool{false, true} {
					for _, repeat := range []bool{false, true} {
						before := len(s.hostKeys)
						modUp := touchKey(t, a, 9, shift)
						if !held {
							modUp()
						}
						up := touchKey(t, a, 1, item[0])
						want := 1
						if repeat {
							want = 3
							for i := 0; i < want; i++ {
								if a.hold == nil {
									t.Fatalf("early stop %t %s %s", held, item[0], a.touchMessage)
								}
								a.tickHold(a.hold.next)
							}
						}
						up()
						if held {
							modUp()
						}
						if len(s.hostKeys) != before+want || a.hold != nil || a.nativeCN.latched["Shift"] {
							t.Fatal("wrong selection count", s.hostKeys, a.touchMessage)
						}
						for _, sent := range s.hostKeys[before:] {
							if sent != item[1] {
								t.Fatal(sent)
							}
						}
						touchKey(t, a, 1, "→")()
						if s.hostKeys[len(s.hostKeys)-1] != "ArrowRight" {
							t.Fatal("shift leaked")
						}
					}
				}
			}
		}
	}

}
func TestFourShortcutCancellation(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	a, s := holdFixture(t)
	for _, key := range []string{"strip.b", "Backspace", "←", "Tab"} {
		touchKey(t, a, 1, "Ctrl")()
		touchKey(t, a, 1, key)()
	}
	modUp := touchKey(t, a, 2, "Ctrl")
	up := touchKey(t, a, 1, "strip.x")
	modUp()
	up()
	if s.edits != 0 || a.hasLocalInput() {
		t.Fatal("cancelled Ctrl became input", s.keys, s.texts)
	}
	modUp = touchKey(t, a, 2, "Shift")
	up = touchKey(t, a, 1, "←")
	h := a.hold
	a.tickHold(h.next)
	modUp()
	a.tickHold(h.next)
	up()
	if a.hold != nil || fmt.Sprint(s.hostKeys) != "[ShiftLeft]" {
		t.Fatal("modifier release", s.hostKeys)
	}
	touchKey(t, a, 1, "N09")()
	raw := a.preview.snapshot.State.RawInput
	if raw == "" {
		t.Fatal("composition required")
	}
	touchKey(t, a, 1, "Ctrl")()
	touchKey(t, a, 1, "M18")()
	touchKey(t, a, 1, "Shift")()
	touchKey(t, a, 1, "→")()
	if s.edits != 1 || a.preview.snapshot.State.RawInput != raw {
		t.Fatal("shortcut during composition")
	}
	a.autoFocusChanged()
	if a.nativeCN.ctrlActive() || a.hold != nil {
		t.Fatal("focus change")
	}
}

func TestCompactShortcutStrip(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	a, s := holdFixture(t)
	for _, mode := range []int{compact48, symbols48} {
		for lang := range 2 {
			a.nativeCN.selectBoard(mode, lang)
			a.fourGeometry()
			if len(a.nativeCN.spec.Keys) != 66 {
				t.Fatal("compact strip")
			}
			for _, held := range []bool{false, true} {
				count := 0
				for _, k := range a.nativeCN.spec.Keys {
					if k.extra.shortcut == "" {
						continue
					}
					count++
					release := touchKey(t, a, 2, "Ctrl")
					if !held {
						release()
					}
					before := s.edits
					touchKey(t, a, 1, k.ID)()
					if held {
						release()
					}
					if s.edits != before+1 || s.hostKeys[before] != "Ctrl"+k.extra.shortcut {
						t.Fatal(mode, lang, k.ID, s.hostKeys)
					}
				}
				if count != 7 {
					t.Fatal(count)
				}
			}
		}
	}
}

func TestFourShortcutLostContactAndFocus(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	for _, mod := range []string{"Ctrl", "Shift"} {
		for _, event := range []string{"drift", "focus", "latchedFocus", "third", "duringRepeat"} {
			if mod == "Ctrl" && event == "duringRepeat" {
				continue
			}
			t.Run(mod+event, func(t *testing.T) {
				a, s := holdFixture(t)
				label := "strip.x"
				if mod == "Shift" {
					label = "→"
				}
				release := touchKey(t, a, 2, mod)
				switch event {
				case "drift":
					a.move(2, -10, -10)
					touchKey(t, a, 1, label)()
				case "latchedFocus":
					release()
					a.autoFocusChanged()
					if a.nativeCN.ctrlActive() || a.nativeCN.latched["Shift"] {
						t.Fatal("stale latch")
					}
				case "focus":
					up := touchKey(t, a, 1, label)
					a.autoFocusChanged()
					up()
				case "third":
					up := touchKey(t, a, 1, label)
					touchKey(t, a, 3, "Backspace")()
					up()
				case "duringRepeat":
					up := touchKey(t, a, 1, label)
					h := a.hold
					s.status = func() { a.autoFocusChanged() }
					a.tickHold(h.next)
					up()
				}
				release()
				if a.hold != nil || s.edits != 0 || a.hasLocalInput() {
					t.Fatal("unintended action", s.keys, s.texts)
				}
			})
		}
	}
}
