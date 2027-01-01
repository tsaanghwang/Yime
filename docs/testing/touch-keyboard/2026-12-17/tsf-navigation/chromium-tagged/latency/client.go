//go:build windows && amd64

// Standalone test frontend. Only the private build overlay can connect.
package main

import (
	"bufio"
	"fmt"
	"github.com/tsaanghwang/Yime/go-backend/internal/installed18uidentity"
	"github.com/tsaanghwang/Yime/go-backend/internal/tsffrontend"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var u = syscall.NewLazyDLL("user32.dll")
var k = syscall.NewLazyDLL("kernel32.dll")
var qpc = k.NewProc("QueryPerformanceCounter")
var send = u.NewProc("SendInput")
var fore = u.NewProc("GetForegroundWindow")
var owner = u.NewProc("GetWindowThreadProcessId")
var guiInfo = u.NewProc("GetGUIThreadInfo")
var state = u.NewProc("GetAsyncKeyState")
var root = u.NewProc("GetAncestor")
var image = k.NewProc("QueryFullProcessImageNameW")

type ui struct {
	size, flags                               uint32
	active, focus, capture, menu, move, caret uintptr
	rect                                      [4]int32
}
type event struct {
	kind, pad          uint32
	key, scan          uint16
	flags, stamp, pad2 uint32
	tag, tail          uintptr
}

func tick() int64 {
	var v int64
	ok, _, _ := qpc.Call(uintptr(unsafe.Pointer(&v)))
	if ok == 0 {
		panic("timer")
	}
	return v
}
func main() {
	runtime.LockOSThread()
	if installed18uidentity.FrontendPrefix != "YimeLab.StatusTiming.20261218." || unsafe.Sizeof(event{}) != 40 {
		return
	}
	reader := bufio.NewReader(os.Stdin)
	var pid, tid uint32
	var top, focus uintptr
	if n, _ := fmt.Fscan(reader, &pid, &tid, &top, &focus); n != 4 || pid == 0 || tid == 0 || top == 0 || focus == 0 {
		return
	}
	h, err := syscall.OpenProcess(0x1000, false, pid)
	if err != nil {
		return
	}
	defer syscall.CloseHandle(h)
	var buf [1024]uint16
	length := uint32(len(buf))
	ok, _, _ := image.Call(uintptr(h), 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&length)))
	self, err := os.Executable()
	if ok == 0 || err != nil || !strings.EqualFold(syscall.UTF16ToString(buf[:]), filepath.Join(filepath.Dir(filepath.Dir(self)), "43.8.13", "electron.exe")) {
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "--auth-check" {
		c, e := tsffrontend.Dial(pid, tid, uint64(top), uint64(focus))
		if e == nil {
			c.Close()
		}
		fmt.Println("check", e)
		return
	}
	valid := func() bool {
		var g ui
		g.size = uint32(unsafe.Sizeof(g))
		if r, _, _ := guiInfo.Call(0, uintptr(unsafe.Pointer(&g))); r == 0 || g.focus != focus || g.active != top || g.capture != 0 || g.menu != 0 || g.move != 0 {
			return false
		}
		var actual uint32
		t, _, _ := owner.Call(focus, uintptr(unsafe.Pointer(&actual)))
		if uint32(t) != tid || actual != pid {
			return false
		}
		if v, _, _ := root.Call(focus, 2); v != top {
			return false
		}
		for _, vk := range []uintptr{16, 17, 18, 91, 92, 37, 39, 1, 2} {
			if z, _, _ := state.Call(vk); z&0x8000 != 0 {
				return false
			}
		}
		a, _, _ := fore.Call()
		return a == top
	}
	if !valid() {
		fmt.Println("stop focus")
		return
	}
	if send.Find() != nil {
		return
	}
	started := tick()
	c, err := tsffrontend.Dial(pid, tid, uint64(top), uint64(focus))
	if err != nil {
		fmt.Println("stop bind", err)
		return
	}
	defer c.Close()
	fmt.Println("bound", started, tick())
	for i := 1; i <= 120; i++ {
		var ordinal int
		var tag uintptr
		if n, _ := fmt.Fscan(reader, &ordinal, &tag); n != 2 || ordinal != i || tag == 0 || tag > 0x7fffffff || !valid() {
			return
		}
		vk := uint16(37)
		if i%2 == 0 {
			vk = 39
		}
		batch := [2]event{{kind: 1, key: vk, flags: 1, tag: tag}, {kind: 1, key: vk, flags: 3, tag: tag}}
		t0 := tick()
		reply := make(chan error, 1)
		go func() { reply <- c.StatusForAction(uint64(i)) }()
		select {
		case e := <-reply:
			if e != nil {
				fmt.Println("stop status", e)
				return
			}
		case <-time.After(time.Second):
			fmt.Println("stop timeout")
			return
		}
		t1 := tick()
		if !valid() {
			fmt.Println("stop lost focus")
			return
		}
		t2 := tick()
		n, _, _ := send.Call(2, uintptr(unsafe.Pointer(&batch[0])), unsafe.Sizeof(event{}))
		t3 := tick()
		if n != 2 {
			fmt.Println("stop incomplete")
			return
		}
		fmt.Println("sent", i, t0, t1, t2, t3)
	}
}
