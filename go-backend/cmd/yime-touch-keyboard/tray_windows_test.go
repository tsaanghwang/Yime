//go:build windows && (amd64 || arm64)

package main

import (
	"fmt"
	"os"
	"runtime"
	"testing"
	"time"
	"unsafe"

	"github.com/tsaanghwang/Yime/go-backend/internal/installed18uidentity"
)

func TestTraySecondLaunch(t *testing.T) {
	a, _ := trayFixture(t, false)
	event := fmt.Sprintf("Local\\Yime.Keyboard.Test.%d", os.Getpid())
	first, err := openTrayEvent(event)
	if err != nil || first == nil {
		t.Fatalf("instance event: %v", err)
	}
	defer k32.NewProc("CloseHandle").Call(first.reopen)
	a.tray.reopen = first.reopen
	a.closeKeyboard()
	assertTrayVisibility(t, a, trayUserHidden)
	if second, err := openTrayEvent(event); err != nil || second != nil {
		t.Fatalf("duplicate launch: %v", err)
	}
	a.pollTray(time.Now())
	assertTrayVisibility(t, a, trayVisible)
	a.closeKeyboard()
	a.pollTray(time.Now())
	assertTrayVisibility(t, a, trayUserHidden)
}

func TestTrayPreviewWithoutHost(t *testing.T) {
	a, _ := trayFixture(t, true)
	a.stopAutoFocus()
	a.follow, a.host = nil, nil
	a.o.InstalledTSF = false
	a.o.Preview, a.o.TrayPreview = true, true
	if os.Getenv("YIME_TEST_LIVE_TRAY") == "1" {
		a.tray.notify = shellNotify
		a.tray.registered = false
		a.startTray()
		if !a.tray.registered || !a.tray.version4 {
			t.Fatal("preview icon registration failed")
		}
	}
	a.pollTray(time.Now())
	nativeTap(t, a, "CN.CTL.hideToTray")
	assertTrayVisibility(t, a, trayUserHidden)
	a.trayCallback(0, trayIconID<<16|0x400)
	a.pollTray(time.Now())
	assertTrayVisibility(t, a, trayVisible)
	if a.host != nil || a.follow != nil || a.tsf != nil {
		t.Fatal("local preview activated an external target")
	}
	a.trayCommand(trayQuit)
}

func TestTrayPreviewRejectsExternalTarget(t *testing.T) {
	for _, o := range []options{
		{PaneOwner: 1},
		{TrayPreview: true, NativeCN: true, Preview: true, Host: true},
		{TrayPreview: true, NativeCN: true, Preview: true, InstalledTSF: true},
		{TrayPreview: true, NativeCN: true, Preview: true, OwnTSFDemo: true},
	} {
		if err := execute(o); err == nil {
			t.Fatalf("accepted incompatible tray arguments: %+v", o)
		}
	}
}

func TestTrayInteractiveShell(t *testing.T) {
	if os.Getenv("YIME_TEST_LIVE_TRAY") != "1" {
		t.Skip("requires interactive Explorer")
	}
	a, _ := trayFixture(t, false)
	a.tray.notify = shellNotify
	a.tray.registered = false
	a.refreshTray()
	if !a.tray.registered || !a.tray.version4 {
		t.Fatal("Explorer did not accept the v4 tray icon")
	}
	a.closeKeyboard()
	assertTrayVisibility(t, a, trayUserHidden)
	a.trayCallback(0, trayIconID<<16|0x400)
	assertTrayVisibility(t, a, trayVisible)
	d := a.tray.data(a.h)
	if !shellNotify(nimDelete, &d) {
		t.Fatal("Explorer delete failed")
	}
	a.tray.registered = false
	windowProc(a.h, a.tray.created, 0, 0)
	if !a.tray.registered {
		t.Fatal("did not register after TaskbarCreated")
	}
}

// Use a real no-activate window but keep tests off the user's notification area.
func trayFixture(t *testing.T, native bool) (*ui, *[]uintptr) {
	t.Helper()
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	a := previewUI(t)
	if native {
		a = nativeCNFixture(t)
	}
	a.o.InstalledTSF = true
	a.initHost()
	a.host.current = func() hostTarget { return hostTarget{1, 2, 3, 4} }
	if err := a.host.bindAutomatic(a.host.current()); err != nil {
		t.Fatal(err)
	}
	inst, _, _ := k32.NewProc("GetModuleHandleW").Call(0)
	c := wc{Proc: callback, Instance: inst, Name: str("YimeTrayFixture")}
	c.Size = uint32(unsafe.Sizeof(c))
	U("RegisterClassExW").Call(uintptr(unsafe.Pointer(&c)))
	h, _, err := U("CreateWindowExW").Call(keyboardWindowExStyle, ptr(c.Name), ptr(str("Yime disposable tray test")), keyboardWindowStyle, 0, 0, 1, 1, 0, 0, inst, 0)
	if h == 0 {
		t.Fatal(err)
	}
	previous := active
	a.h, active = h, a
	t.Cleanup(func() {
		if ok, _, _ := U("IsWindow").Call(h); ok != 0 {
			U("DestroyWindow").Call(h)
		}
		removeAutoUIQuit()
		active = previous
	})
	var ops []uintptr
	a.tray = &keyboardTray{created: 0xc123, notify: func(op uintptr, d *trayIconData) bool {
		if d.Window != h || d.ID != trayIconID || d.Size != 976 || d.Callback != wmTray || d.Icon == 0 {
			t.Errorf("invalid icon data: %+v", *d)
		}
		ops = append(ops, op)
		return true
	}}
	a.refreshTray()
	if !a.tray.registered || !a.tray.version4 {
		t.Fatal("tray registration failed")
	}
	U("ShowWindow").Call(h, 4)
	return a, &ops
}

func assertTrayVisibility(t *testing.T, a *ui, want trayVisibility) {
	t.Helper()
	visible, _, _ := U("IsWindowVisible").Call(a.h)
	alive, _, _ := U("IsWindow").Call(a.h)
	if alive == 0 || a.tray.visibility != want || (visible != 0) != (want == trayVisible) || a.autoMinimized != (want != trayVisible) {
		t.Fatalf("want=%d state=%d window=%d visible=%d suspended=%t", want, a.tray.visibility, alive, visible, a.autoMinimized)
	}
}

func TestTrayCloseAndRestore(t *testing.T) {
	for _, route := range []string{"native", "touch", "WM_CLOSE", "hotkey"} {
		t.Run(route, func(t *testing.T) {
			a, ops := trayFixture(t, route == "native")
			a.followTrayProfile(time.Now(), trayActivation{1, 7, 3, 4}, true)
			old := a.host.ticket()
			a.preview.fault = true
			a.host.blocked = true
			a.s.Shift = true
			a.previewTouches = map[uint32]*previewGesture{95: {action: "candidate"}}
			switch route {
			case "native":
				nativeTap(t, a, "CN.CTL.hideToTray")
			case "touch":
				if err := a.applyTouchImmediate("close"); err != nil {
					t.Fatal(err)
				}
			case "WM_CLOSE":
				windowProc(a.h, 0x10, 0, 0)
			case "hotkey":
				windowProc(a.h, 0x312, 1, 0)
			}
			assertTrayVisibility(t, a, trayUserHidden)
			if a.autoFocusAllowed() || a.host.valid(old) || a.s.Shift || len(a.previewTouches) > 0 {
				t.Fatal("stale gesture or session")
			}
			windowProc(a.h, 5, 0, 0)
			windowProc(a.h, a.tray.created, 0, 0)
			a.followTrayProfile(time.Now(), trayActivation{1, 7, 3, 4}, true)
			assertTrayVisibility(t, a, trayUserHidden)
			if n := len(*ops); n < 5 || (*ops)[n-2] != nimAdd || (*ops)[n-1] != nimSetVersion {
				t.Fatal(*ops)
			}
			windowProc(a.h, wmTray, 0, trayIconID<<16|0x202)
			assertTrayVisibility(t, a, trayUserHidden)
			windowProc(a.h, wmTray, 0, trayIconID<<16|0x401)
			assertTrayVisibility(t, a, trayVisible)
			if !a.host.blocked || a.host.valid(old) || a.tsf != nil {
				t.Fatal("restored stale binding or cleared review")
			}
			windowProc(a.h, wmTray, 0, trayIconID<<16|0x400)
			assertTrayVisibility(t, a, trayUserHidden)
			a.trayCommand(trayQuit)
			if _, quit := removeAutoUIQuit(); !quit || !a.follow.stopped || a.tray.registered || a.tray.icon != 0 || (*ops)[len(*ops)-1] != nimDelete {
				t.Fatal("quit did not release resources")
			}
		})
	}
}

func TestTrayProfileTransitions(t *testing.T) {
	a, _ := trayFixture(t, false)
	now := time.Now()
	a.followTrayProfile(now, trayActivation{}, true)
	a.followTrayProfile(now.Add(time.Second), trayActivation{}, true)
	assertTrayVisibility(t, a, trayVisible)
	a.followTrayProfile(now, trayActivation{1, 7, 3, 4}, true)
	a.followTrayProfile(now, trayActivation{}, true)
	a.followTrayProfile(now.Add(300*time.Millisecond), trayActivation{}, true)
	assertTrayVisibility(t, a, trayVisible)
	a.followTrayProfile(now.Add(400*time.Millisecond), trayActivation{}, false)
	a.followTrayProfile(now.Add(time.Second), trayActivation{}, true)
	assertTrayVisibility(t, a, trayVisible)
	a.followTrayProfile(now.Add(2*time.Second), trayActivation{}, true)
	assertTrayVisibility(t, a, trayProfileHidden)
	a.followTrayProfile(now.Add(3*time.Second), trayActivation{1, 7, 3, 4}, true)
	assertTrayVisibility(t, a, trayVisible)
	if a.tsf != nil || !a.preview.fault {
		t.Fatal("display hint authorized edits")
	}
}

func TestTrayQuickHideBeforeFirstVisit(t *testing.T) {
	a, _ := trayFixture(t, true)
	calls := 0
	a.tray.activate = func() error { calls++; return nil }
	a.closeKeyboard()
	click := func() { windowProc(a.h, wmTray, 0, trayIconID<<16|0x400) }
	click()
	assertTrayVisibility(t, a, trayVisible)
	click()
	assertTrayVisibility(t, a, trayUserHidden)

	now := time.Now()
	// The endpoint has not appeared yet. Even a long series of known
	// negative polls cannot end a visit we have never observed.
	for i := 0; i <= 20; i++ {
		a.followTrayProfile(now.Add(time.Duration(i)*100*time.Millisecond), trayActivation{}, true)
	}
	first := trayActivation{1, 7, 3, 4}
	a.followTrayProfile(now.Add(3*time.Second), first, true)
	assertTrayVisibility(t, a, trayUserHidden)
	if !a.tray.following || a.tray.lastActive != first || !a.tray.awaySince.IsZero() {
		t.Fatal("late activation was not tracked as the hidden visit")
	}
	a.followTrayProfile(now.Add(4*time.Second), trayActivation{2, 8, 5, 6}, true)
	assertTrayVisibility(t, a, trayVisible)
	if calls != 1 || a.tsf != nil || a.host.target.Window != 0 {
		t.Fatal("display hint activated or bound a host")
	}
}

func TestTrayFocusDoesNotExpireManualHide(t *testing.T) {
	a, _ := trayFixture(t, true)
	now := time.Now()
	first := trayActivation{1, 7, 3, 4}
	a.followTrayProfile(now, first, true)
	a.closeKeyboard()
	a.followTrayProfile(now, trayActivation{}, true)
	// Read only the shell window identity, never send it any messages.
	// A missing shell is also an inconclusive foreground.
	shell, _, _ := U("FindWindowW").Call(ptr(str("Shell_TrayWnd")), 0)
	a.host.current = func() hostTarget { return hostTarget{shell, shell, 3, 4} }
	a.pollTray(now.Add(time.Second))
	a.pollTray(now.Add(2 * time.Second))
	if !a.tray.awaySince.IsZero() {
		t.Fatal("tray focus counted as a switch away")
	}
	a.followTrayProfile(now.Add(3*time.Second), first, true)
	assertTrayVisibility(t, a, trayUserHidden)
	a.followTrayProfile(now.Add(4*time.Second), trayActivation{2, 8, 5, 6}, true)
	assertTrayVisibility(t, a, trayVisible)
}

func TestTrayManualHideExpiresOnReactivation(t *testing.T) {
	a, _ := trayFixture(t, false)
	now := time.Now()
	visit := trayActivation{1, 7, 3, 4}
	a.followTrayProfile(now, visit, true)
	old := a.host.ticket()
	a.closeKeyboard()
	a.followTrayProfile(now, trayActivation{}, true)
	a.followTrayProfile(now.Add(200*time.Millisecond), trayActivation{}, false)
	a.followTrayProfile(now.Add(time.Second), visit, true)
	assertTrayVisibility(t, a, trayUserHidden)
	a.followTrayProfile(now.Add(2*time.Second), trayActivation{}, true)
	a.followTrayProfile(now.Add(3*time.Second), trayActivation{}, true)
	assertTrayVisibility(t, a, trayProfileHidden)
	a.followTrayProfile(now.Add(4*time.Second), visit, true)
	assertTrayVisibility(t, a, trayVisible)
	for _, next := range []trayActivation{
		{1, 8, 3, 4}, // fast profile switch on same thread
		{2, 8, 3, 4}, // new top-level window on same thread
		{2, 8, 5, 6}, // handles reused after host restart
	} {
		a.closeKeyboard()
		a.followTrayProfile(now, visit, true)
		assertTrayVisibility(t, a, trayUserHidden)
		a.followTrayProfile(now, next, true)
		assertTrayVisibility(t, a, trayVisible)
		visit = next
	}
	if a.host.valid(old) || a.tsf != nil || !a.preview.fault {
		t.Fatal("reopening must require a new binding")
	}
}

func TestTraySystemMenuExitWithoutExplorer(t *testing.T) {
	a, _ := trayFixture(t, false)
	a.tray.notify = func(uintptr, *trayIconData) bool { return false }
	a.startTray()
	a.closeKeyboard()
	menu, _, _ := U("GetSystemMenu").Call(a.h, 0)
	if state, _, _ := U("GetMenuState").Call(menu, scQuitKeyboard, 0); int32(state) < 0 {
		t.Fatal("missing explicit system menu exit")
	}
	windowProc(a.h, 0x112, scQuitKeyboard, 0)
	if _, quit := removeAutoUIQuit(); !quit || !a.follow.stopped {
		t.Fatal("cannot exit without notification area")
	}
}

func TestTrayShellUnavailable(t *testing.T) {
	a, _ := trayFixture(t, false)
	a.tray.notify = func(uintptr, *trayIconData) bool { return false }
	a.closeKeyboard()
	iconic, _, _ := U("IsIconic").Call(a.h)
	if iconic == 0 || a.tray.registered || a.tray.visibility != trayVisible {
		t.Fatal("lost taskbar recovery path")
	}
	a.tray.notify = func(op uintptr, d *trayIconData) bool { return op != nimSetVersion }
	a.refreshTray()
	windowProc(a.h, wmTray, trayIconID, 0x202)
	assertTrayVisibility(t, a, trayVisible)
}

func TestTrayForegroundThreadHint(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	instance, _, _ := k32.NewProc("GetModuleHandleW").Call(0)
	c := wc{Proc: U("DefWindowProcW").Addr(), Instance: instance, Name: str("Yime18uFrontendThread.v1")}
	c.Size = uint32(unsafe.Sizeof(c))
	U("RegisterClassExW").Call(uintptr(unsafe.Pointer(&c)))
	h, _, err := U("CreateWindowExW").Call(0, ptr(c.Name), 0, 0, 0, 0, 0, 0, ^uintptr(2), 0, instance, 0)
	if h == 0 {
		t.Fatal(err)
	}
	defer U("DestroyWindow").Call(h)
	thread, _, _ := k32.NewProc("GetCurrentThreadId").Call()
	me := hostTarget{Process: uint32(os.Getpid()), Thread: uint32(thread)}
	prop := str(installed18uidentity.FrontendPrefix + "TrayFocus")
	defer U("RemovePropW").Call(h, uintptr(unsafe.Pointer(prop)))
	for _, v := range []uintptr{1, 2, 1} {
		U("SetPropW").Call(h, uintptr(unsafe.Pointer(prop)), v)
		want := trayActivation{}
		if v == 1 {
			want = trayActivation{me.Window, h, me.Process, me.Thread}
		}
		if on, known := trayProfileHint(me); !known || on != want {
			t.Fatalf("focus=%d selected=%v known=%t", v, on, known)
		}
		if on, _ := trayProfileHint(hostTarget{Process: me.Process + 1, Thread: me.Thread}); on.endpoint != 0 {
			t.Fatal("accepted unrelated owner")
		}
	}
}
