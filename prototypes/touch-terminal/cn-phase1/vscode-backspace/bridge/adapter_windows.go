//go:build windows && amd64 && yime_cn55_acceptance && cn55_vscode_lab

// Only included by the isolated test overlay. Never open the registered TIP.
package main

import (
	"bufio"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/tsaanghwang/Yime/go-backend/internal/tsffrontend"
)

var bridgeOnce atomic.Bool
var bridgeReady bool
var scenarioError error

func editorTrace() *tsffrontend.Trace { return tsffrontend.NewTrace() }

var bridgeStart = time.Now()
var errBridge = errors.New("isolated editor unavailable; no replay")

// The parent starts both processes, gives this child two inherited streams
// and the disposable Code PID/HWND. Never discover another Code instance.
func testTarget(t hostTarget) bool {
	pid, e := strconv.ParseUint(os.Getenv("CN55_PID"), 10, 32)
	hwnd, w := strconv.ParseUint(os.Getenv("CN55_HWND"), 10, 64)
	if e != nil || w != nil || pid == 0 || hwnd == 0 || uint64(t.Process) != pid || uint64(t.Window) != hwnd || currentHostTarget(0) != t {
		return false
	}
	var owner uint32
	thread, _, _ := U("GetWindowThreadProcessId").Call(t.Window, uintptr(unsafe.Pointer(&owner)))
	if owner != t.Process || uint32(thread) != t.Thread {
		return false
	}
	handle, err := syscall.OpenProcess(0x1000, false, t.Process)
	if err != nil {
		return false
	}
	defer syscall.CloseHandle(handle)
	buf := make([]uint16, 32768)
	size := uint32(len(buf))
	ok, _, _ := k32.NewProc("QueryFullProcessImageNameW").Call(uintptr(handle), 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
	want := filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "Microsoft VS Code", "Code.exe")
	return ok != 0 && strings.EqualFold(syscall.UTF16ToString(buf[:size]), want)
}

type editorWire struct {
	target  hostTarget
	reader  *bufio.Reader
	stopped atomic.Bool
}

func (p *editorWire) Close() error { p.stopped.Store(true); return nil }

func (p *editorWire) Exchange(data []byte) ([]byte, error) {
	if p.stopped.Load() || len(data) > 16384 || !testTarget(p.target) {
		return nil, errBridge
	}
	// One outstanding request, serialized by the v2 client. On timeout the
	// channel is retired. A late receipt can never be consumed by a new call.
	reply := make(chan []byte, 1)
	go func() {
		if _, err := fmt.Fprintln(os.Stdout, "CN55", base64.StdEncoding.EncodeToString(data)); err == nil {
			line, err := p.reader.ReadSlice('\n')
			if err == nil && len(line) <= 6144 {
				decoded, err := base64.StdEncoding.Strict().DecodeString(strings.TrimSuffix(string(line), "\n"))
				if err == nil && len(decoded) <= 4096 {
					reply <- decoded
					return
				}
			}
		}
		reply <- nil
	}()
	select {
	case r := <-reply:
		if len(r) > 0 && !p.stopped.Load() && testTarget(p.target) {
			return r, nil
		}
	case <-time.After(3500 * time.Millisecond):
	}
	p.Close()
	return nil, errBridge
}

func dialEditor(t hostTarget, trace *tsffrontend.Trace) (*tsffrontend.Client, error) {
	if !testTarget(t) || !bridgeOnce.CompareAndSwap(false, true) {
		return nil, errBridge
	}
	wire := &editorWire{target: t, reader: bufio.NewReaderSize(os.Stdin, 6144)}
	return tsffrontend.BindWithTrace(wire, uint64(t.Window), uint64(t.Focus), trace)
}

// Window-thread only. Close only this test keyboard, never another app.
func editorTick(a *ui) {
	mode := os.Getenv("CN55_CASE")
	if a.tsf != nil && !bridgeReady {
		bridgeReady = true
		fmt.Println("BOUND")
		if mode == "linked" {
			scenarioError = exerciseEditor(a, mode)
		}
	}
	if (bridgeReady && (mode == "smoke" || mode == "linked" || a.tsf == nil)) || time.Since(bridgeStart) > 90*time.Second {
		U("PostMessageW").Call(a.h, 0x10, 0, 0)
	}
}
