//go:build windows && (amd64 || arm64)

package tsffrontend

import "github.com/tsaanghwang/Yime/go-backend/internal/installed18uidentity"

import (
	"bytes"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"unsafe"
)

var kernel = syscall.NewLazyDLL("kernel32.dll")
var eventCreate = kernel.NewProc("CreateEventW")
var overlappedResult = kernel.NewProc("GetOverlappedResult")
var cancelIO = kernel.NewProc("CancelIoEx")
var serverPID = kernel.NewProc("GetNamedPipeServerProcessId")

type pipeTransport struct {
	mu     sync.Mutex
	handle syscall.Handle
	closed bool
}

// ValidateNativeHost refuses emulation and hybrid processes before using the
// architecture-specific installed TIP. A 64-bit process alone is insufficient.
func ValidateNativeHost() error {
	var processMachine, nativeMachine uint16
	current, err := syscall.GetCurrentProcess()
	if err != nil {
		return err
	}
	check := kernel.NewProc("IsWow64Process2")
	if err := check.Find(); err != nil {
		return err
	}
	valid, _, _ := check.Call(uintptr(current), uintptr(unsafe.Pointer(&processMachine)), uintptr(unsafe.Pointer(&nativeMachine)))
	if valid == 0 || !nativeMachineMatches(runtime.GOARCH, processMachine, nativeMachine) {
		return errors.New("requires matching native x64 or ARM64 Windows; no emulation")
	}
	return nil
}

func Dial(pid, thread uint32, window, focus uint64) (*Client, error) {
	return DialWithTrace(pid, thread, window, focus, nil)
}
func DialWithTrace(pid, thread uint32, window, focus uint64, trace *Trace) (*Client, error) {
	if err := ValidateNativeHost(); err != nil {
		return nil, err
	}
	if pid == 0 || thread == 0 {
		return nil, errors.New("missing target process/thread")
	}
	name, _ := syscall.UTF16PtrFromString(fmt.Sprintf(`\\.\pipe\`+installed18uidentity.FrontendPrefix+"%d.%d", pid, thread))
	h, err := syscall.CreateFile(name, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_OVERLAPPED|0x00100000|0x00010000, 0)
	if err != nil {
		code := "endpoint-open-failed"
		switch err {
		case syscall.ERROR_FILE_NOT_FOUND:
			code = "endpoint-not-found"
		case syscall.ERROR_ACCESS_DENIED:
			code = "endpoint-access-denied"
		case syscall.Errno(231):
			code = "endpoint-busy"
		}
		return nil, fmt.Errorf("%s (PID=%d TID=%d): %w", code, pid, thread, err)
	}
	var actual uint32
	ok, _, _ := serverPID.Call(uintptr(h), uintptr(unsafe.Pointer(&actual)))
	if ok == 0 || actual != pid {
		syscall.CloseHandle(h)
		return nil, errors.New("TSF server process mismatch")
	}
	return BindWithTrace(&pipeTransport{handle: h}, window, focus, trace)
}
func (p *pipeTransport) transfer(buffer []byte, write bool) (uint32, error) {
	event, _, err := eventCreate.Call(0, 1, 0, 0)
	if event == 0 {
		if write {
			return 0, &requestNotWrittenError{reason: "TSF write event not created"}
		}
		return 0, err
	}
	defer syscall.CloseHandle(syscall.Handle(event))
	operation := syscall.Overlapped{HEvent: syscall.Handle(event)}
	var n uint32
	if write {
		err = syscall.WriteFile(p.handle, buffer, &n, &operation)
	} else {
		err = syscall.ReadFile(p.handle, buffer, &n, &operation)
	}
	if err != nil && err != syscall.ERROR_IO_PENDING {
		return 0, err
	}
	if err == syscall.ERROR_IO_PENDING {
		status, e := syscall.WaitForSingleObject(operation.HEvent, 5000)
		if e != nil || status != syscall.WAIT_OBJECT_0 {
			cancelIO.Call(uintptr(p.handle), uintptr(unsafe.Pointer(&operation)))
			overlappedResult.Call(uintptr(p.handle), uintptr(unsafe.Pointer(&operation)), uintptr(unsafe.Pointer(&n)), 1)
			return 0, errors.New("TSF pipe timeout; outcome unknown")
		}
		ok, _, e := overlappedResult.Call(uintptr(p.handle), uintptr(unsafe.Pointer(&operation)), uintptr(unsafe.Pointer(&n)), 0)
		if ok == 0 {
			return 0, e
		}
	}
	return n, nil
}
func (p *pipeTransport) Exchange(request []byte) ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil, &requestNotWrittenError{reason: "TSF pipe closed before write"}
	}
	n, err := p.transfer(request, true)
	if err != nil {
		return nil, err
	}
	if int(n) != len(request) {
		return nil, errors.New("partial TSF request; no replay")
	}
	var response []byte
	for len(response) < 4096 {
		buffer := make([]byte, 4096-len(response))
		n, err = p.transfer(buffer, false)
		if err != nil {
			return nil, err
		}
		if n == 0 {
			return nil, errors.New("TSF disconnected")
		}
		response = append(response, buffer[:n]...)
		if i := bytes.IndexByte(response, '\n'); i >= 0 {
			if i != len(response)-1 {
				return nil, errors.New("extra TSF output")
			}
			return response[:i], nil
		}
	}
	return nil, errors.New("TSF response frame limit")
}
func (p *pipeTransport) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil
	}
	p.closed = true
	return syscall.CloseHandle(p.handle)
}

// ServerExit is a wait-only reference to the original pipe server. It never
// crosses a restart and is never reconstructed from an on-disk PID.
type ServerExit struct{ handle syscall.Handle }

func (s *ServerExit) Exited() bool {
	if s == nil || s.handle == 0 {
		return false
	}
	state, err := syscall.WaitForSingleObject(s.handle, 0)
	return err == nil && state == syscall.WAIT_OBJECT_0
}

func (s *ServerExit) Close() {
	if s != nil && s.handle != 0 {
		syscall.CloseHandle(s.handle)
		s.handle = 0
	}
}

func (p *pipeTransport) pinServer(pid uint32) *ServerExit {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || pid == 0 {
		return nil
	}
	h, err := syscall.OpenProcess(syscall.SYNCHRONIZE, false, pid)
	if err != nil {
		return nil
	}
	var actual uint32
	ok, _, _ := serverPID.Call(uintptr(p.handle), uintptr(unsafe.Pointer(&actual)))
	state, waitErr := syscall.WaitForSingleObject(h, 0)
	if ok == 0 || actual != pid || waitErr != nil || state != syscall.WAIT_TIMEOUT {
		syscall.CloseHandle(h)
		return nil
	}
	return &ServerExit{handle: h}
}

// Pin before the authenticated round trip. Only a live server on this
// same pipe can issue the fresh reservation. Missing rights mean ACK only.
func (c *Client) ReserveWithExitWatch(pid uint32) (string, *ServerExit, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var watch *ServerExit
	if p, ok := c.transport.(*pipeTransport); ok && !c.closed {
		watch = p.pinServer(pid)
	}
	id, err := c.reserveLocked()
	if watch != nil {
		state, waitErr := syscall.WaitForSingleObject(watch.handle, 0)
		if err != nil || waitErr != nil || state != syscall.WAIT_TIMEOUT {
			watch.Close()
			watch = nil
		}
	}
	return id, watch, err
}
