//go:build windows && amd64 && yime_cn55_acceptance && cn55_vscode_lab

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	tk "github.com/tsaanghwang/Yime/go-backend/internal/touchkeyboard"
	"github.com/tsaanghwang/Yime/go-backend/internal/tsffrontend"
)

// Do not let a double click or a missing filter run unrelated package tests.
func TestMain(m *testing.M) {
	if len(os.Args) != 3 || os.Args[1] != "-test.run=^TestCN55LinkedEditor$" ||
		os.Args[2] != "-test.timeout=115s" || os.Getenv("CN55_CASE") == "" || os.Getenv("CN55_PID") == "" || os.Getenv("CN55_HWND") == "" {
		fmt.Fprintln(os.Stderr, "Use the isolated CN55 launcher")
		os.Exit(2)
	}
	os.Exit(m.Run())
}

func TestCN55LinkedEditor(t *testing.T) {
	mode := os.Getenv("CN55_CASE")
	if !testTarget(currentHostTarget(0)) {
		t.Fatal("wrong foreground")
	}
	if mode == "linked" || mode == "smoke" || mode == "ui" {
		root, err := filepath.Abs("../../..")
		if err != nil {
			t.Fatal(err)
		}
		o := options{Root: root, DataDir: os.Getenv("CN55_DATA"), Host: true, NativeCN: true, InstalledTSF: true,
			Zones: "both", KeyView: "english", ScreenMM: 597.73, ObservedMM: 100, WindowSizing: "auto", Theme: "original", KeySound: "off"}
		if !filepath.IsAbs(o.DataDir) {
			t.Fatal("explicit lab dictionaries required")
		}
		if err := run(o); err != nil {
			t.Fatal(err)
		}
		if scenarioError != nil {
			t.Fatal(scenarioError)
		}
		if !bridgeReady {
			t.Fatal("no verified bind")
		}
		return
	}
	a := nativeCNFixture(t)
	a.o.Host = true
	a.o.InstalledTSF = true
	a.edits.trace = tsffrontend.NewTrace()
	a.initHost()
	defer a.stopAutoFocus()
	settleAutoUI(t, a, time.Now(), func() bool { return a.tsf != nil })
	defer reportEditorTrace(a)
	if err := exerciseEditor(a, mode); err != nil {
		t.Fatal(err)
	}
}

func exerciseEditor(a *ui, mode string) error {
	var back nativeCNAction
	for _, k := range a.nativeCN.spec.Keys {
		if k.ID == "CN.CTL.backspace" {
			back = k.Action
		}
	}
	if back.Kind != "command" || back.Value != "backspace" {
		return errors.New("missing native command")
	}
	steps := 1
	if mode == "series" || mode == "lost" {
		steps = 7
	}
	for i := 0; i <= steps; i++ {
		if a.host.blocked || a.preview.fault || a.preview.snapshot.State.RawInput != "" {
			return errors.New("not ready")
		}
		ticket, generation := a.host.ticket(), a.cancelGeneration
		phase := "release-backspace"
		if i == steps {
			phase = "release"
		}
		a.edits.action = a.traceUI(phase)
		if !a.validateAutoFocus(ticket, generation) {
			if (mode == "document" || mode == "selection" || mode == "input") && i == 0 && !a.host.blocked {
				break
			}
			return errors.New("validation failed")
		}
		a.hostSink(ticket, generation)
		var err error
		if i == steps {
			err = a.preview.emitEdit(tk.Output{Text: "新"})
		} else {
			err = a.nativeAction(back, a.preview.stamp())
		}
		a.traceUI("end")
		a.edits.action = 0
		if (mode == "lost" && i == steps-1) || mode == "late" {
			if err == nil || !a.host.blocked {
				return errors.New("unknown outcome did not stop")
			}
			// No new request may leave the delivery gate while latched.
			if a.preview.emitEdit(tk.Output{Text: "新"}) == nil || !a.host.blocked {
				return errors.New("latch cleared")
			}
			break
		}
		if err != nil || a.host.blocked || a.preview.fault {
			return errors.New("mutation stopped")
		}
	}

	return nil
}

func reportEditorTrace(a *ui) {
	snap := a.edits.trace.Snapshot()
	if mode := os.Getenv("CN55_CASE"); mode == "ui" || mode == "smoke" {
		// Retain the first incident even when status polling fills the tail.
		if data, err := json.Marshal(snap); err == nil {
			fmt.Printf("SESSION %s\n", data)
		}
		return
	}
	trace, err := json.Marshal(snap.Recent)
	if err == nil {
		fmt.Printf("TRACE %s\n", trace)
	}
}
