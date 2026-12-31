package main

import (
	"errors"
	"fmt"
	tk "github.com/tsaanghwang/Yime/go-backend/internal/touchkeyboard"
	"github.com/tsaanghwang/Yime/go-backend/internal/tsffrontend"
	"sort"
	"strings"
)

// Only local checks completed before entering the edit transport may use this
// classification. Transport errors and native edit replies remain conservative.
type hostEditNotSent struct{ error }

// The TIP reported a known action outcome and the session then ended.
// The next verified target can receive a new action without reviewing a no-op.
type hostActionSettled struct{ error }

var errDoneFocusChanged = errors.New("本次操作已确认；输入目标已变化，等待重新连接")

// A delivery epoch is established by an explicit bind or a verified TIP
// discovery, never inferred from an UP or an edit response.
type hostTarget struct {
	Window, Focus   uintptr
	Process, Thread uint32
}
type deliveryTicket struct {
	target hostTarget
	epoch  uint64
}

// Only the installed four-board frontend attaches a persistent store.
type deliveryStore interface {
	begin(hostTarget, string, [32]byte) (string, error)
	stageRelease(hostTarget, string) error
	settle() error
}

// A process signal can only discharge a matching durable R. No operation
// or review decision is ever derived from it.
type releaseWitness struct {
	id       string
	target   hostTarget
	endpoint [32]byte
	process  interface {
		Exited() bool
		Close()
	}
}

func (g *deliveryGate) dropWitness() {
	if w := g.witness; w != nil {
		g.witness = nil
		w.process.Close()
	}
}

func directReleaseEligible(text, key string) bool {
	if text != "" {
		return key == ""
	}
	switch key {
	case "Enter", "Tab", "Backspace", "Delete", "ArrowLeft", "ArrowRight", "Home", "End", "SelectAll",
		"LineUp", "LineDown", "LineStart", "LineEnd", "PageUp", "PageDown",
		"PairRound", "PairSquare", "PairBook", "PairSingle", "PairDouble", "PairASCII", "PasteText":
		return true
	}
	return false
}

type deliveryGate struct {
	witness *releaseWitness
	// Installed four-board callbacks. Only the exclusive, settled owner reserves.
	origin                  [32]byte // pinned through P and R, never inferred from a later bind
	reserve                 func() (string, error)
	release                 func(string) error
	unreleasedID            string // only after durable settlement, never an edit retry
	unreleasedTarget        hostTarget
	legacyPending           bool // No trustworthy origin or operation ID can be reconstructed.
	store                   deliveryStore
	recoveryID              string
	target                  hostTarget
	epoch                   uint64
	blocked                 bool
	inFlight                bool
	pending                 *reviewEvent
	reviewTarget            hostTarget        // Origin of the unknown mutation; independent of later focus.
	lastAction, lastOutcome string            // fixed UI labels, never input text
	unknownCounts           map[string]uint64 // in-memory, bounded by fixed action inventory
	seen                    map[string]bool
	current                 func() hostTarget
	send                    func(hostTarget, tk.Output) error
	last                    string
}

// Diagnostics pin their target provider for the entire run, including recovery
// binds. A foreign foreground window must never become an authorized fixture.
func (g *deliveryGate) restrictTarget(allowed hostTarget) {
	current := g.current
	g.current = func() hostTarget {
		if t := current(); t == allowed {
			return t
		}
		return hostTarget{}
	}
}

func (g *deliveryGate) bind(t hostTarget) error {
	if g.blocked || g.inFlight {
		return errors.New("交付暂停，不能重新绑定")
	}
	if t.Window == 0 || t.Focus == 0 || t.Process == 0 || t.Thread == 0 || t != g.current() {
		return fmt.Errorf("请先在目标应用文本区放置光标")
	}
	g.epoch++
	g.target, g.seen = t, map[string]bool{}
	g.reviewTarget = hostTarget{}
	g.last = "目标已绑定；仅明确确认的文本会提交"
	return nil
}

// Automatic recovery is allowed after ordinary focus loss only. A mutation
// failure survives every target change until the user acknowledges the outcome.
func (g *deliveryGate) bindAutomatic(t hostTarget) error {
	if g.blocked {
		return fmt.Errorf("上次提交未确认；请核对正文后点“核对后继续”，不自动补发")
	}
	return g.bind(t)
}
func (g *deliveryGate) ticket() deliveryTicket { return deliveryTicket{g.target, g.epoch} }
func (g *deliveryGate) valid(t deliveryTicket) bool {
	return !g.blocked && t.target.Window != 0 && t.epoch == g.epoch && t.target == g.target && t.target == g.current()
}
func (g *deliveryGate) invalidate(reason string) {
	g.epoch++
	g.target = hostTarget{}
	g.last = reason
}
func (g *deliveryGate) recordSettlement(target hostTarget) error {
	// Standalone tests have no native endpoint or reservation.
	if g.reserve == nil {
		return g.store.settle()
	}
	if g.unreleasedID != "" || g.recoveryID == "" {
		return tsffrontend.ErrUnverified
	}
	if err := g.store.stageRelease(target, g.recoveryID); err != nil {
		return err
	}
	g.unreleasedID, g.unreleasedTarget = g.recoveryID, target
	return nil
}

func (g *deliveryGate) hasRelease(id string, target hostTarget, endpoint [32]byte) bool {
	if id == "" || g.unreleasedID != id || g.unreleasedTarget != target || g.origin != endpoint ||
		g.blocked || g.legacyPending || g.pending != nil || g.recoveryID != "" || g.store == nil {
		return false
	}
	if endpoint == ([32]byte{}) {
		return g.witness == nil // unbound standalone fixtures, ACK only
	}
	d, ok := g.store.(interface {
		matchesRelease(hostTarget, string, [32]byte) bool
	})
	return ok && d.matchesRelease(target, id, endpoint)
}

// A cleanup may only free the matching receipt. It can never submit an edit.
func (g *deliveryGate) finishRelease(target hostTarget, release func(string) error) error {
	if g.unreleasedID == "" {
		return nil
	}
	wait := errors.New("已结算，等待原正文确认释放；不重发")
	id, original, endpoint := g.unreleasedID, g.unreleasedTarget, g.origin
	if !g.hasRelease(id, original, endpoint) {
		return wait
	}
	ack := release != nil && target == original && target == g.current() && release(id) == nil
	if !ack {
		w := g.witness
		if w == nil || w.id != id || w.target != original || endpoint == ([32]byte{}) ||
			w.endpoint != endpoint || !w.process.Exited() {
			return wait
		}
	}
	if !g.hasRelease(id, original, endpoint) || g.store.settle() != nil {
		return wait
	}
	g.dropWitness()
	g.unreleasedID, g.unreleasedTarget = "", hostTarget{}
	g.origin = [32]byte{}
	return nil
}

func (g *deliveryGate) deliver(t deliveryTicket, id string, o tk.Output) error {
	if g.inFlight || !g.valid(t) {
		return fmt.Errorf("目标或焦点世代已失效；取消本次输出，请重新绑定")
	}
	if id == "" || g.seen[id] {
		return fmt.Errorf("重复或无身份输出已拒绝")
	}
	// Consume before calling the OS. A failed/partial/unknown send is never replayed.
	g.seen[id] = true
	g.inFlight = true
	defer func() { g.inFlight = false }()
	if g.store != nil {
		if err := g.finishRelease(t.target, g.release); err != nil || !g.valid(t) {
			g.invalidate("请返回原正文完成证据释放；未发送")
			return hostEditNotSent{errors.New(g.last)}
		}
		var reserved string
		if g.reserve != nil {
			text, key, extend, err := tsfEdit(o)
			normalized, _, capErr := tsffrontend.ProtectedEdit(text, key, extend)
			if err != nil || capErr != nil {
				g.noteOutcome(o, "明确未发送")
				g.last = tsffrontend.ErrNoTerminalCapability.Error()
				return tsffrontend.ErrNoTerminalCapability
			}
			g.dropWitness()
			reserved, err = g.reserve()
			if !directReleaseEligible(text, normalized) {
				g.dropWitness()
			}
			if err != nil || reserved == "" || !g.valid(t) {
				g.dropWitness()
				g.noteOutcome(o, "明确未发送")
				g.invalidate("未取得交付编号，未发送")
				return hostEditNotSent{errors.New(g.last)}
			}
		}
		rid, err := g.store.begin(t.target, reserved, g.origin)
		g.recoveryID = rid
		if err != nil {
			g.noteOutcome(o, "明确未发送")
			g.dropWitness()
			g.pause(false)
			g.last = "未结算记录写入失败，未发送"
			return hostEditNotSent{fmt.Errorf("%s: %w", g.last, err)}
		}
	}
	// No deferred settlement: a panic or process exit must leave the record.
	err := g.dispatch(t, o)
	if !g.blocked && g.store != nil {
		// A local transport refusal may leave an unused reservation.
		// Keep that path ACK-only, even if no body was sent.
		if err != nil && err != tsffrontend.ErrNotExecuted && err != errDoneFocusChanged {
			g.dropWitness()
		}
		if saveErr := g.recordSettlement(t.target); saveErr != nil {
			g.pause(false)
			g.reviewTarget = t.target
			g.last = "交付记录结算失败，已暂停"
			return fmt.Errorf("%s: %w", g.last, saveErr)
		}
		g.recoveryID = ""
		if ackErr := g.finishRelease(t.target, g.release); ackErr != nil {
			g.invalidate(ackErr.Error())
			if err == errDoneFocusChanged {
				return hostActionSettled{errors.Join(err, ackErr)}
			}
			return hostActionSettled{ackErr}
		}
		if err == errDoneFocusChanged {
			return hostActionSettled{err}
		}
	}
	return err
}

func (g *deliveryGate) heldResult(t deliveryTicket, key string, err error) error {
	if (err == nil || tsffrontend.ConfirmedNoOp(key, err)) && !g.valid(t) {
		// Preserve a matched HeldReserved completion for dispatch. Retire
		// the contact's ticket even if focus immediately returns.
		if err == nil && g.reserve != nil {
			g.invalidate(errDoneFocusChanged.Error())
			return nil
		}
		return &tsffrontend.KeySettledError{Delivered: err == nil, Reason: "identity-changed"}
	}
	return err
}

func (g *deliveryGate) dispatch(t deliveryTicket, o tk.Output) error {
	if err := g.send(t.target, o); err != nil {
		if err == tsffrontend.ErrNotExecuted || o.Text == "" && tsffrontend.ConfirmedNoOp(o.Key, err) {
			g.noteOutcome(o, "明确未执行")
			if !g.valid(t) {
				// A verified no-op cannot become an unknown mutation just
				// because the foreground was changed while its reply arrived.
				g.invalidate("明确未执行；输入目标已变化，自动重新连接")
				return hostActionSettled{err}
			}
			g.last = err.Error()
			return err
		}
		var notSent hostEditNotSent
		if errors.As(err, &notSent) {
			g.noteOutcome(o, "明确未发送")
			g.invalidate("目标在提交前变化；未发送，旧动作已取消")
			return err
		}
		var settled hostActionSettled
		if errors.As(err, &settled) {
			var action *tsffrontend.ActionSettledError
			if errors.As(settled.error, &action) && !action.Delivered && (g.reserve == nil || action.NotDispatched) {
				g.noteOutcome(o, "明确未执行；重新连接")
				g.invalidate(err.Error())
				return err
			}
		}
		g.noteOutcome(o, "待核对")
		g.pause(false)
		g.reviewTarget = t.target
		g.pending.running = errors.Is(err, tsffrontend.ErrInTransit)
		g.last = "发送失败或结果不明；核对目标文本后重新绑定，不自动补发"
		return fmt.Errorf("%s: %w", g.last, err)
	}
	if !g.valid(t) {
		// On the reserved route only a matching immediate done32r2 returns
		// nil for any protected edit, including text and Enter. HostKey
		// describes legacy key handoff, not the scope of this receipt.
		// Revoke the old ticket but keep the original release obligation.
		if g.store != nil && g.reserve != nil && g.recoveryID != "" && g.origin != ([32]byte{}) &&
			!g.blocked && g.pending == nil && !g.legacyPending {
			g.noteOutcome(o, "已确认；重新连接")
			g.invalidate(errDoneFocusChanged.Error())
			return errDoneFocusChanged
		}
		g.noteOutcome(o, "待核对")
		// A matched TSF applied reply settles a text mutation even if focus
		// changed during return. Key handoff cannot prove the host queue drained.
		g.pause(o.Text != "")
		g.reviewTarget = t.target
		g.last = "发送期间焦点变化；结果不明，请核对文本并重新绑定"
		return fmt.Errorf("%s", g.last)
	}
	g.noteOutcome(o, "已确认")
	g.last = "本次交付已确认"
	return nil
}

// Strict finite labels: never retain actual inserted text or arbitrary key values.
func actionLabel(o tk.Output) string {
	if o.Text != "" {
		return "文字/候选"
	}
	switch o.Key {
	case "Backspace":
		return "Backspace"
	case "Delete":
		return "Del"
	case "CtrlA":
		return "Ctrl+A"
	case "CtrlC":
		return "Ctrl+C"
	case "CtrlV":
		return "Ctrl+V"
	case "CtrlX":
		return "Ctrl+X"
	case "CtrlZ":
		return "Ctrl+Z"
	case "CtrlY":
		return "Ctrl+Y"
	case "CtrlS":
		return "Ctrl+S"
	case "ArrowLeft", "ArrowRight", "LineUp", "LineDown":
		return "方向键"
	case "ShiftLeft", "ShiftRight", "ShiftUp", "ShiftDown":
		return "Shift+方向键"
	case "Home", "End", "LineStart", "LineEnd":
		return "Home/End"
	case "PageUp", "PageDown":
		return "PageUp/Down"
	case "Enter", "Tab":
		return o.Key
	case "PairRound", "PairSquare", "PairBook", "PairSingle", "PairDouble", "PairASCII":
		return "成对标点"
	default:
		return "其他编辑"
	}
}
func (g *deliveryGate) noteOutcome(o tk.Output, outcome string) {
	label := actionLabel(o)
	g.lastAction, g.lastOutcome = label, outcome
	if outcome != "待核对" {
		return
	}
	if g.unknownCounts == nil {
		g.unknownCounts = make(map[string]uint64)
	}
	if g.unknownCounts[label] != ^uint64(0) {
		g.unknownCounts[label]++
	}
}
func (g *deliveryGate) unknownSummary() string {
	if len(g.unknownCounts) == 0 {
		return "本次运行未记录待核对"
	}
	keys := make([]string, 0, len(g.unknownCounts))
	for k := range g.unknownCounts {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if g.unknownCounts[keys[i]] != g.unknownCounts[keys[j]] {
			return g.unknownCounts[keys[i]] > g.unknownCounts[keys[j]]
		}
		return keys[i] < keys[j]
	})
	var parts []string
	for _, k := range keys[:min(3, len(keys))] {
		parts = append(parts, fmt.Sprintf("%s %d", k, g.unknownCounts[k]))
	}
	if len(keys) > 3 {
		parts = append(parts, fmt.Sprintf("另 %d 类", len(keys)-3))
	}
	return "待核对计数：" + strings.Join(parts, " · ")
}

// Each event belongs to a single synchronous send. Never infer termination
// from a probe, a window closing, or elapsed time.
type reviewEvent struct {
	terminal, running bool
	proof             tsffrontend.TerminalProof
	confirmed         bool
}

// Discovery can only arm the button. A conflicting receipt never replaces
// the first one; the second read must follow a gesture on this exact event.
func (g *deliveryGate) observeProof(proof tsffrontend.TerminalProof, click *reviewEvent) bool {
	e := g.pending
	if !g.blocked || e == nil || g.current() != g.reviewTarget || g.legacyPending || g.inFlight || g.origin == ([32]byte{}) ||
		proof.Endpoint != g.origin || proof.ID == "" || proof.ID != g.recoveryID {
		return false
	}
	switch proof.Receipt {
	case "done32r2-" + proof.ID, "none32r2-" + proof.ID, "closed32r2-" + proof.ID:
	default:
		return false
	}
	if e.proof.ID != "" && e.proof != proof {
		return false
	}
	if click != nil && (click != e || !e.terminal || e.proof != proof) {
		return false
	}
	e.proof, e.terminal, e.running, e.confirmed = proof, true, false, click != nil
	return true
}

func (g *deliveryGate) pause(terminal bool) {
	if g.blocked {
		return
	}
	g.pending = &reviewEvent{terminal: terminal}
	g.blocked = true
}
func (g *deliveryGate) acknowledge(e *reviewEvent) bool {
	if g.legacyPending || !g.blocked || g.inFlight || e == nil || e != g.pending || !e.terminal {
		return false
	}
	if g.origin != ([32]byte{}) {
		if !e.confirmed || e.proof.Endpoint != g.origin || e.proof.ID != g.recoveryID || g.current() != g.reviewTarget {
			return false
		}
		e.confirmed = false
	}
	if g.store != nil {
		if err := g.recordSettlement(g.reviewTarget); err != nil {
			g.last = "核对记录写入失败，仍暂停"
			return false
		}
	}
	g.invalidate("已核对，等待重新连接")
	g.pending = nil
	g.recoveryID = ""
	g.reviewTarget = hostTarget{}
	g.blocked = false
	return true
}
