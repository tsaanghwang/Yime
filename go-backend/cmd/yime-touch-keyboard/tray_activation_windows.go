//go:build windows && (amd64 || arm64)

package main

import (
	"fmt"
	"runtime"
	"syscall"
	"time"
	"unsafe"

	"github.com/tsaanghwang/Yime/go-backend/internal/installed18uidentity"
)

func shellForeground() bool {
	h, _, _ := U("GetForegroundWindow").Call()
	var name [128]uint16
	n, _, _ := U("GetClassNameW").Call(h, uintptr(unsafe.Pointer(&name[0])), uintptr(len(name)))
	switch syscall.UTF16ToString(name[:n]) {
	case "Shell_TrayWnd", "Shell_SecondaryTrayWnd", "NotifyIconOverflowWindow", "TopLevelWindowForOverflowXamlIsland":
		return true
	}
	return false
}

// Only deliberate tray selection activates a profile. Auto-show, launch,
// focus polling, hotkeys and status checks must never switch input methods.
func (a *ui) onTraySelect() {
	t := a.tray
	if t.activate == nil || !a.o.InstalledTSF || a.follow == nil || a.host == nil || a.hostBusy || t.preview56 ||
		(!a.autoMinimized && (a.tsf != nil || a.host.blocked)) {
		if !a.hostBusy {
			a.trayCommand(trayToggle)
		}
		return
	}
	a.hostBusy = true
	defer func() { a.hostBusy = false }()
	a.loseHostFocus("正在启用音元，等待当前正文")
	a.showKeyboard()
	// Explorer may still own foreground during NIN_SELECT. Return only to the
	// immediately preceding verified window, never send to the remembered HWND.
	prior := t.lastBody
	if prior.Window != 0 && prior.Focus != 0 && shellForeground() {
		var pid uint32
		thread, _, _ := U("GetWindowThreadProcessId").Call(prior.Focus, uintptr(unsafe.Pointer(&pid)))
		root, _, _ := U("GetAncestor").Call(prior.Focus, 2)
		if prior.Thread == uint32(thread) && prior.Process == pid && root == prior.Window && shellForeground() {
			U("SetForegroundWindow").Call(prior.Window)
		}
	}
	err := t.activate()
	t.activationFailed = err != nil
	if err != nil {
		a.status = err.Error()
	}
	a.follow.lastAttempt = time.Time{}
	a.invalidate()
}

// Built-in COM interfaces only. No profile enable/registration, default
// selection, simulated key sequence, synthetic text or registry mutation.
func activateInstalledProfile() error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	ole := syscall.NewLazyDLL("ole32.dll")
	hr, _, _ := ole.NewProc("CoInitializeEx").Call(0, 2)
	if uint32(hr) > 1 {
		return fmt.Errorf("TSF 初始化失败 %08x", uint32(hr))
	}
	defer ole.NewProc("CoUninitialize").Call()
	var cls, profilesIID, managerIID, service, profile syscall.GUID
	for id, g := range map[string]*syscall.GUID{
		"{33C53A50-F456-4884-B049-85FD643ECFED}": &cls,
		"{1F02B6C5-7842-4EE6-8A0B-9A24183A95CA}": &profilesIID,
		"{71C6E74C-0F28-11D8-A82A-00065B84435C}": &managerIID,
		installed18uidentity.CLSID:               &service, installed18uidentity.Profile: &profile,
	} {
		res, _, _ := ole.NewProc("CLSIDFromString").Call(uintptr(unsafe.Pointer(str(id))), uintptr(unsafe.Pointer(g)))
		if uint32(res) != 0 {
			return fmt.Errorf("音元配置身份无效")
		}
	}
	type object struct{ table *[19]uintptr }
	var p, m *object
	hr, _, _ = ole.NewProc("CoCreateInstance").Call(uintptr(unsafe.Pointer(&cls)), 0, 1, uintptr(unsafe.Pointer(&profilesIID)), uintptr(unsafe.Pointer(&p)))
	if uint32(hr) != 0 || p == nil {
		return fmt.Errorf("TSF 配置不可用")
	}
	defer syscall.SyscallN(p.table[2], uintptr(unsafe.Pointer(p)))
	hr, _, _ = syscall.SyscallN(p.table[0], uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&managerIID)), uintptr(unsafe.Pointer(&m)))
	if uint32(hr) != 0 || m == nil {
		return fmt.Errorf("TSF 配置管理器不可用")
	}
	defer syscall.SyscallN(m.table[2], uintptr(unsafe.Pointer(m)))
	const lang = 0x0804
	var enabled int32
	// ITfInputProcessorProfiles::IsEnabledLanguageProfile
	hr, _, _ = syscall.SyscallN(p.table[18], uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&service)), lang, uintptr(unsafe.Pointer(&profile)), uintptr(unsafe.Pointer(&enabled)))
	if uint32(hr) != 0 || enabled == 0 {
		return fmt.Errorf("音元配置未启用")
	}
	var current uint16
	hr, _, _ = syscall.SyscallN(p.table[13], uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&current)))
	if uint32(hr) != 0 {
		return fmt.Errorf("无法读取当前语言")
	}
	if current != lang {
		hr, _, _ = syscall.SyscallN(p.table[14], uintptr(unsafe.Pointer(p)), lang)
		if uint32(hr) != 0 {
			return fmt.Errorf("无法切换当前语言")
		}
	}
	// ITfInputProcessorProfileMgr::ActivateProfile, TF_IPPMF_FORSESSION only.
	// This is the current desktop's active input, not its persistent default.
	hr, _, _ = syscall.SyscallN(m.table[3], uintptr(unsafe.Pointer(m)), 1, lang, uintptr(unsafe.Pointer(&service)), uintptr(unsafe.Pointer(&profile)), 0, 0x20000000)
	if uint32(hr) != 0 {
		if current != lang {
			syscall.SyscallN(p.table[14], uintptr(unsafe.Pointer(p)), uintptr(current))
		}
		return fmt.Errorf("音元启用失败 %08x", uint32(hr))
	}
	return nil
}
