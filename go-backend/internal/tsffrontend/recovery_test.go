package tsffrontend

import (
	"errors"
	"testing"
)

const ticket32 = "abcdef0123456789abcdef0123456789"

func reserveTest(t *testing.T) (*Client, *fakeTransport) {
	t.Helper()
	tr := &fakeTransport{}
	c, err := Bind(tr, 17, 18)
	if err != nil {
		t.Fatal(err)
	}
	tr.mutate = func(r map[string]any) { r["outcome"] = "reserved32-" + ticket32 }
	if id, e := c.Reserve(); e != nil || id != ticket32 {
		t.Fatal(id, e)
	}
	if _, e := c.Reserve(); e == nil || tr.calls != 2 {
		t.Fatal("double reservation")
	}
	tr.mutate = nil
	if c.Status() != nil || tr.requests[2]["recoveryId"] != nil {
		t.Fatal("status consumed ticket")
	}
	return c, tr
}

func TestRecoveryOneMutationAndExactProof(t *testing.T) {
	for _, mode := range []string{"done32-", "none32-", "busy32-", "unknown", "final-v2-", "terminal-", "wrong", "stale", "retry", "bad-generation", "lost", "delivered", "applied"} {
		t.Run(mode, func(t *testing.T) {
			c, tr := reserveTest(t)
			tr.mutate = func(r map[string]any) { r["outcome"] = "done32-" + ticket32 }
			if e := c.EditReserved(ticket32, "字", "", false, 0); e != nil {
				t.Fatal(e)
			}
			if tr.requests[3]["operation"] != "edit32" || tr.requests[3]["recoveryId"] != ticket32 || c.EditReserved(ticket32, "字", "", false, 0) == nil || tr.calls != 4 {
				t.Fatal("repeat")
			}
			tr.mutate = func(r map[string]any) {
				r["outcome"] = "done32-" + ticket32
				switch mode {
				case "wrong":
					r["outcome"] = "done32-00112233445566778899aabbccddeeff"
				case "stale":
					r["activationId"] = "retired"
				case "bad-generation":
					r["generation"] = 12
				case "retry":
					r["retryAllowed"] = true
				case "unknown", "delivered", "applied":
					r["outcome"] = mode
				default:
					r["outcome"] = mode + ticket32
				}
			}
			tr.writeErr = mode == "lost"
			err := c.VerifyTerminal(ticket32)
			if (err == nil) != (mode == "done32-" || mode == "none32-") || errors.Is(err, ErrInTransit) != (mode == "busy32-") || tr.calls != 5 {
				t.Fatal(mode, err)
			}
			if !tr.writeErr && (len(tr.requests[4]) != 5 || tr.requests[4]["operation"] != "proof32") {
				t.Fatal("query disclosed ticket or replayed")
			}
		})
	}
}

func TestProtectedReplyLostOrUntrustedNeverRetries(t *testing.T) {
	for _, outcome := range []string{"lost", "none32-" + ticket32, "applied", "delivered", "edit-not-sent", "final-v2-" + ticket32, "done32-00112233445566778899aabbccddeeff", "busy32-" + ticket32} {
		c, tr := reserveTest(t)
		tr.mutate = func(r map[string]any) { r["outcome"] = outcome }
		tr.writeErr = outcome == "lost"
		err := c.EditReserved(ticket32, "字", "", false, 0)
		if err == nil || (err == ErrNotExecuted) != (outcome == "none32-"+ticket32) || c.EditReserved(ticket32, "字", "", false, 0) == nil || tr.calls != 4 {
			t.Fatal(outcome, err)
		}
	}
	c, tr := reserveTest(t)
	if c.EditReserved(ticket32, "", "CtrlX", false, 0) == nil || tr.calls != 3 {
		t.Fatal("unverifiable host command dispatched")
	}
	c, tr = reserveTest(t)
	tr.mutate = func(r map[string]any) { r["outcome"] = "done32-" + ticket32 }
	if c.EditReserved(ticket32, "字", "", false, 0) != nil {
		t.Fatal("commit")
	}
	tr.mutate = func(r map[string]any) { r["outcome"] = "settled32-" + ticket32 }
	if c.ReleaseTerminal(ticket32) != nil || tr.requests[4]["operation"] != "settle32" || tr.requests[4]["recoveryId"] != ticket32 {
		t.Fatal("settlement")
	}
}

func TestProtectedRangeCapabilities32(t *testing.T) {
	for key, want := range map[string]string{
		"CtrlA": "SelectAll", "CtrlC": "CopyText", "CtrlV": "PasteText", "Backspace": "Backspace", "Delete": "Delete",
		"ArrowLeft": "ArrowLeft", "ArrowRight": "ArrowRight", "LineUp": "LineUp", "LineDown": "LineDown",
		"LineStart": "LineStart", "LineEnd": "LineEnd", "PageUp": "PageUp", "PageDown": "PageDown",
		"ShiftLeft": "ArrowLeft", "ShiftRight": "ArrowRight", "ShiftUp": "LineUp", "ShiftDown": "LineDown",
		"CtrlX": "", "CtrlS": "", "CtrlZ": "", "CtrlY": "", "Unknown": ""} {
		c, tr := reserveTest(t)
		tr.mutate = func(r map[string]any) { r["outcome"] = "done32-" + ticket32 }
		err := c.EditReserved(ticket32, "", key, false, 0)
		if want == "" {
			if err == nil || tr.calls != 3 {
				t.Fatal("unexpected dispatch", key)
			}
			continue
		}
		if err != nil || tr.calls != 4 {
			t.Fatal(key, err)
		}
		req := tr.requests[3]
		if req["operation"] != "edit32" || req["key"] != want || req["text"] != "" || req["extend"] != (len(key) > 5 && key[:5] == "Shift") {
			t.Fatal(key, req)
		}
	}
}

func TestProtectedReleaseAndHold32(t *testing.T) {
	c, tr := reserveTest(t)
	tr.mutate = func(r map[string]any) { r["outcome"] = "none32-" + ticket32 }
	if c.HeldReserved(ticket32, "Backspace", false, 17, 18, 19, 0) != ErrNotExecuted || tr.calls != 4 {
		t.Fatal("held dispatch")
	}
	req := tr.requests[3]
	if req["operation"] != "edit32" || req["hold"] == nil || req["holdStart"] == nil || req["holdWindow"] == nil {
		t.Fatal("hold downgraded")
	}
	tr.mutate = func(r map[string]any) { r["outcome"] = "settled32-11111111111111111111111111111111" }
	if c.ReleaseTerminal(ticket32) == nil {
		t.Fatal("unrelated ACK")
	}
}
