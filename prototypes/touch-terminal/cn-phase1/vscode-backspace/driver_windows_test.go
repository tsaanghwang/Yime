//go:build windows && amd64 && yime_cn55_acceptance

package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	tk "github.com/tsaanghwang/Yime/go-backend/internal/touchkeyboard"
	"github.com/tsaanghwang/Yime/go-backend/internal/tsffrontend"
)

// Included only through a test overlay. The parent drives a disposable host.
// This transport never opens a pipe to a registered input method.
type scratchTransport struct{ input *bufio.Scanner }

func (p *scratchTransport) Close() error { return nil }
func (p *scratchTransport) Exchange(data []byte) ([]byte, error) {
	var r struct {
		Sequence             uint64
		Operation, Key, Text string
		Extend               bool
	}
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, err
	}
	response := tsffrontend.Reply{Version: 2, Sequence: r.Sequence, ActivationID: "scratch", Generation: 1, OK: true}
	switch r.Operation {
	case "bind":
		response.Outcome = "bound"
	case "status":
		response.Outcome = "ready"
	case "edit":
		kind := "Backspace"
		if r.Key == "" && r.Text == "新" {
			kind = "Insert"
		} else if r.Key != "Backspace" || r.Text != "" {
			return nil, fmt.Errorf("unexpected edit")
		}
		if r.Extend {
			return nil, fmt.Errorf("unexpected modifier")
		}
		if kind == "Insert" {
			fmt.Printf("CN55 Insert %d %s\n", r.Sequence, r.Text)
		} else {
			fmt.Printf("CN55 Backspace %d\n", r.Sequence)
		}
		if !p.input.Scan() || p.input.Text() != fmt.Sprintf("observed %d", r.Sequence) {
			return nil, fmt.Errorf("unconfirmed")
		}
		response.Outcome = "applied"
	default:
		return nil, fmt.Errorf("unknown operation")
	}
	return json.Marshal(response)
}
func TestCN55ScratchBackspace(t *testing.T) {
	if os.Getenv("YIME_CN55_SCRATCH") != "1" {
		t.Skip("isolated host only")
	}
	pipe := &scratchTransport{bufio.NewScanner(os.Stdin)}
	trace := tsffrontend.NewTrace()
	a, _ := autoUIFixture(t, func(hostTarget) (frontendSession, error) { return tsffrontend.BindWithTrace(pipe, 11, 12, trace) })
	n := nativeCNFixture(t)
	a.o.NativeCN = true
	a.nativeCN, a.s = n.nativeCN, n.s
	a.edits.trace = trace
	settleAutoUI(t, a, time.Now(), func() bool { return a.tsf != nil })
	var back nativeCNAction
	for _, k := range a.nativeCN.spec.Keys {
		if k.ID == "CN.CTL.backspace" {
			back = k.Action
		}
	}
	if back.Kind != "command" || back.Value != "backspace" {
		t.Fatal("missing CN55 Backspace")
	}
	for i := 0; i < 10; i++ {
		fmt.Println("CN55 ready")
		if !pipe.input.Scan() {
			t.Fatal("incomplete case")
		}
		if pipe.input.Text() == "done" {
			data, err := json.Marshal(trace.Snapshot())
			if err != nil {
				t.Fatal(err)
			}
			fmt.Printf("CN55 trace %s\n", data)
			return
		}
		insert := pipe.input.Text() == "insert"
		if (!insert && pipe.input.Text() != "delete") || a.preview.fault || a.host.blocked || a.preview.snapshot.State.RawInput != "" {
			t.Fatal("not ready")
		}
		ticket, generation := a.host.ticket(), a.cancelGeneration
		stage := "release-backspace"
		if insert {
			stage = "release"
		}
		a.edits.action = a.traceUI(stage)
		if !a.validateAutoFocus(ticket, generation) {
			t.Fatal("lost target")
		}
		a.hostSink(ticket, generation)
		var err error
		if insert {
			// A fixed, already-confirmed text payload. No candidate or device emulation.
			err = a.preview.emitEdit(tk.Output{Text: "新"})
		} else {
			err = a.nativeAction(back, a.preview.stamp())
		}
		a.traceUI("end")
		a.edits.action = 0
		if err != nil || a.host.blocked || a.preview.fault {
			t.Fatal("stopped without replay")
		}
	}
	t.Fatal("bounded case exceeded")
}
