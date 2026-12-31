package main

import (
	"encoding/json"
	"errors"
	"testing"

	tk "github.com/tsaanghwang/Yime/go-backend/internal/touchkeyboard"
	"github.com/tsaanghwang/Yime/go-backend/internal/tsffrontend"
)

// Exercise the real R2 client and delivery gate without OS input or a live slot.
type focusReceiptFixture struct {
	t               *testing.T
	mode, state     string
	origin, current hostTarget
	endpoint        [32]byte
	edits, releases int
}

const focusReceiptID = "0123456789abcdef0123456789abcdef"

func (f *focusReceiptFixture) begin(target hostTarget, id string, endpoint [32]byte) (string, error) {
	if f.state != "" || target != f.origin || id != focusReceiptID || endpoint != f.endpoint {
		f.t.Fatal("bad reservation")
	}
	f.state = "P"
	return id, nil
}
func (f *focusReceiptFixture) stageRelease(target hostTarget, id string) error {
	if f.state != "P" || target != f.origin || id != focusReceiptID {
		f.t.Fatal("foreign settlement")
	}
	if f.mode == "save-failure" {
		return errors.New("cannot flush R")
	}
	f.state = "R"
	return nil
}
func (f *focusReceiptFixture) matchesRelease(target hostTarget, id string, endpoint [32]byte) bool {
	return f.state == "R" && target == f.origin && id == focusReceiptID && endpoint == f.endpoint
}
func (f *focusReceiptFixture) settle() error {
	if f.state != "R" || f.releases != 1 {
		f.t.Fatal("cleared without release")
	}
	f.state = "C"
	return nil
}
func (f *focusReceiptFixture) Close() error { return nil }
func (f *focusReceiptFixture) Exchange(b []byte) ([]byte, error) {
	var q struct {
		Operation, RecoveryID, Key, Text string
		Sequence                         uint64
	}
	if err := json.Unmarshal(b, &q); err != nil {
		return nil, err
	}
	r := tsffrontend.Reply{Version: 2, Sequence: q.Sequence, Generation: 7, ActivationID: "fixture", OK: true}
	switch q.Operation {
	case "bind32r2":
		r.Outcome = "bound32r2"
	case "reserve32r2":
		r.Outcome = "reserved32r2-" + focusReceiptID
	case "edit32r2":
		f.edits++
		want, text := "PasteText", ""
		switch f.mode {
		case "text", "text-lost":
			want, text = "", "音元"
		case "enter":
			want = "Enter"
		}
		if f.mode == "held" {
			want = "Backspace"
		}
		if f.state != "P" || q.Key != want || q.Text != text || q.RecoveryID != focusReceiptID || f.edits != 1 {
			f.t.Fatal("wrong edit or replay")
		}
		f.current.Focus++
		r.Outcome = "done32r2-" + focusReceiptID
		switch f.mode {
		case "lost", "text-lost":
			return nil, errors.New("missing reply")
		case "wrong-id":
			r.Outcome = "done32r2-1123456789abcdef0123456789abcdef"
		case "generation":
			r.Generation++
		case "legacy":
			r.Outcome = "delivered"
		case "busy", "closed", "none":
			r.Outcome = f.mode + "32r2-" + focusReceiptID
		}
	case "settle32r2":
		if f.current != f.origin || f.state != "R" || q.RecoveryID != focusReceiptID {
			f.t.Fatal("foreign release")
		}
		f.releases++
		r.Outcome = "settled32r2-" + focusReceiptID
	default:
		f.t.Fatal("unexpected operation", q.Operation)
	}
	return json.Marshal(r)
}

func TestR2ReceiptThenFocusChange(t *testing.T) {
	for _, mode := range []string{"done", "text", "text-lost", "enter", "held", "none", "closed", "busy", "lost", "wrong-id", "generation", "legacy", "save-failure"} {
		t.Run(mode, func(t *testing.T) {
			f := &focusReceiptFixture{t: t, mode: mode, origin: hostTarget{11, 12, 13, 14}}
			f.current = f.origin
			c, err := tsffrontend.Bind(f, 11, 12)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			f.endpoint = c.Endpoint()
			g := deliveryGate{
				current: func() hostTarget { return f.current },
				store:   f, origin: f.endpoint, reserve: c.Reserve, release: c.ReleaseTerminal,
				unknownCounts: map[string]uint64{"Ctrl+V": 2},
			}
			g.send = func(_ hostTarget, o tk.Output) error { return c.EditReserved(g.recoveryID, o.Text, o.Key, false, 1) }
			if err := g.bind(f.origin); err != nil {
				t.Fatal(err)
			}
			old := g.ticket()
			output := tk.Output{Key: "CtrlV"}
			if mode == "text" || mode == "text-lost" {
				output = tk.Output{Text: "音元"}
			} else if mode == "enter" {
				output.Key = "Enter"
			} else if mode == "held" {
				output.Key = "Backspace"
				g.send = func(_ hostTarget, o tk.Output) error {
					result := c.HeldReserved(g.recoveryID, o.Key, false, 11, 2, 3, 1)
					return g.heldResult(old, o.Key, result)
				}
			}
			err = g.deliver(old, "one", output)
			if err == nil || f.edits != 1 || f.releases != 0 {
				t.Fatal("must revoke without releasing to new focus", err)
			}
			if mode != "done" && mode != "text" && mode != "enter" && mode != "held" && mode != "none" {
				if !g.blocked || g.pending == nil || g.reviewTarget != f.origin || g.recoveryID != focusReceiptID ||
					f.state != "P" || g.bindAutomatic(f.current) == nil || g.acknowledge(g.pending) ||
					g.pending.running != (mode == "busy") {
					t.Fatal("lost review protection")
				}
				if mode == "text-lost" {
					if g.unknownCounts["文字/候选"] != 1 {
						t.Fatal("missing text reply must require review")
					}
				} else if mode != "save-failure" && g.unknownCounts["Ctrl+V"] != 3 {
					t.Fatal("unknown count")
				}
				return
			}
			if g.blocked || g.pending != nil || g.reviewTarget != (hostTarget{}) || len(g.unknownCounts) != 1 ||
				g.unknownCounts["Ctrl+V"] != 2 || !g.hasRelease(focusReceiptID, f.origin, f.endpoint) {
				t.Fatalf("blocked=%t state=%s counts=%v", g.blocked, f.state, g.unknownCounts)
			}
			if g.finishRelease(f.current, g.release) == nil {
				t.Fatal("foreign target freed R")
			}
			f.current = f.origin
			if g.finishRelease(f.origin, func(string) error { return errors.New("missing ACK") }) == nil ||
				!g.hasRelease(focusReceiptID, f.origin, f.endpoint) || f.edits != 1 {
				t.Fatal("missing release ACK lost the original R")
			}
			if g.valid(old) || g.finishRelease(f.origin, g.release) != nil || f.state != "C" ||
				g.bindAutomatic(f.origin) != nil || g.deliver(old, "one", output) == nil || f.edits != 1 {
				t.Fatal("release or old ticket failure")
			}
		})
	}
}
