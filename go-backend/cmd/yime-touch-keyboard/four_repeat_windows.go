//go:build windows && (amd64 || arm64)

package main

import (
	"errors"
	"time"

	"github.com/tsaanghwang/Yime/go-backend/internal/tsffrontend"
)

const (
	fourRepeatTimer = 7750
	wmHoldDue       = 0x8043 // WM_APP + 67, UI thread only
	repeatInterval  = 40 * time.Millisecond
	chooseDirection = 400 * time.Millisecond
	delDwell        = 300 * time.Millisecond
	holdProperty    = "Yime18u.ActiveHold.v1"
)

// UI-thread only. Keep the original DOWN, including its immutable TSF ticket.
// One timer and one outstanding request at most, with no backlog to replay.
type fourHold struct {
	id              uint32
	g               *nativeCNContact
	action          nativeCNAction
	next            time.Time
	token, started  uintptr
	composing       bool
	shift           *nativeCNContact
	shiftID         uint32
	showDel, aiming bool
	wakePending     bool
}

// WM_TIMER handles a quiet queue. A stream of touch updates can keep it
// from running. After processing the entire frame (including every UP),
// queue at most one wake-up. Never deliver inside the touch-frame loop.
func (a *ui) wakeHoldAfterFrame(now time.Time) {
	h := a.hold
	if h == nil || h.aiming || h.wakePending || a.hostBusy || a.h == 0 || now.Before(h.next) {
		return
	}
	if ok, _, _ := U("PostMessageW").Call(a.h, wmHoldDue, h.token, 0); ok != 0 {
		h.wakePending = true
	}
}

func (a *ui) handleHoldWake(token uintptr, now time.Time) {
	h := a.hold
	if h == nil || h.token != token || !h.wakePending {
		return
	}
	h.wakePending = false
	if !now.Before(h.next) {
		a.tickHold(now)
	}
}

func (a *ui) hasLocalInput() bool {
	s := a.preview.snapshot
	return s.State.RawInput != "" || s.PendingMiddleDots != 0
}

func (a *ui) armHold(id uint32, g *nativeCNContact, k nativeCNKey) {
	if !a.o.InstalledTSF || a.nativeCN.four == nil || a.host == nil || a.tsf == nil ||
		k.Action.Kind != "command" || len(g.popup) != 0 ||
		a.preview.fault {
		return
	}
	switch k.Action.Value {
	case "backspace", "arrowLeft", "arrowRight", "rowUp", "rowDown":
	default:
		return
	}
	composing := a.hasLocalInput()
	if composing && (k.Action.Value != "backspace" || a.preview.snapshot.Modes.Input != "chinese") {
		return
	}
	a.holdSerial++
	started, _, _ := k32.NewProc("GetTickCount64").Call()
	h := &fourHold{id: id, g: g, action: k.Action, token: a.holdSerial, started: started, next: g.started.Add(fourDelay), composing: composing}
	if g.shortcut != "" {
		if shiftedArrow(k.Action.Value) != g.shortcut {
			return
		}
		h.action = nativeCNAction{"shortcut", g.shortcut}
	}
	// A real second contact is required for forward deletion. Never
	// send Shift+Delete (which may cut) to the host.
	for pid, other := range a.nativeCN.contacts {
		if pid == id {
			continue
		}
		if (k.Action.Value != "backspace" && g.shortcut == "") || composing || other.mod != "Shift" ||
			other.left || other.moved || other.consumed || other.stamp != g.stamp ||
			other.delivery != g.delivery || other.generation != g.generation || len(a.nativeCN.contacts) != 2 {
			if k.Action.Value == "backspace" {
				g.consumed = true
			}
			return
		}
		h.shiftID, h.shift = pid, other
		if k.Action.Value == "backspace" {
			g.forward = true
			h.action = k.extra.up
		}
	}
	a.hold = h
	a.scheduleHold(fourDelay)
}

func (a *ui) scheduleHold(delay time.Duration) {
	if a.h == 0 {
		return
	} // Memory fixtures drive the same tick manually.
	ms := max(10, (delay+time.Millisecond-1)/time.Millisecond)
	if ok, _, _ := U("SetTimer").Call(a.h, fourRepeatTimer, uintptr(ms), 0); ok == 0 {
		a.hold.g.consumed = true
		a.stopHold()
		a.nativeError(errors.New("长按计时失败，请松手后重试"))
		a.invalidate()
	}
}

func (a *ui) stopHold() {
	if a.hold == nil {
		return
	}
	a.hold = nil
	if a.h != 0 {
		U("RemovePropW").Call(a.h, ptr(str(holdProperty)))
		U("KillTimer").Call(a.h, fourRepeatTimer)
	}
}

func (a *ui) holdCurrent(h *fourHold) bool {
	g := h.g
	contacts := a.nativeCN.contacts
	valid := len(contacts) == 1
	if h.shift != nil {
		valid = len(contacts) == 2 && contacts[h.shiftID] == h.shift && !h.shift.left && !h.shift.moved
	}
	return a.hold == h && contacts[h.id] == g && valid && !h.aiming &&
		!g.moved && !g.left && a.cancelGeneration == g.generation && a.autoFocusAllowed() &&
		!a.preview.fault && a.preview.stamp() == g.stamp && h.composing == a.hasLocalInput() &&
		a.tsf != nil && a.host.valid(g.delivery)
}

func (a *ui) tickHold(now time.Time) {
	h := a.hold
	if h == nil || a.hostBusy || h.aiming {
		return
	}
	if now.Before(h.next) {
		a.scheduleHold(h.next.Sub(now))
		return
	}
	if a.h != 0 {
		U("KillTimer").Call(a.h, fourRepeatTimer)
	}
	if !h.composing && !h.g.consumed && h.action.Value == "backspace" && !h.showDel {
		// Start the choice interval when the popup actually opens. A delayed
		// timer must not deliver Backspace while the user is choosing Del.
		h.showDel = true
		h.next = now.Add(chooseDirection)
		a.scheduleHold(chooseDirection)
		a.invalidate()
		return
	}
	wasVisible, oldMessage := h.showDel, a.touchMessage
	h.showDel = h.g.forward && h.shift == nil
	h.g.consumed = true // Never convert a rejected repeat to a fresh tap on UP.
	a.hostBusy = true
	defer func() {
		a.hostBusy = false
		if a.hold != h || h.composing || wasVisible != h.showDel || a.touchMessage != oldMessage {
			a.invalidate()
		}
	}()
	if !a.holdCurrent(h) || !a.validateNativeCNHost(h.g) || !a.holdCurrent(h) {
		a.stopHold()
		return
	}
	// Publish only after validation. The TIP checks this same token both
	// before dispatch and when taking the key. UP removes it even during IPC.
	if !h.composing && a.h != 0 {
		if ok, _, _ := U("SetPropW").Call(a.h, ptr(str(holdProperty)), h.token); ok == 0 {
			a.stopHold()
			a.nativeError(errors.New("无法核对长按状态，本轮已停止"))
			return
		}
	}
	a.sendingHold = h
	err := a.nativeAction(h.action, h.g.stamp)
	a.sendingHold = nil
	// A local backspace advances the composition revision. Never let its
	// final step turn the next tick into a deletion in the host document.
	if h.composing && err == nil && a.preview.stamp().session == h.g.stamp.session {
		h.g.stamp = a.preview.stamp()
	}
	if err == tsffrontend.ErrHoldStopped && a.hold == h {
		a.nativeError(err)
	} else if err != tsffrontend.ErrHoldStopped {
		a.nativeFeedback(err, err == nil)
	}
	if err != nil || !a.holdCurrent(h) {
		a.stopHold()
		return
	}
	// Start the next period from this tick, never catch up missed ticks.
	h.next = now.Add(repeatInterval)
	a.scheduleHold(time.Until(h.next))
}

type heldKeySession interface {
	HeldKey(key string, window, token, started, action uint64) error
}

func (a *ui) sendHeldKey(h *fourHold, key string, extend bool) error {
	// hostSink pumped the queue again. A release can have arrived since
	// validation, and the same contact ID may have been reused.
	client, ok := a.tsf.(heldKeySession)
	if !ok || h.composing || !a.holdCurrent(h) {
		return tsffrontend.ErrHoldStopped
	}
	result := make(chan error, 1)
	window, action := uint64(a.h), a.edits.action
	if a.host.reserve != nil {
		c, ok := client.(*tsffrontend.Client)
		if !ok {
			return tsffrontend.ErrHoldStopped
		}
		id, token, start := a.host.recoveryID, uint64(h.token), uint64(h.started)
		go func() { result <- c.HeldReserved(id, key, extend, window, token, start, action) }()
	} else {
		go func() { result <- client.HeldKey(key, window, uint64(h.token), uint64(h.started), action) }()
	}
	pump := time.NewTicker(2 * time.Millisecond)
	defer pump.Stop()
	for {
		select {
		case err := <-result:
			if (err == nil || tsffrontend.ConfirmedNoOp(key, err)) && !a.host.valid(h.g.delivery) {
				return &tsffrontend.KeySettledError{Delivered: err == nil, Reason: "identity-changed"}
			}
			return err
		case <-pump.C:
			if !pumpHostMessages() || !a.holdCurrent(h) {
				a.stopHold()
			}
		}
	}
}
