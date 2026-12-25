package tsffrontend

import "testing"

func TestRecoveryOneMutationAndExactProof(t *testing.T) {
	const id = "abcdef0123456789abcdef0123456789"
	for _, mode := range []string{"ok", "old-window-proof", "unknown", "wrong", "stale", "retry", "bad-generation", "lost"} {
		tr := &fakeTransport{}
		c, err := Bind(tr, 17, 18)
		if err != nil || c.ArmRecovery("") == nil || c.ArmRecovery(id) != nil || c.ArmRecovery(id) == nil {
			t.Fatal("ticket validation")
		}
		if c.Status() != nil || c.Key("CtrlV") != nil || c.Edit("字", "", false) != nil {
			t.Fatal("ordinary mutation")
		}
		if tr.requests[1]["recoveryId"] != nil || tr.requests[2]["recoveryId"] != id || tr.requests[3]["recoveryId"] != nil {
			t.Fatal("not single use")
		}
		tr.mutate = func(r map[string]any) {
			r["outcome"] = "final-v2-" + id
			switch mode {
			case "old-window-proof":
				r["outcome"] = "terminal-" + id
			case "unknown":
				r["outcome"] = "unverified"
			case "wrong":
				r["outcome"] = "final-v2-00112233445566778899aabbccddeeff"
			case "stale":
				r["activationId"] = "stale-session"
			case "retry":
				r["retryAllowed"] = true
			case "bad-generation":
				r["generation"] = 12
			}
		}
		tr.writeErr = mode == "lost"
		if (c.VerifyTerminal(id) == nil) != (mode == "ok") || tr.calls != 5 {
			t.Fatal(mode)
		}
		if mode != "lost" && (len(tr.requests[4]) != 5 || tr.requests[4]["operation"] != "terminal") {
			t.Fatal("query disclosed ticket or replayed")
		}
	}
}
