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
	"strings"
)

const phase1Folder = "docs/testing/touch-keyboard/2026-12-13"

// Only the opt-in local preview uses this model; the ordinary lab route is unchanged.
type phase1Model struct {
	Contract json.RawMessage   `json:"contract"`
	Codes    map[string]string `json:"codes"`
}

// ReadCNPhase1 uses the same pinned source and input projection checks for both renderers.
func ReadCNPhase1(root, layoutID string) (json.RawMessage, map[string]string, error) {
	model, err := loadCNPhase1(root, layoutID)
	if err != nil {
		return nil, nil, err
	}
	return model.Contract, model.Codes, nil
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
			Layers map[string]struct{ Action struct{ Kind, Value string } }
		}
	}
	if e = json.Unmarshal(raw, &spec); e != nil {
		return nil, e
	}
	if spec.Version != 1 || spec.Status != "preview-contract-not-runtime" || spec.GeometrySource.File != source || spec.EncodingRegistry.File != projection || spec.EncodingRegistry.Map != "input_id_to_key" || spec.EncodingRegistry.IDCount != 75 || len(spec.Keys) != 88 {
		return nil, fmt.Errorf("unrecognized CN phase 1 contract")
	}
	for p, want := range map[string]string{phase1Folder + "/" + source: spec.GeometrySource.SHA256, projection: spec.EncodingRegistry.SHA256} {
		got, err := read(p)
		if err != nil {
			return nil, err
		}
		if !matchesPhase1Digest(got, want) {
			return nil, fmt.Errorf("CN phase 1 source digest mismatch: %s", p)
		}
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
	return &phase1Model{Contract: raw, Codes: registry.Codes}, nil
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
