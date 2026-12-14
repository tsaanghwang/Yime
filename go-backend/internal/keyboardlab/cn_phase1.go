package keyboardlab

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const phase1Folder = "docs/testing/touch-keyboard/2026-12-13"

// Only the opt-in local preview uses this model; the ordinary lab route is unchanged.
type phase1Model struct {
	Contract json.RawMessage   `json:"contract"`
	Codes    map[string]string `json:"codes"`
	palette  CNPhase1Palette
}

// ReadCNPhase1 uses the same pinned source and input projection checks for both renderers.
func ReadCNPhase1(root, layoutID string) (json.RawMessage, map[string]string, CNPhase1Palette, error) {
	model, err := loadCNPhase1(root, layoutID)
	if err != nil {
		return nil, nil, CNPhase1Palette{}, err
	}
	return model.Contract, model.Codes, model.palette, nil
}

func loadCNPhase1(root, layoutID string) (*phase1Model, error) {
	read := func(p string) ([]byte, error) { return os.ReadFile(filepath.Join(root, filepath.FromSlash(p))) }
	const source = "yime-touch-keyboard-layout-cn-custom-matrix.json"
	const projection = "prototypes/touch-terminal/encoding/yime_yinyuan_layout.json"
	raw, e := read(phase1Folder + "/yime-touch-keyboard-cn-phase1-contract.json")
	if e != nil {
		return nil, e
	}
	var spec struct {
		Version          int `json:"schemaVersion"`
		Status           string
		GeometrySource   struct{ File, SHA256 string }
		EncodingRegistry struct {
			File, SHA256, Map string
			IDCount           int
		}
		Keys []struct {
			ID     string
			Source struct{ Row, Key int }
			Layers map[string]struct{ Action struct{ Kind, Value string } }
		}
	}
	if e = json.Unmarshal(raw, &spec); e != nil {
		return nil, e
	}
	if spec.Version != 1 || spec.Status != "preview-contract-not-runtime" || spec.GeometrySource.File != source || spec.EncodingRegistry.File != projection || spec.EncodingRegistry.Map != "input_id_to_key" || spec.EncodingRegistry.IDCount != 75 || len(spec.Keys) != 88 {
		return nil, fmt.Errorf("unrecognized CN phase 1 contract")
	}
	var matrix []byte
	for p, want := range map[string]string{phase1Folder + "/" + source: spec.GeometrySource.SHA256, projection: spec.EncodingRegistry.SHA256} {
		got, err := read(p)
		if err != nil {
			return nil, err
		}
		if !matchesPhase1Digest(got, want) {
			return nil, fmt.Errorf("CN phase 1 source digest mismatch: %s", p)
		}
		if p != projection {
			matrix = got
		}
	}
	palette, slots, err := readCNPhase1Palette(matrix)
	if err != nil {
		return nil, err
	}
	rb, e := read(projection)
	if e != nil {
		return nil, e
	}
	var registry struct {
		LayoutID string            `json:"layout_projection_sha256"`
		Codes    map[string]string `json:"input_id_to_key"`
	}
	if e = json.Unmarshal(rb, &registry); e != nil {
		return nil, e
	}
	if len(registry.Codes) != 75 || registry.LayoutID != layoutID {
		return nil, fmt.Errorf("CN phase 1 input projection does not match runtime")
	}
	used, keys := map[string]bool{}, map[string]bool{}
	for _, k := range spec.Keys {
		if k.ID == "" || keys[k.ID] {
			return nil, fmt.Errorf("duplicate or missing CN key ID")
		}
		keys[k.ID] = true
		color, ok := slots[[2]int{k.Source.Row, k.Source.Key}]
		if !ok {
			return nil, fmt.Errorf("missing CN key color for %s", k.ID)
		}
		palette.Keys[k.ID] = color
		for _, layer := range k.Layers {
			if layer.Action.Kind == "encode" {
				v := layer.Action.Value
				carrier := registry.Codes[v]
				if used[v] || len(carrier) != 1 || carrier[0] < 33 || carrier[0] > 126 || carrier[0] >= '1' && carrier[0] <= '9' {
					return nil, fmt.Errorf("invalid CN input ID %q", v)
				}
				used[v] = true
			}
		}
	}
	if len(used) != 75 {
		return nil, fmt.Errorf("incomplete CN input actions")
	}
	return &phase1Model{Contract: raw, Codes: registry.Codes, palette: palette}, nil
}

// CNPhase1Palette holds RGB values read from the same hash-verified KLE matrix.
type CNPhase1Palette struct {
	Background uint32
	Keys       map[string]uint32
}

func readCNPhase1Palette(raw []byte) (CNPhase1Palette, map[[2]int]uint32, error) {
	var rows []json.RawMessage
	colorOf := func(s string) (uint32, error) {
		if len(s) != 7 || s[0] != '#' {
			return 0, fmt.Errorf("invalid CN color %q", s)
		}
		n, err := strconv.ParseUint(s[1:], 16, 24)
		return uint32(n), err
	}
	p := CNPhase1Palette{Keys: map[string]uint32{}}
	if err := json.Unmarshal(raw, &rows); err != nil || len(rows) < 2 {
		return p, nil, fmt.Errorf("invalid CN palette matrix")
	}
	var meta struct{ Backcolor string }
	if err := json.Unmarshal(rows[0], &meta); err != nil {
		return p, nil, err
	}
	var err error
	if p.Background, err = colorOf(meta.Backcolor); err != nil {
		return p, nil, err
	}
	slots := make(map[[2]int]uint32)
	// KLE key colors persist across both keys and rows until the next c property.
	var color uint32
	colored := false
	for i, row := range rows[1:] {
		var entries []json.RawMessage
		if err := json.Unmarshal(row, &entries); err != nil {
			return p, nil, err
		}
		key := 0
		for _, entry := range entries {
			if entry[0] == '"' {
				key++
				if !colored {
					return p, nil, fmt.Errorf("missing CN color for row %d, key %d", i+1, key)
				}
				slots[[2]int{i + 1, key}] = color
				continue
			}
			var props struct{ C *string }
			if err := json.Unmarshal(entry, &props); err != nil {
				return p, nil, err
			}
			if props.C != nil {
				if color, err = colorOf(*props.C); err != nil {
					return p, nil, err
				}
				colored = true
			}
		}
	}
	return p, slots, nil
}

// Git checkouts may translate line endings without changing the pinned contents.
func matchesPhase1Digest(data []byte, want string) bool {
	lf := bytes.ReplaceAll(data, []byte{13, 10}, []byte{10})
	for _, candidate := range [][]byte{data, lf, bytes.ReplaceAll(lf, []byte{10}, []byte{13, 10})} {
		if fmt.Sprintf("%x", sha256.Sum256(candidate)) == want {
			return true
		}
	}
	return false
}

func (a *lab) cnPhase1(w http.ResponseWriter, r *http.Request) bool {
	if a.phase1 == nil {
		return false
	}
	path := r.URL.Path
	if path != "/" && !strings.HasPrefix(path, "/cn-phase1/") {
		return false
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeError(w, http.StatusMethodNotAllowed, "GET or HEAD required")
		return true
	}
	if path == "/cn-phase1/model.json" {
		writeJSON(w, http.StatusOK, a.phase1)
		return true
	}
	files := map[string]string{"/": "index.html", "/cn-phase1/index.html": "index.html", "/cn-phase1/app.mjs": "app.mjs", "/cn-phase1/model.mjs": "model.mjs", "/cn-phase1/style.css": "style.css"}
	f, ok := files[path]
	if !ok {
		http.NotFound(w, r)
		return true
	}
	full := filepath.Join(a.staticRoot, "cn-phase1", f)
	// The route has no user-selected filenames and never exposes the checkout.
	h, e := os.Open(full)
	if e != nil {
		http.NotFound(w, r)
		return true
	}
	defer h.Close()
	st, e := h.Stat()
	if e != nil || !st.Mode().IsRegular() {
		http.NotFound(w, r)
		return true
	}
	switch filepath.Ext(f) {
	case ".mjs":
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	case ".css":
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
	default:
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
	}
	if r.Method != http.MethodHead {
		_, _ = io.Copy(w, h)
	}
	return true
}
