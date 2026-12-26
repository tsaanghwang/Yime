package tsffrontend

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
)

type fakeTransport struct {
	calls          int
	closed         bool
	mutate         func(map[string]any)
	writeErr       bool
	beforeWriteErr bool
	requests       []map[string]any
}

func TestBindReasonSurvivesWithoutReplayOrArbitraryText(t *testing.T) {
	for _, reason := range []string{"focus-owner-mismatch", "no-focused-document", "no-top-context", "focus-changed", "key-focus-missing", "profile-inactive", "context-read-only", "context-loading", "generation-exhausted", "native-host-required", "native-peer-required", "private-document-text"} {
		tr := &fakeTransport{mutate: func(r map[string]any) { r["ok"] = false; r["outcome"] = "bind-rejected"; r["reason"] = reason }}
		_, err := Bind(tr, 42, 43)
		if err == nil || !tr.closed || tr.calls != 1 {
			t.Fatal("bind failure retried or accepted")
		}
		if strings.Contains(err.Error(), reason) != (reason != "private-document-text") {
			t.Fatal("reason not safely preserved", err)
		}
	}
	tr := &fakeTransport{}
	if _, err := Bind(tr, 42, 0); err == nil || tr.calls != 0 || !tr.closed {
		t.Fatal("missing focus sent")
	}
}

func TestVerifiedDeleteBoundary(t *testing.T) {
	for _, key := range []string{"Delete", "Backspace", "End", ""} {
		tr := &fakeTransport{}
		c, err := Bind(tr, 42, 43)
		if err != nil {
			t.Fatal(err)
		}
		tr.mutate = func(r map[string]any) { r["outcome"] = "delete-boundary" }
		text := ""
		if key == "" {
			text = "x"
		}
		err = c.Edit(text, key, false)
		tr.mutate = nil
		if key == "Delete" || key == "Backspace" {
			if err != ErrDeleteBoundary || tr.closed || c.Edit("d", "", false) != nil || tr.calls != 3 {
				t.Fatalf("%q: no-op should preserve session for next action: %v", key, err)
			}
		} else if err == nil || err == ErrDeleteBoundary || !tr.closed {
			t.Fatalf("%q: invalid no-op receipt accepted", key)
		}
	}
}

func TestNavigationLimitOnlyForMatchingEdit(t *testing.T) {
	for _, key := range []string{"ArrowLeft", "ArrowRight", "LineStart", "LineEnd", "LineUp", "LineDown", "PageUp", "PageDown", "Backspace", "Delete", "SelectAll", "Enter", ""} {
		tr := &fakeTransport{}
		c, err := Bind(tr, 42, 43)
		if err != nil {
			t.Fatal(err)
		}
		tr.mutate = func(r map[string]any) { r["outcome"] = "navigation-limit" }
		text := ""
		if key == "" {
			text = "x"
		}
		err = c.Edit(text, key, false)
		tr.mutate = nil
		switch key {
		case "Backspace", "Delete", "SelectAll", "Enter", "":
			if err == nil || err == ErrNavigationLimit || !tr.closed {
				t.Fatalf("%q: accepted a mismatched receipt", key)
			}
		default:
			if err != ErrNavigationLimit || tr.closed || c.Edit("a", "", false) != nil || tr.calls != 3 {
				t.Fatalf("%q: navigation limit must allow the next distinct edit: %v", key, err)
			}
		}
	}
}

func (f *fakeTransport) Close() error { f.closed = true; return nil }
func (f *fakeTransport) Exchange(b []byte) ([]byte, error) {
	f.calls++
	if f.beforeWriteErr {
		return nil, &requestNotWrittenError{reason: "not entered WriteFile"}
	}
	if f.writeErr {
		return nil, errors.New("lost reply")
	}
	var q map[string]any
	_ = json.Unmarshal(b, &q)
	f.requests = append(f.requests, q)
	outcome := "applied"
	if q["operation"] == "bind32r2" {
		outcome = "bound32r2"
	} else if q["operation"] == "status" {
		outcome = "ready"
	} else if q["operation"] == "key" {
		outcome = "delivered"
	}
	r := map[string]any{"version": 2, "sequence": q["sequence"], "ok": true, "outcome": outcome, "retryAllowed": false, "activationId": "activation-1", "generation": uint64(7)}
	if f.mutate != nil {
		f.mutate(r)
	}
	return json.Marshal(r)
}
func TestCommitRequiresAppliedAndNeverReplays(t *testing.T) {
	for _, outcome := range []string{"pending", "unknown", "failed", "queued"} {
		t.Run(outcome, func(t *testing.T) {
			tr := &fakeTransport{}
			c, e := Bind(tr, 42, 43)
			if e != nil {
				t.Fatal(e)
			}
			tr.mutate = func(r map[string]any) { r["outcome"] = outcome }
			if c.Edit("你", "", false) == nil {
				t.Fatal("accepted unconfirmed edit")
			}
			n := tr.calls
			if c.Edit("你", "", false) == nil || tr.calls != n || !tr.closed {
				t.Fatal("replayed stopped edit")
			}
		})
	}
}
func TestTransportLossStopsSession(t *testing.T) {
	tr := &fakeTransport{}
	c, _ := Bind(tr, 42, 43)
	tr.writeErr = true
	if c.Edit("a", "", false) == nil {
		t.Fatal("accepted lost reply")
	}
	if !tr.closed {
		t.Fatal("not closed")
	}
}
func TestIdentityAndReplyShape(t *testing.T) {
	for _, field := range []string{"sequence", "version", "retryAllowed", "ok", "missing"} {
		t.Run(field, func(t *testing.T) {
			tr := &fakeTransport{mutate: func(r map[string]any) {
				switch field {
				case "sequence", "version":
					r[field] = 99
				case "retryAllowed":
					r[field] = true
				case "ok":
					r[field] = false
				default:
					delete(r, "retryAllowed")
				}
			}}
			if _, e := Bind(tr, 42, 43); e == nil || !tr.closed {
				t.Fatal("accepted malformed bind")
			}
		})
	}
}
func TestTextAndEditingContracts(t *testing.T) {
	tr := &fakeTransport{}
	c, e := Bind(tr, 42, 43)
	if e != nil {
		t.Fatal(e)
	}
	for _, key := range []string{"Enter", "Tab", "Backspace", "Delete", "ArrowLeft", "ArrowRight", "Home", "End", "SelectAll"} {
		if e = c.Edit("", key, false); e != nil {
			t.Fatal(key, e)
		}
	}
	if e = c.Edit("你😀", "", false); e != nil {
		t.Fatal(e)
	}
	before := tr.calls
	for _, key := range []string{"F1", "Escape", "Ctrl+V"} {
		if c.Edit("", key, false) == nil {
			t.Fatal("unsupported key")
		}
	}
	if c.Edit("x", "", true) == nil || c.Edit("", "Delete", true) == nil || tr.calls != before {
		t.Fatal("invalid edit sent")
	}
}
func TestHeldKeyContact(t *testing.T) {
	tr := &fakeTransport{}
	c, err := Bind(tr, 42, 43)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"Escape", "PageUp", "LineEnd", "Enter", "CtrlA", "CtrlC", "CtrlX", "CtrlV", "CtrlZ", "CtrlY", "CtrlS", "ShiftDelete"} {
		if c.HeldKey(k, 11, 12, 13, 0) == nil {
			t.Fatal(k)
		}
	}
	if c.HeldKey("ArrowLeft", 11, 0, 13, 0) == nil || len(tr.requests) != 1 {
		t.Fatal("invalid hold crossed transport")
	}
	tr.mutate = func(r map[string]any) { r["outcome"] = "hold-stopped" }
	if err = c.HeldKey("Backspace", 11, 12, 13, 0); err != ErrHoldStopped {
		t.Fatal(err)
	}
	q := tr.requests[1]
	if len(q) != 9 || q["holdWindow"] != float64(11) || q["hold"] != float64(12) || q["holdStart"] != float64(13) || q["generation"] != float64(7) {
		t.Fatal(q)
	}
	tr.mutate = nil
	if err := c.HeldKey("Delete", 11, 14, 15, 0); err != ErrUnverified || !tr.closed || tr.requests[2]["key"] != "Delete" {
		t.Fatal("held Delete", err)
	}
	if c.Key("ArrowLeft") == nil || len(tr.requests) != 3 {
		t.Fatal("new tap after uncertain handoff")
	}
}
func TestHostKeyOutcomes(t *testing.T) {
	bind := func() (*fakeTransport, *Client) {
		tr := &fakeTransport{}
		c, err := Bind(tr, 42, 43)
		if err != nil {
			t.Fatal(err)
		}
		return tr, c
	}
	tr, c := bind()
	keys := []string{"ArrowLeft", "ArrowRight", "LineUp", "LineDown", "LineStart", "LineEnd", "PageUp", "PageDown", "Backspace", "Delete",
		"CtrlA", "CtrlC", "CtrlX", "CtrlV", "CtrlZ", "CtrlY", "CtrlS", "ShiftLeft", "ShiftRight", "ShiftUp", "ShiftDown"}
	for _, key := range keys {
		tr, c = bind()
		if err := c.Key(key); err != ErrUnverified || !tr.closed {
			t.Fatal(key, err)
		}
		q := tr.requests[1]
		if len(q) != 6 || q["operation"] != "key" || q["key"] != key || q["activationId"] != "activation-1" || q["generation"] != float64(7) {
			t.Fatalf("wrong key request: %+v", q)
		}
	}
	tr, c = bind()
	before := tr.calls
	for _, key := range []string{"Enter", "Tab", "Home", "End", "SelectAll", "PairRound", "F1", ""} {
		if HostKey(key) || c.Key(key) == nil || tr.calls != before || tr.closed {
			t.Fatalf("%q must stay off the key route", key)
		}
	}

	for outcome, want := range map[string]error{"key-expired": ErrKeyExpired, "key-modifier-held": ErrKeyModifierHeld, "key-not-sent": ErrKeyNotSent} {
		tr, c := bind()
		tr.mutate = func(r map[string]any) { r["outcome"] = outcome }
		err := c.Key("Backspace")
		tr.mutate = nil
		if err != want || tr.closed || !ConfirmedNoOp("Backspace", err) || ConfirmedNoOp("Enter", err) || c.Edit("x", "", false) != nil || c.Key("Backspace") != ErrUnverified {
			t.Fatalf("%s: an undelivered key must keep the session: %v", outcome, err)
		}
		// The same receipt is meaningless for a TSF edit.
		tr, c = bind()
		tr.mutate = func(r map[string]any) { r["outcome"] = outcome }
		if err = c.Edit("", "Backspace", false); err == nil || err == want || !tr.closed {
			t.Fatalf("%s accepted for a TSF edit", outcome)
		}
	}

	settled := func(name string, mutate func(map[string]any), delivered bool) {
		tr, c := bind()
		tr.mutate = mutate
		err := c.Key("Delete")
		var known *KeySettledError
		if !errors.As(err, &known) || known.Delivered != delivered || !tr.closed {
			t.Fatalf("%s: outcome is known and ends the session: %v", name, err)
		}
		n := tr.calls
		if c.Key("Delete") == nil || tr.calls != n {
			t.Fatalf("%s: ended session sent another key", name)
		}
	}
	settled("rejected", func(r map[string]any) { r["ok"] = false; r["outcome"] = "key-rejected"; r["reason"] = "focus-changed" }, false)
	settled("stale", func(r map[string]any) {
		r["ok"] = false
		r["outcome"] = "key-rejected"
		r["reason"] = "stale-generation"
	}, false)
	settled("expired then revoked", func(r map[string]any) { r["outcome"] = "key-expired"; r["generation"] = uint64(8) }, false)

	for name, mutate := range map[string]func(map[string]any){
		"unknown": func(r map[string]any) { r["ok"] = false; r["outcome"] = "unknown" },
		"arbitrary reason": func(r map[string]any) {
			r["ok"] = false
			r["outcome"] = "key-rejected"
			r["reason"] = "private-document-text"
		},
		"applied":                func(r map[string]any) { r["outcome"] = "applied" },
		"delivered then revoked": func(r map[string]any) { r["generation"] = uint64(8) },
		"delivered not ok":       func(r map[string]any) { r["ok"] = false },
		"unknown and stale":      func(r map[string]any) { r["ok"] = false; r["outcome"] = "unknown"; r["generation"] = uint64(8) },
		"delivered + reason":     func(r map[string]any) { r["reason"] = "focus-changed" },
	} {
		tr, c := bind()
		tr.mutate = mutate
		err := c.Key("ArrowLeft")
		var known *KeySettledError
		if err == nil || errors.As(err, &known) || ConfirmedNoOp("ArrowLeft", err) || !tr.closed {
			t.Fatalf("%s: uncertain key receipt must stay uncertain: %v", name, err)
		}
	}
	tr, c = bind()
	tr.writeErr = true
	err := c.Key("ArrowLeft")
	var known *KeySettledError
	if err == nil || errors.As(err, &known) || !tr.closed || !strings.Contains(err.Error(), "unknown") {
		t.Fatalf("lost key receipt: %v", err)
	}
}

func TestReplyRejectsDuplicateAndNull(t *testing.T) {
	for _, raw := range []string{
		`{"version":2,"sequence":1,"ok":true,"outcome":"bound32r2","retryAllowed":null,"activationId":"a","generation":1}`,
		`{"version":2,"sequence":1,"ok":false,"ok":true,"outcome":"bound32r2","retryAllowed":false,"activationId":"a","generation":1}`,
		`{"version":2,"sequence":1,"ok":true,"outcome":"bound32r2","retryAllowed":false,"activationId":"a","activationId":"b","generation":1}`,
		`{"version":2,"sequence":1,"ok":true,"outcome":"bound32r2","retryAllowed":false,"activationId":"a","generation":null}`,
	} {
		if validReplyObject([]byte(raw)) {
			t.Fatal("ambiguous receipt accepted")
		}
	}
}

func TestStatusIsReadOnlyAndPinsBoundIdentity(t *testing.T) {
	tr := &fakeTransport{}
	c, err := Bind(tr, 42, 43)
	if err != nil {
		t.Fatal(err)
	}
	if err = c.Status(); err != nil {
		t.Fatal(err)
	}
	if err = c.Edit("新", "", false); err != nil {
		t.Fatal(err)
	}
	for i, q := range tr.requests {
		if q["version"] != float64(2) || q["sequence"] != float64(i+1) {
			t.Fatalf("wrong wire identity: %+v", q)
		}
		if i == 0 {
			if len(q) != 5 || q["operation"] != "bind32r2" || q["activationId"] != nil || q["generation"] != nil {
				t.Fatalf("bind did not establish a new identity: %+v", q)
			}
			continue
		}
		if q["activationId"] != "activation-1" || q["generation"] != float64(7) {
			t.Fatalf("bound identity not echoed: %+v", q)
		}
	}
	q := tr.requests[1]
	if q["operation"] != "status" || len(q) != 5 || q["text"] != nil || q["key"] != nil || q["extend"] != nil {
		t.Fatalf("status included an edit: %+v", q)
	}
	if tr.requests[2]["operation"] != "edit" || len(tr.requests[2]) != 8 {
		t.Fatal("wrong edit shape")
	}
}

func TestStatusAndEditRejectNewIdentityWithoutAdoptingIt(t *testing.T) {
	for _, operation := range []string{"status", "edit"} {
		for _, field := range []string{"activationId", "generation"} {
			t.Run(operation+"/"+field, func(t *testing.T) {
				tr := &fakeTransport{}
				c, err := Bind(tr, 42, 43)
				if err != nil {
					t.Fatal(err)
				}
				tr.mutate = func(r map[string]any) {
					if field == "activationId" {
						r[field] = "new-activation"
					} else {
						r[field] = uint64(8)
					}
				}
				if operation == "status" {
					err = c.Status()
				} else {
					err = c.Edit("旧", "", false)
				}
				if err == nil || !tr.closed || c.activationID != "activation-1" || c.generation != 7 {
					t.Fatal("adopted an unbound identity", err)
				}
				calls := tr.calls
				if c.Status() == nil || c.Edit("旧", "", false) == nil || tr.calls != calls {
					t.Fatal("stale client retried or edited")
				}
			})
		}
	}
}

func TestStatusUnavailableAndTransportLossAreNotEditOutcomes(t *testing.T) {
	for _, failure := range []string{"context-changed", "lease-inactive", "stale-generation", "private-document-text", "transport"} {
		t.Run(failure, func(t *testing.T) {
			tr := &fakeTransport{}
			c, err := Bind(tr, 42, 43)
			if err != nil {
				t.Fatal(err)
			}
			tr.mutate = func(r map[string]any) { r["outcome"], r["reason"] = "unavailable", failure }
			tr.writeErr = failure == "transport"
			err = c.Status()
			if err == nil || !tr.closed || strings.Contains(err.Error(), "edit result unknown") {
				t.Fatal("status incorrectly treated as a document mutation", err)
			}
			if failure == "private-document-text" && strings.Contains(err.Error(), failure) {
				t.Fatal("untrusted status reason disclosed")
			}
			if c.Edit("新", "", false) == nil || tr.calls != 2 {
				t.Fatal("unavailable status allowed later edits")
			}
		})
	}
}

func TestV2IdentityAndStrictReplyShape(t *testing.T) {
	for _, failure := range []string{"missing-activation", "missing-generation", "empty-activation", "long-activation", "nul-activation", "zero-generation", "negative-generation", "fraction-generation", "string-generation", "v1", "extra", "missing-ok"} {
		t.Run(failure, func(t *testing.T) {
			tr := &fakeTransport{mutate: func(r map[string]any) {
				switch failure {
				case "missing-activation":
					delete(r, "activationId")
				case "missing-generation":
					delete(r, "generation")
				case "empty-activation":
					r["activationId"] = ""
				case "long-activation":
					r["activationId"] = strings.Repeat("a", 129)
				case "nul-activation":
					r["activationId"] = "a\x00b"
				case "zero-generation":
					r["generation"] = 0
				case "negative-generation":
					r["generation"] = -1
				case "fraction-generation":
					r["generation"] = 1.5
				case "string-generation":
					r["generation"] = "7"
				case "v1":
					r["version"] = 1
				case "extra":
					r["target"] = "forged"
				case "missing-ok":
					delete(r, "ok")
				}
			}}
			if _, err := Bind(tr, 42, 43); err == nil || tr.calls != 1 || !tr.closed {
				t.Fatal("malformed v2 bind accepted or retried", err)
			}
		})
	}
}

func TestLostEditReceiptCannotBeRecoveredByStatus(t *testing.T) {
	tr := &fakeTransport{}
	c, err := Bind(tr, 42, 43)
	if err != nil {
		t.Fatal(err)
	}
	tr.writeErr = true
	if err = c.Edit("已写但回包丢失", "", false); err == nil || !strings.Contains(err.Error(), "result unknown") {
		t.Fatal("edit transport loss was not unknown", err)
	}
	tr.writeErr = false
	if c.Status() == nil || c.Edit("已写但回包丢失", "", false) == nil || tr.calls != 2 {
		t.Fatal("status recovered a failed edit session or replayed it")
	}
	if err = c.Close(); err != nil || tr.calls != 2 {
		t.Fatal("close sent another request after unknown result", err)
	}
}

func TestStatusDoesNotAcceptAnEditReceipt(t *testing.T) {
	tr := &fakeTransport{}
	c, err := Bind(tr, 42, 43)
	if err != nil {
		t.Fatal(err)
	}
	tr.mutate = func(r map[string]any) { r["outcome"] = "applied" }
	if c.Status() == nil || !tr.closed || tr.calls != 2 {
		t.Fatal("status accepted a receipt for a different operation")
	}
	if c.Edit("新", "", false) == nil || tr.calls != 2 {
		t.Fatal("invalid status receipt left editing enabled")
	}
}

func TestStatusAndEditSerializeOneSequence(t *testing.T) {
	tr := &fakeTransport{}
	c, err := Bind(tr, 42, 43)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 20)
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(edit bool) {
			defer wg.Done()
			if edit {
				errs <- c.Edit("新", "", false)
			} else {
				errs <- c.Status()
			}
		}(i%2 == 0)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(tr.requests) != 21 {
		t.Fatal("missing request")
	}
	for i, q := range tr.requests {
		if q["sequence"] != float64(i+1) {
			t.Fatal("concurrent status broke edit sequence")
		}
	}
}

// The same recovery rule applies to confirmed text and explicit TSF controls.
func TestEditPreDispatchRejectionIsSettledButUnknownIsNot(t *testing.T) {
	for _, action := range []struct{ text, key string }{{"你", ""}, {"", "Tab"}, {"", "PairRound"}} {
		for _, tc := range []struct {
			name, outcome, reason string
			ok, settled           bool
		}{
			{"before dispatch", "failed", "focus-changed", false, true},
			{"stale generation", "failed", "stale-generation", false, true},
			{"callback failure", "failed", "", false, false},
			{"unknown", "unknown", "focus-changed", false, false},
			{"invalid reason", "failed", "arbitrary", false, false},
			{"contradictory", "failed", "focus-changed", true, false},
		} {
			t.Run(action.text+action.key+"/"+tc.name, func(t *testing.T) {
				tr := &fakeTransport{}
				c, err := Bind(tr, 42, 43)
				if err != nil {
					t.Fatal(err)
				}
				tr.mutate = func(r map[string]any) { r["outcome"] = tc.outcome; r["reason"] = tc.reason; r["ok"] = tc.ok }
				err = c.Edit(action.text, action.key, false)
				var known *ActionSettledError
				if err == nil || errors.As(err, &known) != tc.settled || !tr.closed {
					t.Fatalf("wrong action result: %v", err)
				}
				if known != nil && (!known.EditRejected || known.Delivered) {
					t.Fatal("rejected edit reported delivered")
				}
				n := tr.calls
				if c.Edit(action.text, action.key, false) == nil || tr.calls != n {
					t.Fatal("old session replayed")
				}
			})
		}
	}
}

// One contract for every host command and representative text/edit actions.
// No transport error after WriteFile, partial dispatch or unknown reply is
// promoted to a known rejection. Only local pre-dispatch proof is accepted.
func TestWholeBoardPreDispatchProof(t *testing.T) {
	keys := []string{"ArrowLeft", "ArrowRight", "LineUp", "LineDown", "LineStart", "LineEnd", "PageUp", "PageDown", "Backspace", "Delete", "CtrlA", "CtrlC", "CtrlX", "CtrlV", "CtrlZ", "CtrlY", "CtrlS", "ShiftLeft", "ShiftRight", "ShiftUp", "ShiftDown"}
	type action struct {
		name string
		run  func(*Client) error
		edit bool
	}
	var actions []action
	for _, key := range keys {
		k := key
		actions = append(actions, action{k, func(c *Client) error { return c.Key(k) }, false})
	}
	actions = append(actions, action{"text", func(c *Client) error { return c.Edit("字", "", false) }, true}, action{"Tab", func(c *Client) error { return c.Edit("", "Tab", false) }, true}, action{"pair", func(c *Client) error { return c.Edit("", "PairRound", false) }, true})
	for _, a := range actions {
		t.Run(a.name, func(t *testing.T) {
			for _, kind := range []string{"closed", "before-write", "after-write", "wire-not-sent", "foreign-activation", "unknown"} {
				tr := &fakeTransport{}
				c, err := Bind(tr, 42, 43)
				if err != nil {
					t.Fatal(err)
				}
				before := len(tr.requests)
				switch kind {
				case "closed":
					_ = c.Close()
					before = len(tr.requests)
				case "before-write":
					tr.beforeWriteErr = true
				case "after-write":
					tr.writeErr = true
				case "wire-not-sent", "foreign-activation":
					tr.mutate = func(r map[string]any) {
						r["ok"] = false
						r["outcome"] = "edit-not-sent"
						r["generation"] = uint64(8)
						if kind == "foreign-activation" {
							r["activationId"] = "foreign"
						}
					}
				case "unknown":
					tr.mutate = func(r map[string]any) { r["ok"] = false; r["outcome"] = "unknown" }
				}
				err = a.run(c)
				var known *ActionSettledError
				expected := kind == "closed" || kind == "before-write" || (kind == "wire-not-sent" && a.edit)
				if err == nil || errors.As(err, &known) != expected || !tr.closed {
					t.Fatalf("%s: %v expectedKnown=%t", kind, err, expected)
				}
				if known != nil && known.Delivered {
					t.Fatal("non-dispatch reported delivered")
				}
				if (kind == "closed" || kind == "before-write") && len(tr.requests) != before {
					t.Fatal("proven pre-write sent request")
				}
				n := tr.calls
				if a.run(c) == nil || tr.calls != n {
					t.Fatal("terminal session replayed")
				}
			}
		})
	}
}
