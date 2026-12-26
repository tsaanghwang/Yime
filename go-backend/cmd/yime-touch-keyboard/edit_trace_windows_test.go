//go:build windows && (amd64 || arm64)

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/tsaanghwang/Yime/go-backend/internal/installed18uidentity"
	"github.com/tsaanghwang/Yime/go-backend/internal/tsffrontend"
)

// A scripted endpoint pins every request to a session, sequence and ticket.
// Replies come from the script, never from an ID supplied by the client.
type traceCall struct {
	session, sequence uint64
	op, stage, id     string
}

func traceScript(failure string) []traceCall {
	var calls []traceCall
	var session, seq uint64
	add := func(op, stage, id string) {
		seq++
		calls = append(calls, traceCall{session, seq, op, stage, id})
	}
	bind := func() {
		session++
		seq = 0
		add("bind32r2", "bound32r2", "")
	}
	edit := func(i int) {
		id := fmt.Sprintf("%032x", i)
		add("status", "ready", "")
		add("reserve32r2", "verified", id)
		add("edit32r2", "verified", id)
		add("settle32r2", "verified", id)
	}
	bind()
	for i := 1; i <= 7; i++ {
		edit(i)
	}
	id := fmt.Sprintf("%032x", 8)
	switch failure {
	case "status":
		add("status", "identity-changed", "")
		bind()
	case "settled":
		// The edit has a valid terminal receipt. Only the release ACK
		// changes generation. On reconnect only settle32r2 may repeat.
		add("status", "ready", "")
		add("reserve32r2", "verified", id)
		add("edit32r2", "verified", id)
		add("settle32r2", "invalid-reply", id)
		bind()
		add("settle32r2", "verified", id)
	case "lost", "changed", "closed":
		add("status", "ready", "")
		add("reserve32r2", "verified", id)
		add("edit32r2", map[string]string{"lost": "transport-error", "changed": "invalid-reply", "closed": "review-required"}[failure], id)
		// Both discovery and the subsequent review click must obtain
		// independent proof from the original endpoint before release.
		bind()
		add("proof32r2", "verified", id)
		bind()
		add("proof32r2", "verified", id)
		add("settle32r2", "verified", id)
		bind()
	}
	edit(9)
	return calls
}

type tracedHost struct {
	t                   *testing.T
	store               *diskDelivery
	closed              bool
	calls               []traceCall
	session             uint64
	backspaces, inserts int
}

type tracedPipe struct {
	host    *tracedHost
	session uint64
}

func (p *tracedPipe) Close() error { return nil }
func (p *tracedPipe) Exchange(b []byte) ([]byte, error) {
	h := p.host
	var q struct {
		Version                             int
		Operation, ActivationID             string
		Sequence, Generation, Window, Focus uint64
		RecoveryID, Key, Text               *string
		Extend                              *bool
	}
	invalid := func(reason string) ([]byte, error) {
		h.t.Errorf("%s: session %d, sequence %d, operation %s", reason, p.session, q.Sequence, q.Operation)
		return nil, errors.New(reason)
	}
	if err := json.Unmarshal(b, &q); err != nil || len(h.calls) == 0 {
		return invalid("malformed or extra request")
	}
	c := h.calls[0]
	if q.Version != 2 || c.session != p.session || q.Sequence != c.sequence || q.Operation != c.op {
		return invalid("unexpected request or replay")
	}
	h.calls = h.calls[1:]
	if c.op == "bind32r2" {
		if q.Window != 11 || q.Focus != 12 {
			return invalid("wrong target")
		}
	} else if q.ActivationID != "fixture" || q.Generation != 7 {
		return invalid("wrong binding")
	}
	if c.op == "edit32r2" || c.op == "settle32r2" {
		if q.RecoveryID == nil || *q.RecoveryID != c.id {
			return invalid("wrong receipt")
		}
	} else if q.RecoveryID != nil {
		return invalid("unexpected receipt in request")
	}
	if c.op != "edit32r2" && (q.Key != nil || q.Text != nil || q.Extend != nil) {
		return invalid("mutation outside edit32r2")
	}
	if c.op == "edit32r2" || c.op == "proof32r2" || c.op == "settle32r2" {
		state := "YIME4-P"
		if c.op == "settle32r2" {
			state = "YIME4-R"
		}
		if !h.hasSlot(state, c.id) {
			return invalid("missing durable delivery state")
		}
	}
	r := tsffrontend.Reply{Version: 2, Sequence: c.sequence, OK: true, ActivationID: "fixture", Generation: 7}
	switch c.op {
	case "bind32r2":
		r.Outcome = "bound32r2"
	case "status":
		r.Outcome = "ready"
	case "reserve32r2":
		r.Outcome = "reserved32r2-" + c.id
	case "edit32r2":
		if q.Key == nil || q.Text == nil || q.Extend == nil || *q.Extend {
			return invalid("invalid edit")
		}
		if p.session == 1 {
			if *q.Key != "Backspace" || *q.Text != "" {
				return invalid("expected backspace")
			}
			h.backspaces++
		} else {
			if *q.Key != "" || *q.Text != "中文𠀀" {
				return invalid("expected new candidate")
			}
			h.inserts++
		}
		r.Outcome = "done32r2-" + c.id
	case "proof32r2":
		r.Outcome = "done32r2-" + c.id
	case "settle32r2":
		r.Outcome = "settled32r2-" + c.id
	default:
		return invalid("unsupported operation")
	}
	if h.closed && c.id == fmt.Sprintf("%032x", 8) && (c.op == "edit32r2" || c.op == "proof32r2") {
		r.Outcome = "closed32r2-" + c.id
		return json.Marshal(r)
	}
	switch c.stage {
	case "transport-error":
		return nil, errors.New("fixture dropped reply")
	case "invalid-reply", "identity-changed":
		r.Generation++
	}
	return json.Marshal(r)
}

func (h *tracedHost) hasSlot(state, id string) bool {
	buf := make([]byte, boundSize)
	if state == "YIME3-C" {
		buf = buf[:slotSize]
	}
	if h.store.record == nil {
		return false
	}
	if _, err := h.store.record.ReadAt(buf[:], 0); err != nil {
		return false
	}
	target, got, ok := readSlot(buf[:])
	want := hostTarget{11, 12, 13, 14}
	if state == "YIME3-C" {
		want = hostTarget{}
	}
	return ok && string(buf[:7]) == state && got == id && target == want
}

func TestCN55TraceReleaseToReceiptAndRecovery(t *testing.T) {
	for _, failure := range []string{"lost", "status", "settled", "changed", "closed"} {
		t.Run(failure, func(t *testing.T) {
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			trace := tsffrontend.NewTrace()
			script := traceScript(failure)
			h := &tracedHost{t: t, calls: script, closed: failure == "closed"}
			a, _ := autoUIFixture(t, func(target hostTarget) (frontendSession, error) {
				if target != (hostTarget{11, 12, 13, 14}) {
					return nil, errors.New("foreign target")
				}
				h.session++
				client, err := tsffrontend.BindWithTrace(&tracedPipe{h, h.session}, uint64(target.Window), uint64(target.Focus), trace)
				if err != nil {
					return nil, err // Never return a typed nil as a live session.
				}
				return client, nil
			})
			attachFour(t, a)
			a.o.Preview, a.o.TrayPreview = false, false
			a.o.NativeCN = true
			a.edits.trace = trace
			defer runGuard(t.TempDir(), a.host)()
			var ok bool
			if h.store, ok = a.host.store.(*diskDelivery); !ok || a.host.blocked {
				t.Fatal("could not initialize isolated delivery guard")
			}
			a.enableGuardedDelivery()
			now := time.Now()
			settleAutoUI(t, a, now, func() bool { return a.tsf != nil })
			backspace := findFour(t, a, "Backspace")
			for i := 0; i < 7; i++ {
				nativeTap(t, a, backspace)
				if h.backspaces != i+1 || a.host.blocked || !h.hasSlot("YIME3-C", "") {
					t.Fatal("seven confirmed edits should not latch review", h.backspaces)
				}
			}
			nativeTap(t, a, backspace)
			review := failure == "lost" || failure == "changed" || failure == "closed"
			if a.host.blocked != review || a.tsf != nil || !a.preview.fault {
				t.Fatal("wrong revocation state")
			}
			nativeTap(t, a, findFour(t, a, "N10"))
			id := fmt.Sprintf("%032x", 8)
			rebindAt := now.Add(2 * time.Second)
			if review {
				if a.host.pending == nil || a.host.recoveryID != id || !h.hasSlot("YIME4-P", id) || a.bindHost() == nil || a.canContinue() {
					t.Fatal("unknown edit must stay pending")
				}
				a.resumeAutoFocus(a.host.pending)
				if !a.host.blocked || a.tsf != nil || a.follow.pending {
					t.Fatal("premature acknowledgement unlocked the edit")
				}
				settleAutoUI(t, a, now.Add(time.Second), func() bool { return !a.follow.pending })
				if !a.host.blocked || a.tsf != nil || !a.canContinue() || !h.hasSlot("YIME4-P", id) {
					t.Fatal("proof must enable review without automatic rebind")
				}
				gridTap(a, a.nativeCN.four.reviewLayout().confirm)
				if !a.follow.pending || !a.host.blocked || a.tsf != nil {
					t.Fatal("click must wait for a fresh proof")
				}
				// Drain this click before another timed discovery can start.
				rebindAt = a.follow.lastAttempt
				settleAutoUI(t, a, rebindAt, func() bool { return !a.host.blocked || !a.follow.pending })
				if a.host.blocked || a.host.pending != nil || a.host.unreleasedID != "" || !h.hasSlot("YIME3-C", "") {
					t.Fatal("click did not verify and release the original receipt")
				}
			} else if failure == "settled" && (a.host.unreleasedID != id || !h.hasSlot("YIME4-R", id)) {
				t.Fatal("lost release obligation")
			}
			settleAutoUI(t, a, rebindAt, func() bool { return !a.follow.pending })
			if a.tsf == nil || a.preview.fault {
				t.Fatal("fresh session not adopted after settlement")
			}
			want := map[string]int{"lost": 8, "status": 7, "settled": 8, "changed": 8, "closed": 8}[failure]
			if h.inserts != 0 || h.backspaces != want || a.host.blocked || a.host.recoveryID != "" || a.host.unreleasedID != "" || !h.hasSlot("YIME3-C", "") {
				t.Fatal("old mutation replayed or settlement incomplete")
			}
			previewAction(t, a.preview, "input", "a", "")
			box := a.nativeCandidateBox(0, len(a.preview.snapshot.State.Candidates))
			x, y := (box.L+box.R)/2, (box.T+box.B)/2
			a.down(77, x, y)
			a.up(77, x, y)
			if h.inserts != 1 || h.backspaces != want || len(h.calls) != 0 || !h.hasSlot("YIME3-C", "") {
				t.Fatal("wrong edit counts", h.inserts, h.backspaces, len(h.calls))
			}
			checkDeliveryTrace(t, trace.Snapshot().Recent, script, review)
		})
	}
}

func checkDeliveryTrace(t *testing.T, events []tsffrontend.TraceEvent, calls []traceCall, review bool) {
	t.Helper()
	var actions, paused, confirmed, acknowledgements int
	var action uint64
	var reply, released bool
	for _, e := range events {
		if e.Operation == "ui" {
			switch e.Stage {
			case "release", "release-backspace", "release-candidate":
				actions++
				if (actions <= 8 && e.Stage != "release-backspace") || (actions == 9 && e.Stage != "release-candidate") {
					t.Fatal("wrong release", e)
				}
				action = e.Index
				released = false
			case "acknowledge":
				acknowledgements++
				if !review || actions != 8 || e.Blocked {
					t.Fatal("unexpected acknowledgement", e)
				}
			case "paused":
				if e.Blocked {
					paused++
				}
			case "confirmed":
				wantAction := confirmed + 1
				if wantAction == 8 { // The eighth release revoked the session.
					wantAction = 9
				}
				if !released || e.Action != action || actions != wantAction {
					t.Fatal("unpaired confirmation", e)
				}
				confirmed++
				released = false
			}
			continue
		}
		if len(calls) == 0 {
			t.Fatal("extra transport event", e)
		}
		c := calls[0]
		stage, gen, replyGen, paired := "exchange", uint64(7), uint64(0), uint64(0)
		if c.op == "bind32r2" {
			gen = 0
		}
		if c.op == "status" || c.op == "edit32r2" {
			if action == 0 {
				t.Fatal("missing release", e)
			}
			paired = action
		}
		if reply {
			stage = c.stage
			if c.op == "settle32r2" && stage == "verified" {
				released = true
			}
			switch stage {
			case "invalid-reply", "identity-changed":
				replyGen = 8
			case "transport-error":
				replyGen = 0
			default:
				replyGen = 7
			}
			calls = calls[1:]
		}
		if e.Operation != c.op || e.Stage != stage || e.Session != c.session || e.Sequence != c.sequence || e.Action != paired || e.Generation != gen || e.ReplyGeneration != replyGen || e.ActivationChanged {
			t.Fatalf("unpaired event %+v, want %+v stage %s action %d", e, c, stage, paired)
		}
		reply = !reply
	}
	wantAcks := 0
	if review {
		wantAcks = 1
	}
	if actions != 9 || len(calls) != 0 || reply || (paused > 0) != review || confirmed != 8 || acknowledgements != wantAcks {
		t.Fatal(actions, len(calls), reply, paused, confirmed, acknowledgements)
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
