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

func (s hostActionSettled) delivered() bool {
	var action *tsffrontend.ActionSettledError
	return errors.As(s.error, &action) && action.Delivered
}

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
type deliveryGate struct {
	target                  hostTarget
	epoch                   uint64
	blocked                 bool
	reviewTarget            hostTarget        // Origin of the unknown mutation; independent of later focus.
	lastAction, lastOutcome string            // fixed UI labels, never input text
	unknownCounts           map[string]uint64 // in-memory, bounded by fixed action inventory
	seen                    map[string]bool
	current                 func() hostTarget
	send                    func(hostTarget, tk.Output) error
	last                    string

	verifiedHostKeys bool // Only the installed TIP returns host-key receipts.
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
	if t.Window == 0 || t.Focus == 0 || t.Process == 0 || t.Thread == 0 || t != g.current() {
		return fmt.Errorf("请先在目标应用文本区放置光标")
	}
	g.epoch++
	g.target, g.blocked, g.seen = t, false, map[string]bool{}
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
func (g *deliveryGate) deliver(t deliveryTicket, id string, o tk.Output) error {
	if !g.valid(t) {
		return fmt.Errorf("目标或焦点世代已失效；取消本次输出，请重新绑定")
	}
	if id == "" || g.seen[id] {
		return fmt.Errorf("重复或无身份输出已拒绝")
	}
	// Consume before calling the OS. A failed/partial/unknown send is never replayed.
	g.seen[id] = true
	err := g.send(t.target, o)
	focusChanged := err == nil && !g.valid(t)
	// A local focus change after delivery ends the session just like a
	// generation change in the receipt. It says nothing about document edits.
	if focusChanged && !g.blocked && g.verifiedHostKeys && o.Text == "" && tsffrontend.HostKey(o.Key) {
		err = hostActionSettled{&tsffrontend.ActionSettledError{Delivered: true, Reason: "identity-changed"}}
	}
	if err != nil {
		if o.Text == "" && tsffrontend.ConfirmedNoOp(o.Key, err) {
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
			if settled.delivered() {
				g.noteOutcome(o, "已交付；重新连接")
			} else {
				g.noteOutcome(o, "明确未执行；重新连接")
			}
			g.invalidate(err.Error())
			return err
		}
		g.noteOutcome(o, "待核对")
		g.blocked = true
		g.reviewTarget = t.target
		g.last = "发送失败或结果不明；核对目标文本后重新绑定，不自动补发"
		return fmt.Errorf("%s: %w", g.last, err)
	}
	if focusChanged {
		g.noteOutcome(o, "待核对")
		g.blocked = true
		g.reviewTarget = t.target
		g.last = "发送期间焦点变化；结果不明，请核对文本并重新绑定"
		return fmt.Errorf("%s", g.last)
	}
	g.noteOutcome(o, "已确认")
	g.last = "输入事件已发送；实际宿主接收仍需观察"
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
