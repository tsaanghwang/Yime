//go:build windows && (amd64 || arm64)

package main

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/tsaanghwang/Yime/go-backend/internal/installed18uidentity"
	"github.com/tsaanghwang/Yime/go-backend/internal/tsffrontend"
)

type editObserver struct {
	baseTickMs uint64
	trace      *tsffrontend.Trace
	action     uint64 // UI thread only. A worker receives a copy, never this pointer.
}

func (a *ui) startEditTrace() {
	if installed18uidentity.Acceptance && a.o.NativeCN && a.o.InstalledTSF && os.Getenv("YIME_CN55_FRONTEND_TRACE") == "1" {
		tick, _, _ := k32.NewProc("GetTickCount64").Call()
		a.edits.baseTickMs = uint64(tick)
		a.edits.trace = tsffrontend.NewTrace()
	}
}

func (a *ui) traceUI(stage string) uint64 {
	if a.edits.trace == nil || a.host == nil || a.follow == nil {
		return 0
	}
	var session uint64
	if c, ok := a.tsf.(*tsffrontend.Client); ok {
		session = c.TraceSession()
	}
	return a.edits.trace.UI(stage, session, a.edits.action, a.host.epoch, a.follow.generation, a.host.blocked, a.preview.fault)
}

func (a *ui) sendEdit(text, key string, extend bool) error {
	if c, ok := a.tsf.(*tsffrontend.Client); ok && a.edits.trace != nil {
		return c.EditForAction(text, key, extend, a.edits.action)
	}
	return a.tsf.Edit(text, key, extend)
}

func (a *ui) sendKey(key string) error {
	if h := a.sendingHold; h != nil {
		return a.sendHeldKey(h, key, false)
	}
	if c, ok := a.tsf.(*tsffrontend.Client); ok && a.edits.trace != nil {
		return c.KeyForAction(key, a.edits.action)
	}
	return a.tsf.Key(key)
}

func actionStatus(client frontendSession, action uint64) error {
	if c, ok := client.(*tsffrontend.Client); ok && action != 0 {
		return c.StatusForAction(action)
	}
	return client.Status()
}

// No filesystem I/O on the gesture or transport paths. Only write on a
// normal return, never to a path supplied through the environment switch.
func (a *ui) saveEditTrace() {
	if a.edits.trace == nil {
		return
	}
	root, err := os.UserCacheDir()
	if err != nil {
		return
	}
	dir := filepath.Join(root, installed18uidentity.DiagnosticsDirectory, "Diagnostics")
	if os.MkdirAll(dir, 0700) != nil {
		return
	}
	f, err := os.CreateTemp(dir, "cn55-edit-*.json")
	if err != nil {
		return
	}
	defer f.Close()
	_ = json.NewEncoder(f).Encode(struct {
		BaseTickMs uint64
		tsffrontend.TraceSnapshot
	}{a.edits.baseTickMs, a.edits.trace.Snapshot()})
}
