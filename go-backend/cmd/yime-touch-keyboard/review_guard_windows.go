//go:build windows && (amd64 || arm64)

package main

import (
	"io"
	"os"
	"path/filepath"
	"syscall"
)

// The exclusive handle, not the existence of the file, denotes a live owner.
// Never set or clear delivery state on process startup or shutdown.
const (
	ownerFile     = "touch-running.v2"
	recordFile    = "touch-delivery.v1" // preserve the previous candidate's fail-closed behavior
	settledRecord = "YIME1-C"
	pendingRecord = "YIME2-P"
)

type diskDelivery struct {
	path   string
	record *os.File
}

func exclusiveFile(path string, disposition uint32) (*os.File, error) {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := syscall.CreateFile(name, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil, disposition, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(h), path), nil
}

func (d *diskDelivery) write(value string) error {
	if _, err := d.record.WriteAt([]byte(value), 0); err != nil {
		return err
	}
	return d.record.Sync()
}

func (d *diskDelivery) begin() error {
	if d.record == nil {
		// No initially empty file on idle launch. CREATE_NEW rejects a race.
		f, err := exclusiveFile(d.path, syscall.CREATE_NEW)
		if err != nil {
			return err
		}
		d.record = f
	}
	return d.write(pendingRecord)
}

func (d *diskDelivery) settle() error {
	if d.record == nil {
		return os.ErrInvalid
	}
	if err := d.write(settledRecord); err != nil {
		// A clean write may have reached the cache even when flushing failed.
		_ = d.write(pendingRecord)
		return err
	}
	return nil
}

func runGuard(dir string, g *deliveryGate) func() {
	fail := func() { g.pause(false); g.lastAction = "无法验证保护记录" }
	if dir == "" || os.MkdirAll(dir, 0700) != nil {
		fail()
		return func() {}
	}
	owner, err := exclusiveFile(filepath.Join(dir, ownerFile), syscall.OPEN_ALWAYS)
	if err != nil {
		fail()
		return func() {}
	}
	d := &diskDelivery{path: filepath.Join(dir, recordFile)}
	closeGuard := func() {
		if d.record != nil {
			d.record.Close()
		}
		owner.Close()
	}
	d.record, err = exclusiveFile(d.path, syscall.OPEN_EXISTING)
	if err == syscall.ERROR_FILE_NOT_FOUND {
		g.store = d
		return closeGuard
	}
	if err != nil {
		fail()
		return closeGuard
	}
	var buf [len(settledRecord) + 1]byte
	n, readErr := d.record.ReadAt(buf[:], 0)
	if readErr != io.EOF {
		fail()
		return closeGuard
	}
	switch string(buf[:n]) {
	case settledRecord:
		g.store = d
	case pendingRecord:
		g.store = d
		g.pause(false)
		g.lastAction = "上次交付未结算"
	default:
		// Includes YIME1-D: the old process marker cannot exclude an outstanding edit.
		fail()
	}
	return closeGuard
}

func installedGuard(g *deliveryGate) func() {
	dir, err := os.UserCacheDir()
	if err != nil || !filepath.IsAbs(dir) {
		return runGuard("", g)
	}
	return runGuard(filepath.Join(dir, "YimeCore", "Delivery"), g)
}
