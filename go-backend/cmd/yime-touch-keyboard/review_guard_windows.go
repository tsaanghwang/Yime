//go:build windows && (amd64 || arm64)

package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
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
	path    string
	record  *os.File
	pending string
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

// A single fixed-size, checksummed slot. No document text or key values.
// A torn or legacy pending slot never authorizes a review.
const slotSize = 7 + 16 + 8 + 8 + 4 + 4 + 32

func slot(state string, t hostTarget, id []byte) []byte {
	buf := make([]byte, slotSize)
	copy(buf, state)
	copy(buf[7:23], id)
	binary.LittleEndian.PutUint64(buf[23:], uint64(t.Window))
	binary.LittleEndian.PutUint64(buf[31:], uint64(t.Focus))
	binary.LittleEndian.PutUint32(buf[39:], t.Process)
	binary.LittleEndian.PutUint32(buf[43:], t.Thread)
	hash := sha256.Sum256(buf[:47])
	copy(buf[47:], hash[:])
	return buf
}
func readSlot(buf []byte) (hostTarget, string, bool) {
	if len(buf) != slotSize {
		return hostTarget{}, "", false
	}
	if bytes.Equal(buf, slot("YIME3-C", hostTarget{}, nil)) {
		return hostTarget{}, "", true
	}
	t := hostTarget{uintptr(binary.LittleEndian.Uint64(buf[23:])), uintptr(binary.LittleEndian.Uint64(buf[31:])), binary.LittleEndian.Uint32(buf[39:]), binary.LittleEndian.Uint32(buf[43:])}
	if t.Window == 0 || t.Focus == 0 || t.Process == 0 || t.Thread == 0 || bytes.Equal(buf[7:23], make([]byte, 16)) || (!bytes.Equal(buf, slot("YIME3-P", t, buf[7:23])) && !bytes.Equal(buf, slot("YIME3-R", t, buf[7:23]))) {
		return hostTarget{}, "", false
	}
	return t, hex.EncodeToString(buf[7:23]), true
}
func (d *diskDelivery) begin(t hostTarget, reserved string) (string, error) {
	if len(d.pending) == slotSize && d.pending[:7] == "YIME3-R" {
		return "", os.ErrInvalid
	}
	if d.record == nil {
		// No initially empty file on idle launch. CREATE_NEW rejects a race.
		f, err := exclusiveFile(d.path, syscall.CREATE_NEW)
		if err != nil {
			return "", err
		}
		d.record = f
	}
	var id [16]byte
	if reserved != "" {
		raw, err := hex.DecodeString(reserved)
		if err != nil || len(raw) != len(id) || bytes.Equal(raw, id[:]) || reserved != hex.EncodeToString(raw) {
			return "", os.ErrInvalid
		}
		copy(id[:], raw)
	} else if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	d.pending = string(slot("YIME3-P", t, id[:]))
	if err := d.write(d.pending); err != nil {
		return "", err
	}
	return hex.EncodeToString(id[:]), nil
}

// R is a durable, release-only obligation. Never reuse this slot for a new
// operation (even on a different host) until the original endpoint has ACKed.
func (d *diskDelivery) stageRelease(target hostTarget, id string) error {
	raw, err := hex.DecodeString(id)
	if err != nil || len(raw) != 16 || d.record == nil || d.pending != string(slot("YIME3-P", target, raw)) {
		return os.ErrInvalid
	}
	next := string(slot("YIME3-R", target, raw))
	if err = d.write(next); err != nil {
		_ = d.write(d.pending)
		return err
	}
	d.pending = next
	return nil
}

func (d *diskDelivery) settle() error {
	if d.record == nil {
		return os.ErrInvalid
	}
	if err := d.write(string(slot("YIME3-C", hostTarget{}, nil))); err != nil {
		// A clean write may have reached the cache even when flushing failed.
		_ = d.write(d.pending)
		return err
	}
	d.pending = ""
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
	var buf [slotSize + 1]byte
	n, readErr := d.record.ReadAt(buf[:], 0)
	if readErr != io.EOF {
		fail()
		return closeGuard
	}
	if n == slotSize {
		t, id, ok := readSlot(buf[:n])
		if !ok {
			fail()
			return closeGuard
		}
		g.store = d
		if id != "" {
			d.pending = string(buf[:n])
			if d.pending[:7] == "YIME3-R" {
				g.unreleasedID, g.unreleasedTarget = id, t
				g.last = "等待原正文确认释放，旧操作不会重发"
				return closeGuard
			}
			g.pause(false)
			g.reviewTarget = t
			g.recoveryID = id
			g.lastAction = "上次交付未结算"
		}
		return closeGuard
	}
	switch string(buf[:n]) {
	case settledRecord:
		g.store = d
	case pendingRecord:
		// No recovery ID or document identity. Never arm a new store,
		// create a synthetic receipt or let a later bind clear this latch.
		g.legacyPending = true
		g.pause(false)
		g.lastAction = "旧版记录无编号，迁移已阻止"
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
