package tsffrontend

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestTraceKeepsFirstIncidentWithoutPayloadOrReplay(t *testing.T) {
	for _, failure := range []string{"transport-error", "invalid-reply", "identity-changed", "unconfirmed"} {
		t.Run(failure, func(t *testing.T) {
			log := NewTrace()
			tr := &fakeTransport{}
			c, err := BindWithTrace(tr, 42, 43, log)
			if err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 220; i++ {
				if err := c.Status(); err != nil {
					t.Fatal(err)
				}
			}
			tr.writeErr = failure == "transport-error"
			tr.mutate = func(r map[string]any) {
				switch failure {
				case "invalid-reply":
					r["sequence"] = 900
				case "identity-changed":
					r["activationId"] = "secret-activation"
					r["generation"] = 8
				case "unconfirmed":
					r["reason"] = "secret-reason"
				}
			}
			if c.EditForAction("secret-text", "", false, 17) == nil || !tr.closed {
				t.Fatal("unconfirmed insert accepted")
			}
			if c.Status() == nil || tr.calls != 222 {
				t.Fatal("closed client reused")
			}
			if log.UI("secret-stage", 0, 0, 0, 0, false, false) != 0 {
				t.Fatal("untrusted label")
			}
			for i := 0; i < 500; i++ {
				log.UI("paused", 0, 0, 0, 0, true, true)
			}
			s := log.Snapshot()
			if len(s.Recent) != 256 || len(s.Incident) != 160 || s.Recent[255].Index != s.Total {
				t.Fatal("capture bounds")
			}
			a, b := s.Incident[62], s.Incident[63]
			if a.Stage != "exchange" || a.Sequence != 222 || b.Sequence != a.Sequence || b.Stage != failure || b.Operation != "insert" || b.Session != 1 || b.Action != 17 || b.Generation != 7 {
				t.Fatal(a, b)
			}
			if failure == "identity-changed" && (!b.ActivationChanged || b.ReplyGeneration != 8) {
				t.Fatal(b)
			}
			raw, _ := json.Marshal(s)
			if bytes.Contains(raw, []byte("secret")) || bytes.Contains(raw, []byte("activation-1")) {
				t.Fatal("payload or identity leaked")
			}
			if len(tr.requests[1]) != 5 {
				t.Fatal("diagnostics changed protocol")
			}
		})
	}
}
