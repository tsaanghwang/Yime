//go:build windows && (amd64 || arm64)

package main

import (
	"fmt"
	tk "github.com/tsaanghwang/Yime/go-backend/internal/touchkeyboard"
	"math"
	"strings"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

// A paired key is a single editing command, distinct from two ordinary
// literal characters. The TSF edit owns insertion and caret placement.
var pairKeys = map[string]string{
	"（）": "PairRound", "【】": "PairSquare", "《》": "PairBook", "‘’": "PairSingle", "“”": "PairDouble", "()": "PairASCII",
}

func (k nativeCNKey) slide(g *nativeCNContact, x, y int32) nativeCNAction {
	dx, dy, h := math.Abs(float64(x-g.x)), float64(g.y-y), float64(g.area.B-g.area.T)
	limit := 2.35
	if k.extra.idle {
		limit = 4
	}
	if math.Abs(dy) < .38*h || math.Abs(dy) >= limit*h || dx >= math.Abs(dy)*.78 {
		return nativeCNAction{}
	}
	if dy > 0 {
		return k.extra.up
	}
	return k.extra.down
}

func (a *ui) fourAction(action nativeCNAction) (bool, error) {
	p, v := a.preview, a.nativeCN
	f := v.four
	installed := a.o.InstalledTSF
	if !installed && (a.host != nil || p.emit != nil || p.bridge != nil || p.fault) {
		return true, fmt.Errorf("试按窗口不可用")
	}
	if installed && (a.host == nil || a.follow == nil || p.bridge != nil) {
		return true, fmt.Errorf("未连接安装版 TSF")
	}
	if installed && action.Kind == "command" && action.Value == "settings" {
		if a.hostBusy || a.hasLocalInput() || p.snapshot.SymbolChoice || len(p.snapshot.State.Candidates) != 0 || len(v.contacts) != 0 || f.grid != nil || f.drag != nil || a.review.pressed {
			return true, nil
		}
		clear(v.latched)
		if !v.prefs.initialized {
			v.prefs.face = 2
			v.prefs.cand = 2
			v.prefs.initialized = true
		}
		v.prefs.open = true
		v.prefs.page = 0
		v.prefs.section = 0
		v.prefs.note = ""
		v.prefs.key = 0
		v.prefs.bounds = rect{}
		a.review.button = rect{}
		a.invalidate()
		return true, nil
	}
	if installed && !(action.Kind == "command" && a.nativeWindowControl(nativeCNKey{Action: action})) &&
		(p.fault || p.emit == nil || a.tsf == nil || a.host.blocked) {
		return true, fmt.Errorf("当前正文不可输入")
	}
	e := &p.editor
	raw := p.snapshot.State.RawInput != ""
	if action.Kind == "shortcut" {
		if !installed || a.hasLocalInput() {
			return true, fmt.Errorf("请先确认或取消组码")
		}
		return true, p.emitEdit(tk.Output{Key: action.Value})
	}
	if action.Kind == "literal" {
		if raw {
			return true, fmt.Errorf("请先确认或取消组码")
		}
		if installed {
			if key := pairKeys[action.Value]; key != "" {
				return true, p.emitEdit(tk.Output{Key: key})
			}
			// The dotted circle is a legend only. Emit the combining mark
			// through the same confirmed-text channel as ordinary literals.
			return true, p.emitEdit(tk.Output{Text: strings.TrimPrefix(action.Value, "◌")})
		}
		return true, f.insert(e, action.Value)
	}
	if action.Kind != "command" {
		return false, nil
	}
	mode, lang := f.mode, f.lang
	if installed && a.host.blocked && a.reviewing() && (action.Value == "language" || action.Value == "settings" || action.Value == "size" || action.Value == "symbols" || action.Value == "candidateToggle") {
		if raw || len(v.contacts) != 0 || f.drag != nil || f.grid != nil || a.review.pressed {
			return true, nil
		}
		a.review.button = rect{}
		defer a.invalidate()
	}
	switch action.Value {
	case "language":
		lang = 1 - lang
	case "size":
		if mode == wide56 {
			mode = compact48
		} else {
			mode = wide56
		}
	case "symbols":
		if mode == symbols48 {
			mode = compact48
		} else {
			mode = symbols48
		}
	case "settings":
		if mode == wide56 {
			a.o.NativeCNWide = !a.o.NativeCNWide
		} else {
			f.enlarged = !f.enlarged
		}
	case "candidateToggle":
		return true, a.toggleGrid()
	case "space", "enter":
		if b := a.currentGrid(); b != nil {
			return true, a.chooseGrid(b, b.first())
		}
		if f.mode != wide56 && p.candidatesEnabled() {
			if start, _ := a.compactRange(); start > 0 {
				return true, p.selectCandidate(p.candidate(start))
			}
		}
		return false, nil
	case "pageUp", "pageDown", "home", "end", "rowUp", "rowDown", "arrowLeft", "arrowRight":
		if raw {
			if action.Value == "pageUp" || action.Value == "pageDown" {
				if b := a.currentGrid(); b != nil {
					rows := b.rows
					if action.Value == "pageUp" {
						rows = -rows
					}
					return true, a.scrollGrid(rows)
				}
				return false, nil // candidate pages
			}
			return true, fmt.Errorf("请先确认或取消组码")
		}
		f.closing = 0
		key := map[string]string{"pageUp": "PageUp", "pageDown": "PageDown", "home": "LineStart", "end": "LineEnd",
			"rowUp": "LineUp", "rowDown": "LineDown", "arrowLeft": "ArrowLeft", "arrowRight": "ArrowRight"}[action.Value]
		if installed {
			return true, p.emitEdit(tk.Output{Key: key})
		}
		switch key {
		case "LineStart", "LineEnd":
			if key == "LineStart" {
				for e.cursor > 0 && e.text[e.cursor-1] != '\n' {
					e.cursor--
				}
			} else {
				for e.cursor < len(e.text) && e.text[e.cursor] != '\n' {
					e.cursor++
				}
			}
			e.anchor = e.cursor
		case "LineUp", "LineDown", "PageUp", "PageDown":
			lines := 1
			if key == "PageUp" || key == "PageDown" {
				lines = 10
			}
			for i := 0; i < lines; i++ {
				moveRow(e, key == "LineUp" || key == "PageUp")
			}
		default:
			e.edit(key, false)
		}
		return true, nil
	case "delete", "tab":
		if raw {
			return true, fmt.Errorf("请先确认或取消组码")
		}
		f.closing = 0
		return false, nil
	default:
		return false, nil
	}
	v.selectBoard(mode, lang)
	if a.h != 0 {
		if !a.resize() {
			return true, fmt.Errorf("无法改变键盘尺寸")
		}
	} else {
		a.fourGeometry()
	}
	return true, nil
}
func moveRow(e *previewEditor, up bool) {
	start := e.cursor
	for start > 0 && e.text[start-1] != '\n' {
		start--
	}
	column := e.cursor - start
	end := e.cursor
	for end < len(e.text) && e.text[end] != '\n' {
		end++
	}
	if up {
		end = max(0, start-1)
		start = end
		for start > 0 && e.text[start-1] != '\n' {
			start--
		}
	} else {
		start = min(len(e.text), end+1)
		end = start
		for end < len(e.text) && e.text[end] != '\n' {
			end++
		}
	}
	e.cursor = min(end, start+column)
	e.anchor = e.cursor
}

var normalizeText = syscall.NewLazyDLL("normaliz.dll").NewProc("NormalizeString")

func normalized(s string, form uintptr) string {
	in := utf16.Encode([]rune(s))
	if len(in) == 0 {
		return ""
	}
	out := make([]uint16, len(in)*4+4)
	count, _, _ := normalizeText.Call(form, uintptr(unsafe.Pointer(&in[0])), uintptr(len(in)), uintptr(unsafe.Pointer(&out[0])), uintptr(len(out)))
	if count == 0 || count > uintptr(len(out)) {
		return s
	}
	return string(utf16.Decode(out[:count]))
}
func (f *fourBoards) insert(e *previewEditor, s string) error {
	l, r := e.bounds()
	switch s {
	case "（）", "【】", "《》", "‘’", "“”", "()":
		pair := []rune(s)
		if l == r && r < len(e.text) && f.closing == pair[1] && e.text[r] == f.closing {
			e.edit("ArrowRight", false)
			f.closing = 0
			return nil
		}
		e.insert(string(pair[0]) + string(e.text[l:r]) + string(pair[1]))
		e.edit("ArrowLeft", false)
		f.closing = pair[1]
	default:
		if mark, ok := strings.CutPrefix(s, "◌"); ok {
			if l == 0 || l != r || !strings.ContainsAny(normalized(string(e.text[l-1]), 2), "aeiouAEIOU") {
				return fmt.Errorf("请先输入元音")
			}
			s = normalized(string(e.text[l-1])+mark, 1)
			e.anchor = l - 1
		}
		e.insert(s)
	}
	return nil
}
