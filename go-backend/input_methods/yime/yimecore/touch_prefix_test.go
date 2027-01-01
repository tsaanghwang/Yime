package yimecore

import (
	"github.com/tsaanghwang/Yime/go-backend/input_methods/yime/engineapi"
	"os"
	"path/filepath"
	"testing"
)

func touchInput(t *testing.T, e *Engine, raw string) engineapi.State {
	t.Helper()
	s := e.Reset().State
	for _, r := range raw {
		result, err := e.Apply(engineapi.Event{Operation: engineapi.AppendCode, Code: string(r)})
		if err != nil {
			t.Fatal(err)
		}
		s = result.State
	}
	return s
}

func TestTouchDistinctPrefix(t *testing.T) {
	source := writeIndexFixture(t)
	rows := "...\n年\tna\t99\n年\tnb\t98\n能\tnc\t97\n能\tnd\t96\n能\tne\t95\n你\tnf\t94\n尼\tng\t93\n年\tnh\t92\n"
	if err := os.WriteFile(source, []byte(rows), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "test.yidx")
	if _, err := BuildIndexFile("variable", source, path); err != nil {
		t.Fatal(err)
	}
	idx, err := OpenFileIndex(path)
	if err != nil {
		t.Fatal(err)
	}
	defer idx.Close()
	e, err := NewTouchFileEngine(idx, 2)
	if err != nil {
		t.Fatal(err)
	}
	s := touchInput(t, e, "n")
	if len(s.Candidates) != 2 || s.Candidates[0].Code != "na" || s.Candidates[1].Text != "能" || !s.HasNext {
		t.Fatal(s)
	}
	first := s.Candidates[0].ID
	for _, op := range []engineapi.Operation{engineapi.PageNext, engineapi.PagePrevious, engineapi.PageNext} {
		r, err := e.Apply(engineapi.Event{Operation: op})
		if err != nil {
			t.Fatal(err)
		}
		s = r.State
		if op == engineapi.PagePrevious {
			if len(s.Candidates) != 2 || s.Candidates[0].ID != first || s.HasPrevious {
				t.Fatal(s)
			}
		} else if len(s.Candidates) != 2 || s.Candidates[0].Text != "你" || s.Candidates[1].Text != "尼" || s.HasNext {
			t.Fatal(s)
		}
	}
	if _, err := e.Select(first); err == nil {
		t.Fatal("stale selection")
	}
	if r, err := e.Select(s.Candidates[1].ID); err != nil || r.Commit != "尼" {
		t.Fatal(r, err)
	}
	for _, code := range []string{"na", "nb", "nh"} {
		s = touchInput(t, e, code)
		if len(s.Candidates) != 1 || s.Candidates[0].Code != code || !s.Candidates[0].Exact {
			t.Fatal(code, s)
		}
		if r, err := e.Select(s.Candidates[0].ID); err != nil || r.Commit != "年" {
			t.Fatal(r, err)
		}
	}
	other, err := NewFileEngine(idx, 2)
	if err != nil {
		t.Fatal(err)
	}
	if s := touchInput(t, other, "n"); len(s.Candidates) != 2 || s.Candidates[1].Code != "nb" {
		t.Fatal(s)
	}
}

func TestTouchPackagePrefixes(t *testing.T) {
	dir := os.Getenv("YIME_TOUCH_TEST_DICT")
	if dir == "" {
		t.Skip("packaged dictionaries not supplied")
	}
	for _, mode := range []string{"variable", "full", "shorthand"} {
		path := filepath.Join(t.TempDir(), mode+".yidx")
		if _, err := BuildIndexFile(mode, filepath.Join(dir, "yime_"+mode+".dict.yaml"), path); err != nil {
			t.Fatal(err)
		}
		idx, err := OpenFileIndex(path)
		if err != nil {
			t.Fatal(err)
		}
		func() {
			defer idx.Close()
			before, err := NewFileEngine(idx, 9)
			if err != nil {
				t.Fatal(err)
			}
			e, err := NewTouchFileEngine(idx, 9)
			if err != nil {
				t.Fatal(err)
			}
			for _, raw := range []string{"n", "ni", "niDT", "nIQH", "noQG", "nADi", "naDI"} {
				for _, eng := range []*Engine{before, e} {
					s := touchInput(t, eng, raw)
					label := ""
					for _, c := range s.Candidates {
						label += c.Text + "(" + c.Code + ") "
					}
					t.Log(mode, raw, eng == e, label)
					if eng == before {
						continue
					}
					seen := map[string]bool{}
					for page := 0; page < 5; page++ {
						if len(s.Candidates) == 0 || s.HasNext && len(s.Candidates) != 9 {
							t.Fatal(mode, raw, s)
						}
						for _, c := range s.Candidates {
							if seen[c.Text] {
								t.Fatal(mode, raw, page, c.Text)
							}
							seen[c.Text] = true
						}
						if !s.HasNext {
							break
						}
						r, err := eng.Apply(engineapi.Event{Operation: engineapi.PageNext})
						if err != nil {
							t.Fatal(err)
						}
						s = r.State
					}
				}
			}
		}()
	}
}
