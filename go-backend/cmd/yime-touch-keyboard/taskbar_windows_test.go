//go:build windows && (amd64 || arm64)

package main

import (
	"os"
	"runtime"
	"testing"
	"time"
	"unsafe"

	tk "github.com/tsaanghwang/Yime/go-backend/internal/touchkeyboard"
)

func TestTaskbarMinimizeRestoreAndCancellation(t *testing.T) {
	instance, _, _ := k32.NewProc("GetModuleHandleW").Call(0)
	c := wc{Proc: callback, Instance: instance, Name: str("YimeTaskbarRegression")}
	c.Size = uint32(unsafe.Sizeof(c))
	U("RegisterClassExW").Call(uintptr(unsafe.Pointer(&c)))
	for _, route := range []string{"toolbar", "hotkey", "system-menu", "native-cn"} {
		t.Run(route, func(t *testing.T) {
			// Each subtest runs in its own goroutine. Keep window creation and
			// synchronous messages on that goroutine's same native thread.
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			var a *ui
			if route == "native-cn" {
				a = nativeCNFixture(t)
			} else {
				a = previewUI(t)
			}
			if os.Getenv("YIME_TEST_LIVE_AUDIO") == "1" {
				a.o.KeySound = "click"
				if !a.ensureKeySound() {
					t.Fatal("audio stream not started")
				}
				// Let the real driver open and queue silent buffers before stopping.
				time.Sleep(300 * time.Millisecond)
			}
			width, height := 600, 350
			if route == "native-cn" {
				width, height, _ = a.windowGeometry(a.ppm)
			}
			h, _, err := U("CreateWindowExW").Call(keyboardWindowExStyle, ptr(c.Name), ptr(str("Disposable taskbar regression")), keyboardWindowStyle, 50, 50, uintptr(width), uintptr(height), 0, 0, instance, 0)
			if h == 0 {
				t.Fatal(err)
			}
			previous := active
			a.h, active = h, a
			defer func() {
				// Detach before WM_DESTROY can post the application's quit message.
				active = previous
				if ok, _, err := U("DestroyWindow").Call(h); ok == 0 {
					t.Errorf("destroy taskbar fixture on its owning thread: %v", err)
				}
				var m message
				// Remove a leaked WM_QUIT so a failing regression cannot poison later tests.
				if quit, _, _ := U("PeekMessageW").Call(uintptr(unsafe.Pointer(&m)), 0, 0x0012, 0x0012, 1); quit != 0 {
					t.Error("taskbar fixture teardown posted WM_QUIT")
				}
			}()
			U("ShowWindow").Call(h, 4)
			index := int32(-20) // GWL_EXSTYLE
			style, _, _ := U("GetWindowLongPtrW").Call(h, uintptr(index))
			if style&0x00040000 == 0 || style&0x80 != 0 || style&0x08000000 == 0 {
				t.Fatalf("missing taskbar/noactivate style or still a tool window: %x", style)
			}
			a.preview.editor.insert("confirmed")
			previewAction(t, a.preview, "input", "a", "")
			if a.preview.snapshot.State.RawInput == "" {
				t.Fatal("fixture has no composition")
			}
			if route == "hotkey" { // A paused composition must also be cancelled.
				previewAction(t, a.preview, "toggle-language", "", "")
			}
			a.s.Shift, a.navSelecting = true, true
			a.previewTouches = map[uint32]*previewGesture{99: {action: "candidate"}}
			switch route {
			case "native-cn":
				candidate := a.nativeCandidateBox(0, len(a.preview.snapshot.State.Candidates))
				x, y := (candidate.L+candidate.R)/2, (candidate.T+candidate.B)/2
				a.down(99, x, y)
				if g := a.nativeCN.contacts[99]; g == nil || g.candidate != 0 {
					t.Fatal("fixture did not capture a candidate")
				}
				x, y = nativePoint(t, a, "CN.CTL.hideToTray")
				l := uintptr(uint16(x)) | uintptr(uint16(y))<<16
				U("SendMessageW").Call(h, 0x0201, 1, l) // WM_LBUTTONDOWN
				U("SendMessageW").Call(h, 0x0202, 0, l) // WM_LBUTTONUP
			case "toolbar":
				a.toolbar(300, 40)
			case "hotkey":
				windowProc(h, 0x0312, 0, 0)
			case "system-menu":
				U("SendMessageW").Call(h, 0x0112, 0xf020, 0)
			}
			iconic, _, _ := U("IsIconic").Call(h)
			visible, _, _ := U("IsWindowVisible").Call(h)
			if iconic == 0 || visible == 0 {
				t.Fatal("window disappeared instead of minimizing")
			}
			if a.preview.snapshot.State.RawInput != "" || a.s.Held("Shift") || a.navSelecting || len(a.previewTouches) != 0 || string(a.preview.editor.text) != "confirmed" {
				t.Fatal("minimize retained unconfirmed state or changed confirmed text")
			}
			if route == "hotkey" {
				windowProc(h, 0x0312, 0, 0)
			} else {
				U("SendMessageW").Call(h, 0x0112, 0xf120, 0) // Same restore command as the taskbar.
			}
			iconic, _, _ = U("IsIconic").Call(h)
			if iconic != 0 {
				t.Fatal("restore did not restore the same window")
			}
			if route == "native-cn" {
				if a.autoMinimized || len(a.nativeCN.contacts) != 0 {
					t.Fatal("restore retained minimized state or a stale contact")
				}
				a.up(99, 0, 0)
				if string(a.preview.editor.text) != "confirmed" {
					t.Fatal("stale candidate release changed confirmed text")
				}
				nativeTap(t, a, "CN.SOUND.M06")
				if a.preview.snapshot.State.RawInput == "" {
					t.Fatal("fresh native input did not work after restore")
				}
				a.preview.fault = true
				nativeTap(t, a, "CN.CTL.hideToTray")
				if iconic, _, _ := U("IsIconic").Call(h); iconic == 0 {
					t.Fatal("preview engine fault blocked window minimization")
				}
				U("SendMessageW").Call(h, 0x0112, 0xf120, 0)
			}
			if os.Getenv("YIME_TEST_LIVE_AUDIO") == "1" {
				// Restore may precede driver cleanup; a later accepted key retries.
				deadline := time.Now().Add(3 * time.Second)
				for !a.ensureKeySound() && time.Now().Before(deadline) {
					time.Sleep(10 * time.Millisecond)
				}
				if a.soundStream == nil {
					t.Fatal("real audio did not recover after restore")
				}
				time.Sleep(100 * time.Millisecond)
				if !a.soundStream.play() {
					t.Fatal("restored real stream rejected click")
				}
				a.stopKeySound()
				select {
				case <-a.soundRetiring:
				case <-time.After(3 * time.Second):
					t.Fatal("real audio cleanup did not finish")
				}
			}
		})
	}
}

func TestMinimizeInvalidatesHostTicket(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	a, _, calls := navigationHostFixture(t)
	ticket := a.host.ticket()
	a.suspendForMinimize()
	if a.host.valid(ticket) || !a.preview.fault || calls() != 0 {
		t.Fatal("minimize kept the old target bound or sent input")
	}
	if err := a.host.deliver(ticket, "late-confirm", tk.Output{Text: "must-not-send"}); err == nil || calls() != 0 {
		t.Fatal("late commit survived minimization")
	}
}
