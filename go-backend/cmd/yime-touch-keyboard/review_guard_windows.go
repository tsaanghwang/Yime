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
	path     string
	record   *os.File
	pending  string
	endpoint [32]byte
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
	if err := d.record.Truncate(int64(len(value))); err != nil {
		return err
	}
	return d.record.Sync()
}

// A single checksummed slot. R2 binds P/R to the host activation. No document text or key values.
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

const boundSize = slotSize + 32

func boundSlot(state string, t hostTarget, id []byte, endpoint [32]byte) []byte {
	if endpoint == ([32]byte{}) {
		return slot(state, t, id)
	} // standalone, no installed endpoint
	// Preserve the old clean marker for the existing installer. Old readers
	// fail closed on the longer P/R records; no credentials or text in them.
	buf := make([]byte, boundSize)
	copy(buf, slot(state, t, id)[:47])
	buf[4] = '4'
	copy(buf[47:79], endpoint[:])
	sum := sha256.Sum256(buf[:79])
	copy(buf[79:], sum[:])
	return buf
}
func readSlot(buf []byte) (hostTarget, string, bool) {
	if len(buf) == boundSize {
		var endpoint [32]byte
		copy(endpoint[:], buf[47:79])
		sum := sha256.Sum256(buf[:79])
		if endpoint == ([32]byte{}) || !bytes.Equal(sum[:], buf[79:]) || (string(buf[:7]) != "YIME4-P" && string(buf[:7]) != "YIME4-R") {
			return hostTarget{}, "", false
		}
		original := append([]byte(nil), buf[:slotSize]...)
		original[4] = '3'
		check := sha256.Sum256(original[:47])
		copy(original[47:], check[:])
		buf = original
	}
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
func (d *diskDelivery) begin(t hostTarget, reserved string, endpoint [32]byte) (string, error) {
	if d.pending != "" {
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
	d.endpoint = endpoint
	d.pending = string(boundSlot("YIME3-P", t, id[:], endpoint))
	if err := d.write(d.pending); err != nil {
		return "", err
	}
	return hex.EncodeToString(id[:]), nil
}

// R is a durable, release-only obligation. Never reuse this slot for a new
// operation (even on a different host) until the original endpoint has ACKed.
func (d *diskDelivery) stageRelease(target hostTarget, id string) error {
	raw, err := hex.DecodeString(id)
	if err != nil || len(raw) != 16 || d.record == nil || d.pending != string(boundSlot("YIME3-P", target, raw, d.endpoint)) {
		return os.ErrInvalid
	}
	next := string(boundSlot("YIME3-R", target, raw, d.endpoint))
	if err = d.write(next); err != nil {
		_ = d.write(d.pending)
		return err
	}
	d.pending = next
	return nil
}

// Verify the exact exclusive slot again before clearing R, even on the
// positive process-exit path. Never infer R from a pending ID in memory.
func (d *diskDelivery) matchesRelease(target hostTarget, id string, endpoint [32]byte) bool {
	raw, err := hex.DecodeString(id)
	if err != nil || len(raw) != 16 || d.record == nil || endpoint == ([32]byte{}) ||
		d.endpoint != endpoint || hex.EncodeToString(raw) != id {
		return false
	}
	want := boundSlot("YIME3-R", target, raw, endpoint)
	var b [boundSize + 1]byte
	n, err := d.record.ReadAt(b[:], 0)
	return err == io.EOF && n == boundSize && d.pending == string(want) && bytes.Equal(b[:n], want)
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
		g.dropWitness()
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
	var buf [boundSize + 1]byte
	n, readErr := d.record.ReadAt(buf[:], 0)
	if readErr != io.EOF {
		fail()
		return closeGuard
	}
	if n == slotSize || n == boundSize {
		t, id, ok := readSlot(buf[:n])
		if !ok {
			fail()
			return closeGuard
		}
		g.store = d
		if id != "" {
			d.pending = string(buf[:n])
			if n == boundSize {
				copy(d.endpoint[:], buf[47:79])
				g.origin = d.endpoint
			}
			if d.pending[:7] == "YIME3-R" || d.pending[:7] == "YIME4-R" {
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
