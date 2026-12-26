//go:build windows && (amd64 || arm64)

package main

import (
	"errors"
	"fmt"
	"github.com/tsaanghwang/Yime/go-backend/internal/tsffrontend"
	"time"
)

const autoFocusTimer = 0x18F0
const autoFocusReviewMessage = "上次提交结果未确认；请检查原应用，旧操作不会重发"

func (a *ui) autoFocusAllowed() bool {
	if a.follow == nil || a.follow.stopped || a.autoMinimized || a.touchHelpOpen || a.touchSettingsOpen || a.calibrationOpen || a.diagnosticOpen {
		return false
	}
	return true
}

// Focus events only revoke state. They never enter IPC, rebuild the engine, or
// authorize a gesture that began under another document/activation.
func (a *ui) autoFocusChanged() {
	if a.follow == nil {
		return
	}
	a.loseHostFocus("输入焦点已变化；旧组合已取消，等待当前正文")
}

func (a *ui) stopAutoFocus() {
	if a.follow != nil {
		a.follow.stop()
	}
	if a.tsf != nil {
		client := a.tsf
		a.tsf = nil
		go client.Close()
	}
}

func (a *ui) resumeAutoFocus(event *reviewEvent) {
	if a.follow == nil || a.follow.stopped || a.hostBusy {
		return
	}
	if a.host.recoveryID != "" && !a.canContinue() {
		return
	}
	if !a.host.acknowledge(event) {
		return
	}
	a.loseHostFocus("已结束旧会话；等待当前正文，旧提交不会补发")
	a.traceUI("acknowledge")

	a.review = fourReview{}
	a.status = "已核对；等待当前正文，只接受新的输入"
	a.touchMessage = ""
	a.diagnosticSummary = ""
	a.follow.lastAttempt = time.Time{}
}

// Called on the UI timer, never on a WinEvent callback. A single worker handles
// discovery or read-only status; only this UI thread adopts its result.
func (a *ui) pollAutoFocus(now time.Time) {
	f := a.follow
	if f == nil || f.stopped || a.hostBusy {
		return
	}
	allowed := a.autoFocusAllowed()
	if !allowed && !f.suspended {
		f.suspended = true
		a.loseHostFocus("键盘已暂停；返回后自动跟随当前正文")
	} else if allowed && f.suspended {
		f.suspended = false
		f.lastAttempt = time.Time{}
	}
	// A successful background status check grants no authority and
	// changes no binding. Leave pending touches on the normal UI loop.
	// Every release still validates focus and context before delivery.
	if r, ok := f.take(); ok && (r.binding || r.err != nil) {
		// Drain queued focus notifications before accepting a result. Nested
		// timer callbacks are inert while hostBusy; stale results cannot rebind.
		a.hostBusy = true
		stable := pumpHostMessages()
		a.hostBusy = false
		current := a.host.current()
		adopt := stable && a.autoFocusAllowed() && !a.host.blocked && f.matches(r, current)
		if a.reviewing() && r.binding {
			if a.host.pending != nil && r.reviewID != "" && r.reviewID == a.host.recoveryID {
				a.host.pending.confirmed = false
				a.host.pending.running = errors.Is(r.err, tsffrontend.ErrInTransit)
			}
			a.review.ok = stable && allowed && a.autoFocusAllowed() && f.matches(r, current) && r.client != nil && r.err == nil && r.reviewID == a.host.recoveryID && (r.reviewID == "" || current == a.host.reviewTarget)
			a.review.target, a.review.gen = current, f.generation
			if a.review.ok && r.reviewID != "" && a.host.pending != nil {
				if a.host.origin != ([32]byte{}) {
					a.review.ok = a.host.observeProof(r.proof, r.confirm)
				} else {
					a.host.pending.terminal = true // standalone fixture
				}
				if r.confirm != nil && r.confirm == a.host.pending && a.canContinue() && len(a.review.held) == 0 && len(a.nativeCN.contacts) == 0 {
					a.resumeAutoFocus(r.confirm)
					if !a.host.blocked && a.host.unreleasedID != "" {
						if err := a.host.finishRelease(r.target, sessionRelease(r.client, a.host.origin)); err != nil {
							a.status = err.Error()
						}
					}
				}
			}
			if a.host.pending != nil {
				a.host.pending.confirmed = false
			}
			if r.client != nil {
				go r.client.Close()
			}
		} else if r.binding {
			if !adopt || r.err != nil {
				if r.client != nil {
					go r.client.Close()
				}
				if adopt {
					a.status = "当前正文尚不可输入；请确认已选择专用18u输入法"
					a.recordAutoFocusDiagnostic(r.target, "auto-discovery", r.err)
				}
			} else {
				a.hostBusy = true
				a.cancel()
				err := a.host.finishRelease(current, sessionRelease(r.client, a.host.origin))
				if err == nil {
					err = a.host.bindAutomatic(current)
				}
				if err == nil {
					a.tsf = r.client
					a.traceUI("adopt")
					err = a.rebuildHostPreview()
				}
				if err != nil {
					if a.tsf != r.client {
						go r.client.Close()
					}
					if a.host.unreleasedID != "" {
						a.loseHostFocus("请返回原正文完成证据释放；未发送")
						a.touchMessage = a.status
					} else {
						a.loseHostFocus("输入会话建立失败；等待新的目标状态")
					}
				} else {
					a.host.last = "已跟随当前正文；仅确认后的文字通过 TSF 提交"
					a.status = a.host.last
					a.touchMessage = ""
				}
				a.hostBusy = false
				a.recordAutoFocusDiagnostic(r.target, "auto-bound", err)
			}
		} else if adopt && a.tsf == r.client && r.err != nil {
			// A status failure has sent no mutation. Revoke and discover afresh;
			// it cannot clear a previous edit's independent review latch.
			a.traceUI("status-revoke")
			a.loseHostFocus("正文或输入法状态已变化；旧组合已取消")
			a.recordAutoFocusDiagnostic(r.target, "auto-status", r.err)
		}
		a.invalidate()
	}
	if a.reviewing() {
		if a.tsf != nil {
			a.loseHostFocus(autoFocusReviewMessage)
			return
		}
		current := a.host.current()
		if a.review.ok && (!allowed || current != a.review.target || f.generation != a.review.gen) {
			a.review.ok = false
			a.invalidate()
		}
		if allowed && current != (hostTarget{}) && !f.pending && a.tsf == nil && now.Sub(f.lastAttempt) >= time.Second && len(a.nativeCN.contacts) == 0 && !a.review.pressed && a.nativeCN.prefs.key == 0 {
			if current == a.host.reviewTarget && a.host.pending != nil && a.host.recoveryID != "" {
				f.startCheck(now, current, nil, a.host.recoveryID, nil)
			} else if a.host.recoveryID == "" && a.host.reviewTarget.Window != 0 {
				f.start(now, current, nil)
			}
		}
		return
	}
	if !a.autoFocusAllowed() || a.host.blocked || f.pending || len(a.previewTouches) != 0 || a.nativeCN != nil && len(a.nativeCN.contacts) != 0 {
		return
	}
	current := a.host.current()
	if current == (hostTarget{}) {
		if a.tsf != nil {
			a.loseHostFocus("等待可输入的正文")
		}
		return
	}
	if a.tsf != nil && !a.host.valid(a.host.ticket()) {
		a.loseHostFocus("输入目标已变化；旧组合已取消")
	}
	interval := time.Second // Bounded retries only for non-mutating discovery.
	if a.tsf != nil {
		interval = 300 * time.Millisecond
	}
	if now.Sub(f.lastAttempt) < interval {
		return
	}
	if a.tsf == nil {
		tick, _, _ := k32.NewProc("GetTickCount").Call()
		a.focusStarted = uint32(tick)
	}
	f.start(now, current, a.tsf)
}

// Validate the TIP context before accepting a completed logical action, even
// when its HWND is unchanged. An intervening switch cancels this action; it is
// never rebound or replayed against the newly discovered target.
func (a *ui) validateAutoFocus(ticket deliveryTicket, generation uint64) bool {
	if a.follow == nil {
		return true
	}
	client := a.tsf
	if !a.autoFocusAllowed() || client == nil || !a.host.valid(ticket) {
		return false
	}
	if err := a.awaitAutoFocusStatus(client, ticket, generation); err != nil {
		a.traceUI("status-failed")
		a.loseHostFocus("正文上下文已失效；本次动作取消")
		return false
	}
	if !pumpHostMessages() || a.tsf != client || generation != a.cancelGeneration || !a.host.valid(ticket) || !a.autoFocusAllowed() {
		a.loseHostFocus("输入焦点已变化；本次动作取消")
		return false
	}
	return true
}

// Only IPC runs on the worker. Keep painting and processing focus/minimize/quit
// notifications while the host is slow; hostBusy prevents gesture reentrancy.
// Abandoning this read-only request cannot create an unknown text mutation.
func (a *ui) awaitAutoFocusStatus(client frontendSession, ticket deliveryTicket, generation uint64) error {
	result := make(chan error, 1)
	action := a.edits.action
	go func() { result <- actionStatus(client, action) }()
	timeout := time.NewTimer(5 * time.Second)
	pump := time.NewTicker(10 * time.Millisecond)
	defer timeout.Stop()
	defer pump.Stop()
	for {
		select {
		case err := <-result:
			return err
		case <-timeout.C:
			return fmt.Errorf("target status timed out; no edit sent")
		case <-pump.C:
			if !pumpHostMessages() || a.tsf != client || generation != a.cancelGeneration || !a.host.valid(ticket) || !a.autoFocusAllowed() {
				return fmt.Errorf("target changed while checking status; no edit sent")
			}
		}
	}
}

func (a *ui) recordAutoFocusDiagnostic(target hostTarget, stage string, err error) {
	key := fmt.Sprintf("%v/%s/%v", target, stage, err)
	if key == a.autoDiagnostic {
		return
	}
	a.autoDiagnostic = key
	if a.h == 0 {
		return
	} // Memory-only fixtures never write user diagnostics.
	d := diagnosticTarget()
	if d.Window != target.Window || d.Focus != target.Focus {
		return
	}
	a.recordFrontendDiagnostic(d, stage, err)
}

// Review is a UI latch. Read-only discovery can enable acknowledgement, but
// can never authorize a new edit while the shared delivery gate is blocked.
// The original target is retained until an explicit acknowledgement.
type fourReview struct {
	ok, pressed, hide      bool
	event                  *reviewEvent
	fingers                map[uint32]bool
	held                   map[uint32]bool
	gen, epoch, contactGen uint64
	target                 hostTarget
	id                     uint32
	button                 rect
}

func (a *ui) reviewing() bool {
	return a.o.InstalledTSF && a.nativeCN != nil && a.nativeCN.four != nil && a.host != nil && a.host.blocked
}
func (a *ui) reviewReady() bool {
	r := a.review
	return a.reviewing() && r.ok && a.follow != nil && a.follow.generation == r.gen && a.autoFocusAllowed() && r.target.Window != 0 && r.target == a.host.reviewTarget && a.host.current() == r.target
}
func (a *ui) canContinue() bool {
	return a.reviewReady() && !a.host.legacyPending && (a.host.recoveryID == "" || !a.follow.pending) && a.host.pending != nil && a.host.pending.terminal && !a.host.inFlight
}

type reviewLayout struct{ panel, title, detail, confirm, hide rect }

func (f *fourBoards) reviewLayout() reviewLayout {
	w, h := f.dimensions()
	x, y := (w-9)/2, (h-3)/2
	return reviewLayout{f.box(x, y, 9, 3), f.box(x, y, 9, 1), f.box(x, y+1, 9, 1), f.box(x, y+2, 4.5, 1), f.box(x+4.5, y+2, 4.5, 1)}
}
func (a *ui) reviewDown(id uint32, x, y int32) bool {
	if !a.reviewing() {
		return false
	}
	r := &a.review
	card := a.nativeCN.four.reviewLayout()
	if len(r.fingers) > 0 || inside(card.panel, x, y) {
		if r.fingers == nil {
			r.fingers = map[uint32]bool{}
		}
		r.fingers[id] = true
		if len(r.fingers) != 1 || r.pressed {
			r.pressed = false
			return true
		}
		r.hide = inside(card.hide, x, y)
		r.button = card.confirm
		if r.hide {
			r.button = card.hide
		}
		if inside(r.button, x, y) && (r.hide || (len(r.held) == 1 && a.canContinue())) && a.nativeCN.four.drag == nil && len(a.nativeCN.contacts) == 0 {
			r.id, r.pressed, r.epoch, r.contactGen = id, true, a.host.epoch, a.cancelGeneration
			r.event = a.host.pending
		}
		return true
	}
	if len(a.nativeCN.contacts) == 0 && a.nativeCN.four.drag == nil && a.nativeCN.four.grid == nil && len(a.preview.snapshot.State.Candidates) == 0 {
		for _, k := range a.nativeCN.spec.Keys {
			if k.Action.Kind == "command" && a.nativeWindowControl(k) && inside(a.nativeKeyBox(k), x, y) {
				return false
			}
		}
	}
	return y >= a.nativeCN.four.bandHeight()
}
func (a *ui) reviewUp(id uint32, x, y int32) bool {
	r := a.review
	if !r.fingers[id] {
		return false
	}
	delete(r.fingers, id)
	if !r.pressed || id != r.id {
		return true
	}
	a.review.pressed = false
	card := a.nativeCN.four.reviewLayout()
	button := card.confirm
	if r.hide {
		button = card.hide
	}
	if a.reviewing() && !a.hostBusy && button == r.button && inside(button, x, y) && r.epoch == a.host.epoch && r.contactGen == a.cancelGeneration && len(a.nativeCN.contacts) == 0 {
		if r.hide {
			a.hideKeyboard(trayUserHidden)
		} else if len(r.held) == 0 && a.canContinue() {
			if a.host.recoveryID != "" {
				// Revalidate the exact document again after the new gesture.
				// A stale result, failed probe or focus change consumes this click.
				a.review.ok = false
				a.follow.startCheck(time.Now(), r.target, nil, a.host.recoveryID, r.event)
			} else {
				a.resumeAutoFocus(r.event)
			}
		}
	}
	a.invalidate()
	return true
}

func sessionRelease(client frontendSession, endpoint [32]byte) func(string) error {
	if endpoint != ([32]byte{}) {
		c, ok := client.(interface{ Endpoint() [32]byte })
		if !ok || c.Endpoint() != endpoint {
			return nil
		}
	}
	if c, ok := client.(interface{ ReleaseTerminal(string) error }); ok {
		return c.ReleaseTerminal
	}
	return nil
}
