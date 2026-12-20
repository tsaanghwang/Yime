//go:build windows && (amd64 || arm64)

package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/tsaanghwang/Yime/go-backend/internal/installed18uidentity"
	"testing"
	"time"

	"github.com/tsaanghwang/Yime/go-backend/internal/tsffrontend"
)

type tracedPipe struct {
	edits int
	fail  string
}

func (p *tracedPipe) Close() error { return nil }
func (p *tracedPipe) Exchange(b []byte) ([]byte, error) {
	var q struct {
		Operation string
		Sequence  uint64
	}
	if err := json.Unmarshal(b, &q); err != nil {
		return nil, err
	}
	r := tsffrontend.Reply{Version: 2, Sequence: q.Sequence, OK: true, ActivationID: "fixture", Generation: 7}
	switch q.Operation {
	case "bind":
		r.Outcome = "bound"
	case "status":
		r.Outcome = "ready"
		if p.fail == "status" {
			r.Generation++
		}
	case "edit", "key":
		p.edits++
		if p.fail == "lost" {
			return nil, errors.New("fixture dropped reply")
		}
		r.Outcome = "applied"
		if q.Operation == "key" {
			r.Outcome = "delivered"
		}
		// The target changed right after the key reached the application.
		if p.fail == "settled" {
			r.Generation++
		}
	default:
		return nil, errors.New("unexpected operation")
	}
	return json.Marshal(r)
}

func TestCN55TraceReleaseToReceiptAndRecovery(t *testing.T) {
	for _, failure := range []string{"lost", "status", "settled"} {
		t.Run(failure, func(t *testing.T) {
			trace := tsffrontend.NewTrace()
			first, next := &tracedPipe{}, &tracedPipe{}
			current := first
			a, _ := autoUIFixture(t, func(hostTarget) (frontendSession, error) {
				return tsffrontend.BindWithTrace(current, 11, 12, trace)
			})
			n := nativeCNFixture(t)
			a.o.NativeCN = true
			a.nativeCN, a.s = n.nativeCN, n.s
			a.edits.trace = trace
			now := time.Now()
			settleAutoUI(t, a, now, func() bool { return a.tsf != nil })
			for i := 0; i < 7; i++ {
				nativeTap(t, a, "CN.CTL.backspace")
			}
			if first.edits != 7 || a.host.blocked {
				t.Fatal("seven confirmed edits should not latch review", first.edits)
			}
			first.fail = failure
			nativeTap(t, a, "CN.CTL.backspace")
			// Backspace is a host key. Only a lost receipt leaves its outcome unknown.
			review := failure == "lost"
			if a.host.blocked != review || a.tsf != nil || !a.preview.fault {
				t.Fatal("wrong revocation state")
			}
			nativeTap(t, a, "CN.SOUND.M06")
			current = next
			if review {
				a.pollAutoFocus(now.Add(time.Second))
				if a.follow.pending || !a.host.blocked {
					t.Fatal("automatic rebind")
				}
				if err := a.bindHost(); err != nil {
					t.Fatal(err)
				}
			}
			settleAutoUI(t, a, now.Add(2*time.Second), func() bool { return a.tsf != nil })
			if next.edits != 0 {
				t.Fatal("old mutation replayed")
			}
			previewAction(t, a.preview, "input", "a", "")
			box := a.nativeCandidateBox(0, len(a.preview.snapshot.State.Candidates))
			x, y := (box.L+box.R)/2, (box.T+box.B)/2
			a.down(77, x, y)
			a.up(77, x, y)
			if next.edits != 1 || first.edits != map[string]int{"lost": 8, "status": 7, "settled": 8}[failure] {
				t.Fatal("wrong edit counts")
			}
			var actions, ok, paused, confirmed int
			var issue, resumed bool
			var action uint64
			for _, e := range trace.Snapshot().Recent {
				switch e.Stage {
				case "release", "release-backspace", "release-candidate":
					actions++
					action = e.Index
				case "exchange", "applied", "delivered", "ready", "identity-changed", "key-settled", "transport-error":
					if e.Operation != "bind" && (e.Action == 0 || e.Action != action) {
						t.Fatal("unpaired", e)
					}
				}
				switch e.Stage {
				case "delivered":
					if e.Operation == "backspace" && e.Session == 1 {
						ok++
					}
				case "applied":
					if e.Operation == "insert" && e.Session == 2 && e.Sequence == 3 {
						resumed = true
					}
				case "identity-changed", "key-settled", "transport-error":
					want := map[string]string{"lost": "transport-error", "status": "identity-changed", "settled": "key-settled"}[failure]
					issue = e.Stage == want && e.Session == 1 && e.Generation == 7 && (failure == "lost" || e.ReplyGeneration == 8) &&
						((failure != "status" && e.Operation == "backspace" && e.Sequence == 17) || (failure == "status" && e.Operation == "status" && e.Sequence == 16))
				case "paused":
					if e.Blocked {
						paused++
					}
				case "confirmed":
					confirmed++
				}
			}
			if actions != 9 || ok != 7 || !issue || !resumed || (paused > 0) != review || confirmed != 8 {
				t.Fatal(actions, ok, issue, resumed, paused, confirmed)
			}
		})
	}
}

func TestCN55TraceSnapshotIsolated(t *testing.T) {
	root := t.TempDir()
	t.Setenv("LocalAppData", root)
	a := &ui{}
	a.saveEditTrace()
	files, _ := os.ReadDir(root)
	if len(files) != 0 {
		t.Fatal("disabled trace created files")
	}
	a.edits = editObserver{trace: tsffrontend.NewTrace(), baseTickMs: 27}
	a.edits.trace.UI("paused", 1, 0, 3, 4, true, true)
	a.saveEditTrace()
	a.saveEditTrace()
	names, err := filepath.Glob(filepath.Join(root, installed18uidentity.DiagnosticsDirectory, "Diagnostics", "cn55-edit-*.json"))
	if err != nil || len(names) != 2 {
		t.Fatal("missing or overwritten snapshot")
	}
	b, err := os.ReadFile(names[0])
	var snapshot struct {
		BaseTickMs uint64
		tsffrontend.TraceSnapshot
	}
	if err != nil || json.Unmarshal(b, &snapshot) != nil || snapshot.BaseTickMs != 27 || snapshot.Total != 1 || snapshot.Recent[0].Stage != "paused" {
		t.Fatal("snapshot mismatch")
	}
}

func TestCN55TraceOptIn(t *testing.T) {
	for _, v := range []string{"", "true", "1"} {
		t.Setenv("YIME_CN55_FRONTEND_TRACE", v)
		for _, native := range []bool{false, true} {
			for _, installed := range []bool{false, true} {
				a := &ui{o: options{NativeCN: native, InstalledTSF: installed}}
				a.startEditTrace()
				if (a.edits.trace != nil) != (installed18uidentity.Acceptance && v == "1" && native && installed) {
					t.Fatal(v, native, installed)
				}
			}
		}
	}
}
