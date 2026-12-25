//go:build windows && (amd64 || arm64)

package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	tk "github.com/tsaanghwang/Yime/go-backend/internal/touchkeyboard"
)

const (
	wide56 = iota
	compact48
	symbols48
)
const fourDelay = 460 * time.Millisecond
const enExtras = "‘’“”–—…·•、，。×÷±≈≠≤≥°"
const previewBand = .5

type fourBoards struct {
	noBand           bool
	grid             *candidateGrid
	stripStamp       previewStamp
	stripStart       int
	pages            [3][2][]nativeCNKey
	mode, lang       int
	unitX, unitY     float64
	height           int
	narrow, enlarged bool
	closing          rune
	drag             *fourDrag
	lastTap          fourTap
	placement        *point // horizontal centre and top, for this session only
}
type capInfo struct {
	shortcut   string
	up, down   nativeCNAction
	home, idle bool
}

// KLE files define only the visible keyboard. Use the verified lab projection
// for encoding, independently of the historical 88-key prototype.
func newTrayView(root, layoutID string, installed bool) (*nativeCNView, error) {
	raw, err := os.ReadFile(filepath.Join(root, trayProjection))
	if err != nil {
		return nil, err
	}
	var projection struct {
		ID    string            `json:"layout_projection_sha256"`
		Codes map[string]string `json:"input_id_to_key"`
	}
	if err = json.Unmarshal(raw, &projection); err != nil {
		return nil, err
	}
	if projection.ID != layoutID || len(projection.Codes) != 75 {
		return nil, fmt.Errorf("tray preview projection mismatch")
	}
	seen := map[string]bool{}
	for _, code := range projection.Codes {
		if len(code) != 1 || code[0] < 33 || code[0] > 126 || code[0] >= '1' && code[0] <= '9' || seen[code] {
			return nil, fmt.Errorf("invalid touch code projection")
		}
		seen[code] = true
	}
	f, err := newFourBoards(root, projection.Codes)
	if err != nil {
		return nil, err
	}
	if installed {
		f.noBand = true
		if err := f.enableShortcuts(); err != nil {
			return nil, err
		}
	}
	v := &nativeCNView{four: f, codes: projection.Codes}
	v.prefs.installedFour = installed
	v.selectBoard(wide56, 0)
	return v, nil
}
func newFourBoards(root string, codes map[string]string) (*fourBoards, error) {
	f := &fourBoards{}
	read := func(name string) ([]byte, error) { return os.ReadFile(filepath.Join(root, trayLayouts, name+".json")) }
	data, err := read("popup")
	if err != nil {
		return nil, err
	}
	var popup map[string]string
	if err = json.Unmarshal(data, &popup); err != nil {
		return nil, err
	}
	files := trayBoards
	for mode := range f.pages {
		for lang := range f.pages[mode] {
			idx := lang
			if mode > 0 {
				idx = mode + 1
			}
			data, err = read(files[idx])
			if err != nil {
				return nil, err
			}
			keys, e := readBoard(data, mode, lang, codes, popup)
			if e != nil {
				return nil, fmt.Errorf("%s: %w", files[idx], e)
			}
			f.pages[mode][lang] = keys
		}
	}
	return f, nil
}

func (f *fourBoards) enableShortcuts() error {
	// Derive the Ctrl overlay from the actual English key positions. The
	// Chinese idle strip is a second entry to the same seven commands.
	for mode := range f.pages {
		source := mode
		if mode == symbols48 {
			source = compact48
		}
		letters := make(map[string]string)
		for _, k := range f.pages[source][1] {
			if letter := ctrlLetter(k); letter != "" && !k.extra.idle {
				letters[k.ID] = letter
			}
		}
		for lang := range f.pages[mode] {
			found := map[string]bool{}
			for i := range f.pages[mode][lang] {
				k := &f.pages[mode][lang][i]
				if k.extra.idle {
					if lang == 0 {
						k.extra.shortcut = ctrlLetter(*k)
					}
				} else if k.Layers != nil {
					k.extra.shortcut = letters[k.ID]
					if k.extra.shortcut != "" {
						found[k.extra.shortcut] = true
					}
				}
			}
			if len(found) != 7 {
				return fmt.Errorf("incomplete Ctrl key layout %d/%d", mode, lang)
			}
			// Use the empty compact candidate strip. The original 60 keys
			// keep their geometry and the engine reclaims the strip while composing.
			if mode != wide56 {
				for i, key := range []struct {
					label, action string
					x, w          float64
				}{
					{"Ctrl", "ctrl", 1, 1.25}, {"⇧", "shiftLeft", 2.25, 1.25},
					{"←", "arrowLeft", 5, 1}, {"↑", "rowUp", 6, 1}, {"↓", "rowDown", 7, 1}, {"→", "arrowRight", 8, 1},
				} {
					f.pages[mode][lang] = append(f.pages[mode][lang], nativeCNKey{
						ID: fmt.Sprintf("idle.%d", i), Legend: key.label, RectU: []float64{key.x, 0, key.w, 1},
						extra: capInfo{idle: true}, Action: nativeCNAction{"command", key.action},
					})
				}
			}
		}
	}
	return nil
}

func ctrlLetter(k nativeCNKey) string {
	s := k.Layers["bottomLeft"].Legend
	if len(s) == 1 && strings.Contains("acxvzys", s) {
		return strings.ToUpper(s)
	}
	return ""
}

func boardLayer(s string, codes, pop map[string]string) nativeCNLayer {
	l := nativeCNLayer{Legend: s, Action: nativeCNAction{"literal", s}}
	if codes[s] != "" {
		l.Action.Kind = "encode"
		return l
	}
	for _, r := range pop[s] {
		l.Popup = append(l.Popup, nativeCNAction{"literal", string(r)})
	}
	return l
}
func numberSlides(k *nativeCNKey, s string) {
	if len(s) != 1 {
		return
	}
	if i := strings.Index("1234567890-+", s); i >= 0 {
		k.extra.up = nativeCNAction{"literal", string([]rune("¹²³⁴⁵⁶⁷⁸⁹⁰⁻⁺")[i])}
		k.extra.down = nativeCNAction{"literal", string([]rune("₁₂₃₄₅₆₇₈₉₀₋₊")[i])}
	}
}
func readBoard(data []byte, mode, lang int, codes, pop map[string]string) ([]nativeCNKey, error) {
	var rows []json.RawMessage
	if err := json.Unmarshal(data, &rows); err != nil {
		return nil, err
	}
	if len(rows) < 2 {
		return nil, fmt.Errorf("empty layout")
	}
	keys := []nativeCNKey{}
	width, height, want, caps := 18., 5.5, 82, 56
	compact := mode != wide56
	if compact {
		width, height, want, caps = 10, 7, 60, 48
	}
	commands := map[string]string{
		"⚙": "settings", "⌧": "hideToTray", "⌨": "size", "中文": "language", "英文": "language", "中": "language", "符": "symbols", "返回": "symbols",
		"Ctrl": "ctrl", "Tab": "tab", "Backspace": "backspace", "⌫": "backspace", "Shift": "shiftLeft", "⇧": "shiftLeft", "Shift Lock": "levelLock",
		"Enter": "enter", "⏎": "enter", "⎵": "space", "⇤": "home", "⇥": "end", "←": "arrowLeft", "→": "arrowRight", "↑": "rowUp", "↓": "rowDown",
		"Page Up": "pageUp", "Page Down": "pageDown", "⋯": "candidateToggle",
		"<i class='fa fa-cog'></i>": "settings",
	}
	icons := map[string]string{"<i class='fa fa-cog'></i>": "⚙", "<i class='fa fa-smile-o'></i>": "☺", "<i class='fa fa-microphone'></i>": "🎤"}
	y := 0.
	color := ""
	used := map[string]bool{}
	for row, raw := range rows[1:] {
		var entries []any
		if err := json.Unmarshal(raw, &entries); err != nil {
			return nil, err
		}
		x, w, h, home := 0., 1., 1., false
		for _, entry := range entries {
			if opts, ok := entry.(map[string]any); ok {
				if n, ok := opts["x"].(float64); ok {
					x += n
				}
				if n, ok := opts["y"].(float64); ok {
					y += n
				}
				if n, ok := opts["w"].(float64); ok {
					w = n
				}
				if n, ok := opts["h"].(float64); ok {
					h = n
				}
				if v, ok := opts["n"].(bool); ok {
					home = v
				}
				if c, ok := opts["c"].(string); ok {
					color = c
				}
				continue
			}
			label, ok := entry.(string)
			if !ok || x < 0 || y < 0 || w <= 0 || h <= 0 || x+w > width || y+h > height {
				return nil, fmt.Errorf("invalid key at %g,%g", x, y)
			}
			k := nativeCNKey{ID: fmt.Sprintf("%d.%g", row, x), RectU: []float64{x, y, w, h}, Legend: label}
			k.extra.home = home
			for _, q := range keys {
				r := q.RectU
				if x < r[0]+r[2] && x+w > r[0] && y < r[1]+r[3] && y+h > r[1] {
					return nil, fmt.Errorf("overlap at %s", k.ID)
				}
			}
			parts := strings.Split(label, "\n")
			if color == "#333333" && label != "⎵" {
				caps--
				var low, high string
				switch {
				case mode == symbols48:
					if len(parts) == 1 {
						low = label
					} else if len(parts) == 4 {
						low = parts[1+lang*2]
					}
					high = low
					numberSlides(&k, low)
				case mode == compact48:
					if len(parts) != 4 {
						return nil, fmt.Errorf("bad compact key %s", label)
					}
					low, high = parts[1], parts[0]
					if lang == 1 {
						low = parts[3]
						high = strings.ToUpper(low)
					}
					if row == 1 {
						numberSlides(&k, parts[0])
					}
					if lang == 0 && strings.Contains("、，。", high) {
						k.extra.up = nativeCNAction{"literal", high}
					}
				default:
					if len(parts) < 2 {
						return nil, fmt.Errorf("bad standard key %s", label)
					}
					low, high = parts[1], parts[0]
					if len(parts) == 3 && parts[2] == "↑" {
						k.extra.up = nativeCNAction{"literal", high}
					}
					if len(parts) == 4 {
						k.extra.up = nativeCNAction{"literal", strings.TrimPrefix(parts[2], "↑")}
						k.extra.down = nativeCNAction{"literal", strings.TrimPrefix(parts[3], "↓")}
					}
				}
				if low == "" || high == "" {
					return nil, fmt.Errorf("missing glyph at %s", k.ID)
				}
				k.Layers = map[string]nativeCNLayer{"bottomLeft": boardLayer(low, codes, pop), "topLeft": boardLayer(high, codes, pop)}
				for _, l := range k.Layers {
					if l.Action.Kind == "encode" {
						used[l.Legend] = true
					}
				}
			} else {
				name := parts[len(parts)-1]
				k.Legend = name
				if icons[name] != "" {
					k.Legend = icons[name]
				}
				if name == "中" && lang == 1 {
					k.Legend = "英"
				}
				if name == "⎵" {
					k.Legend = []string{"空格", "Space"}[lang]
				}
				k.Action = nativeCNAction{"command", commands[name]}
				if k.Action.Value == "" {
					k.Phase1 = "deferred"
				}
				if name == "符" || name == "返回" || name == "Tab" {
					k.extra.up = nativeCNAction{"command", "escape"}
				}
				if name == "Backspace" || name == "⌫" {
					k.extra.up = nativeCNAction{"command", "delete"}
				}
			}
			keys = append(keys, k)
			x += w
			w, h, home = 1, 1, false
		}
		y++
	}
	if len(keys) != want || caps != 0 || lang == 0 && mode != symbols48 && len(used) != 75 {
		return nil, fmt.Errorf("inventory: keys %d remaining %d codes %d", len(keys), caps, len(used))
	}
	if !compact {
		strip := []string{"abcdefghijklmnopqrstuvwxyz", enExtras}[lang]
		w := 15. / float64(utf8.RuneCountInString(strip))
		for i, r := range []rune(strip) {
			lo, hi := string(r), strings.ToUpper(string(r))
			k := nativeCNKey{ID: "strip." + lo, Legend: lo, RectU: []float64{1.5 + w*float64(i), 0, w, .5},
				Layers: map[string]nativeCNLayer{"bottomLeft": boardLayer(lo, nil, nil), "topLeft": boardLayer(hi, nil, nil)}}
			k.extra.idle = true
			if lang == 0 {
				k.extra.up = nativeCNAction{"literal", hi}
			}
			keys = append(keys, k)
		}
	}
	return keys, nil
}

func (v *nativeCNView) selectBoard(mode, lang int) {
	f := v.four
	v.cancel()
	f.mode, f.lang = mode, lang
	v.expanded = false
	v.spec.Keys = f.pages[mode][lang]
}
func (f *fourBoards) dimensions() (float64, float64) {
	if f.mode == wide56 {
		return 18, 5.5
	}
	return 10, 7
}
func (a *ui) sizeFour(work rect) {
	v := a.nativeCN
	f := v.four
	v.workWidth = int(work.R - work.L)
	f.height = int(work.B - work.T)
	narrow := float64(v.workWidth) < 18.32*tk.UnitMM*a.ppm/2
	if narrow != f.narrow {
		f.narrow = narrow
		mode := wide56
		if narrow {
			mode = compact48
		}
		v.selectBoard(mode, f.lang)
	}
}
func (a *ui) fourGeometry() (int, int, int) {
	v := a.nativeCN
	f := v.four
	cols, rows := f.dimensions()
	w, h := float64(v.workWidth), float64(f.height)
	u := tk.UnitMM * a.ppm
	maxX, maxY := w/(cols+.32), h/(rows+.32+f.bandU())
	x, y := u, u
	if f.mode == wide56 {
		z := float64(100+v.prefs.delta[0]) / 100
		y = math.Min(u*z, math.Min(maxX, maxY))
		x = y
		if a.o.NativeCNWide && maxX >= u*z {
			x = maxX
		}
	} else {
		y = math.Min(.5*u, maxY)
		x = math.Min(y, maxX)
		if f.narrow {
			x = maxX
		}
		if f.enlarged {
			y = math.Min(math.Min(maxX, maxY), math.Max(y, h*.72/(rows+.32+f.bandU())))
			x = y
		}
		z := float64(100+v.prefs.delta[1]) / 100
		if f.narrow && !f.enlarged {
			x = math.Min(maxX, x*z)
			y = math.Min(maxY, y*z)
		} else {
			x = math.Min(math.Min(maxX, maxY), x*z)
			y = x
		}
	}
	f.unitX, f.unitY = x, y
	return int(math.Round((cols + .32) * x)), int(math.Round((rows + .32 + f.bandU()) * y)), 0
}
func (f *fourBoards) box(x, y, w, h float64) rect {
	xx := func(i float64) int32 { return int32(math.Round((i + .16) * f.unitX)) }
	yy := func(i float64) int32 { return int32(math.Round((i + .16 + f.bandU()) * f.unitY)) }
	return rect{xx(x), yy(y), xx(x + w), yy(y + h)}
}

func (f *fourBoards) bandU() float64 {
	if f.noBand {
		return 0
	}
	return previewBand
}
