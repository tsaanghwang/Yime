//go:build windows && (amd64 || arm64)

package main

import (
	"github.com/tsaanghwang/Yime/go-backend/internal/tsffrontend"
	"strings"
	"unicode/utf8"
)

func (a *ui) drawFour(dc uintptr, r rect) {
	v, p := a.nativeCN, a.preview
	f := v.four
	if !v.prefs.initialized {
		v.prefs.face = 2
		v.prefs.cand = 2
		v.prefs.initialized = true
	}
	fonts := &v.fonts
	unit := min(f.unitX, f.unitY)
	if v.prefs.open {
		fonts.ensure(unit)
	} else {
		fonts.ensure(unit * float64(80+10*v.prefs.face) / 100)
	}
	G("SetBkMode").Call(dc, 1)
	fill(dc, r, nativeBGR(0x101416))
	if v.prefs.open {
		a.fourPrefDraw(dc, r)
		return
	}
	shift, _ := v.modifiers()
	ctrl := v.ctrlActive()
	// Keep a single-tap modifier lit until the target is released.
	for _, c := range v.contacts {
		if c.shortcut != "" && !c.left && !c.moved {
			ctrl = ctrl || strings.HasPrefix(c.shortcut, "Ctrl")
			shift = shift || strings.HasPrefix(c.shortcut, "Shift")
		}
	}
	high := v.layer(shift, false) == "topLeft"
	state := p.snapshot.State
	grid := a.currentGrid()
	if !f.noBand {
		header := rect{0, 0, r.R, f.bandHeight()}
		fill(dc, header, nativeBGR(0x1c282b))
		// Leave the entire band draggable, including status text and board name.
		dot := max(int32(2), header.B/14)
		for row := int32(-1); row <= 1; row++ {
			for col := int32(0); col < 2; col++ {
				x, y := header.R-header.B*3/5+col*dot*2, (header.B-dot)/2+row*dot*2
				fill(dc, rect{x, y, x + dot, y + dot}, nativeBGR(0x8fb0ad))
			}
		}
		tag := header
		tag.R = int32(3 * f.unitX)
		name := []string{"中文盘 13", "英文盘 14A"}[f.lang]
		if f.mode == compact48 {
			name = "压缩主盘 01"
		}
		if f.mode == symbols48 {
			name = "共用符号盘 05"
		}
		nativeDrawCaption(dc, name, tag, 0x8ae6cd, fonts.control, fonts.top)
		tag.L = tag.R
		tag.R = header.R - header.B
		msg := p.editor.displaySpan(max(5, int(float64(tag.R-tag.L)/unit*1.55)))
		if len(p.editor.text) == 0 && state.RawInput == "" {
			msg = "在这里试按"
		}
		if a.o.InstalledTSF {
			msg = "已连接当前输入区"
			if p.fault || a.tsf == nil {
				msg = "请选择音元拼音（56键触摸盘），并点入正文"
			}
		}
		if state.RawInput != "" {
			msg += "    " + state.RawInput
		}
		if a.touchMessage != "" {
			msg = a.touchMessage
		}
		nativeDrawCaption(dc, fourModeNames[a.previewMode()]+" · "+msg, tag, 0xf2f6f8, fonts.center, fonts.control)
	}
	if f.mode != wide56 && state.RawInput == "" {
		label := []string{"中文", "English"}[f.lang]
		if high {
			label += "   ·   Shift"
		}
		if a.o.InstalledTSF {
			nativeDrawCaption(dc, []string{"中", "英"}[f.lang], f.box(3.5, 0, 1.5, 1), 0x99b4b7, fonts.control, fonts.top)
		} else {
			nativeDrawCaption(dc, label, f.box(1, 0, 8, 1), 0x99b4b7, fonts.control, fonts.top)
		}
	}
	for i, k := range v.spec.Keys {
		if k.extra.idle && state.RawInput != "" {
			continue
		}
		b := nativeCapBox(a.nativeKeyBox(k), unit)
		face, ink := uint32(0x23292d), uint32(0xf6f7fa)
		if k.Layers != nil || k.Action.Value == "space" {
			face = 0x353b40
		}
		if k.extra.idle {
			face = 0x1f3032
			ink = 0xbaf3df
		}
		switch k.Action.Value {
		case "language", "symbols", "size", "settings":
			face = 0x214e4b
			ink = 0xaaffe7
		case "levelLock":
			if v.lock == "shiftLock" {
				face = 0xb94b13
			}
		case "ctrl":
			if ctrl {
				face = 0x426328
			}
		case "shiftLeft":
			if high {
				face = 0x426328
			}
		}
		if ctrl && k.extra.shortcut != "" {
			face = 0x246352
		}
		if k.Phase1 == "deferred" {
			ink = 0x889095
		}
		for _, g := range v.contacts {
			if g.key == i && !g.left {
				face = 0x3c716d
			}
		}
		if v.prefs.blue {
			switch face {
			case 0x23292d:
				face = 0x1e3554
			case 0x353b40:
				face = 0x2d4d73
			case 0x214e4b:
				face = 0x215b87
			case 0x1f3032:
				face = 0x19344f
			}
		}
		nativeDrawCap(dc, b, face, unit)
		if ctrl && k.extra.shortcut != "" {
			nativeDrawCaption(dc, k.extra.shortcut, b, 0xf6f7fa, fonts.center, fonts.control)
			continue
		}
		if k.Layers != nil {
			if f.mode == wide56 && !k.extra.idle {
				lo, hi := b, b
				lo.T = (b.B + b.T) / 2
				hi.B = lo.T
				hl, ll := fonts.control, fonts.center
				if high {
					hl, ll = ll, hl
				}
				if k.extra.up.Kind != "" {
					right := b
					right.L = b.L + (b.R-b.L)*63/100
					hi.R = right.L
					up := right
					up.B = hi.B
					s := "↑"
					if k.extra.down.Kind != "" {
						s += k.extra.up.Value
						lo.R = right.L
						if k.Layers["bottomLeft"].Action.Kind == "encode" {
							ll = fonts.control
							lo.R += int32(unit * .05)
						}
						right.T = lo.T
						nativeDrawCaption(dc, "↓"+k.extra.down.Value, right, 0x7dd3fc, fonts.top, fonts.top)
					}
					nativeDrawCaption(dc, s, up, 0xffce77, fonts.top, fonts.top)
				}
				a.fourLegend(dc, k.Layers["topLeft"], hi, 0xb2ff59, hl, fonts.top)
				a.fourLegend(dc, k.Layers["bottomLeft"], lo, ink, ll, fonts.control)
				if k.extra.home {
					line := rect{b.L + (b.R-b.L)/3, b.B - max(3, int32(unit*.05)), b.R - (b.R-b.L)/3, b.B - 1}
					fill(dc, line, nativeBGR(0xcbd4d6))
				}
			} else {
				l := k.Layers[v.layer(shift, false)]
				font := fonts.center
				if utf8.RuneCountInString(l.Legend) > 2 || k.extra.idle {
					font = fonts.control
				}
				if high && l.Legend != k.Layers["bottomLeft"].Legend {
					ink = 0xb2ff59
				}
				if f.mode == symbols48 && f.lang == 0 && strings.Contains(k.Legend, "\n") {
					ink = 0x9eebdb
				}
				a.fourLegend(dc, l, b, ink, font, fonts.top)
			}
			continue
		}
		label := k.Legend
		font := fonts.control
		if label == "Page Down" || label == "Page Up" {
			nativeDrawCaptionBlock(dc, strings.Replace(label, " ", "\n", 1), b, ink, fonts.top, a.font, true)
			continue
		}
		if f.mode == wide56 && k.extra.up.Kind != "" {
			hint := b
			hint.B = (b.B + b.T) / 2
			b.T = hint.B
			s := "↑ Esc"
			if k.Action.Value == "backspace" {
				s = "↑ Del"
			}
			nativeDrawCaption(dc, s, hint, 0xffce77, fonts.top, a.font)
		}
		if label == "⌧" {
			label = "×"
			font = fonts.center
		}
		if label == "⌨" {
			drawKeyboardSymbol(dc, b, ink)
			continue
		}
		if k.Action.Value == "candidateToggle" {
			drawCandidateToggle(dc, b, grid != nil)
			continue
		}
		if label == "⚙" {
			font = fonts.center
		}
		nativeDrawCaption(dc, label, b, ink, font, fonts.top)
	}
	if f.mode != wide56 && len(state.Candidates) > 0 {
		for _, box := range f.compactToggles() {
			b := nativeCapBox(box, unit)
			nativeDrawCap(dc, b, 0x214e4b, unit)
			drawCandidateToggle(dc, b, grid != nil)
		}
	}
	if grid != nil && !a.reviewing() {
		a.drawGrid(dc, grid)
		return
	}
	for i, c := range state.Candidates {
		b := a.nativeCandidateBox(i, len(state.Candidates))
		if b.R <= b.L {
			continue
		}
		fill(dc, rect{b.L + 1, b.T + 1, b.R - 1, b.B - 1}, nativeBGR(0x254744))
		size := b.B - b.T
		if f.mode != wide56 {
			size = min(size*2/3, (b.R-b.L-6)/int32(max(1, min(4, utf8.RuneCountInString(c.Text)))))
		}
		fonts.drawCandidate(dc, c.Text, b, v.prefs.candPx(max(10, size)))
	}
	for _, g := range v.contacts {
		if h := a.hold; h != nil && h.g == g && h.showDel && g.stamp == p.stamp() {
			a.drawFloatingKey(dc, g, "Del", g.forward)
		}
		if !g.popupReady() || g.stamp != p.stamp() {
			continue
		}
		if g.escPopup {
			a.drawFloatingKey(dc, g, "Esc", g.escHover)
			continue
		}
		for i, item := range g.popup {
			b := a.nativePopupBox(g, i)
			fill(dc, rect{b.L + 1, b.T + 1, b.R - 1, b.B - 1}, nativeBGR(0x53716e))
			nativeDrawCaption(dc, item.Value, b, 0xffffff, fonts.center, fonts.control)
		}
	}
	if a.reviewing() {
		c := f.reviewLayout()
		fill(dc, c.panel, nativeBGR(0x1c282b))
		caption := a.reviewCaption()
		nativeDrawCaption(dc, caption.title, c.title, 0xffd9a5, fonts.control, fonts.top)
		color := uint32(0x465255)
		if caption.ready {
			color = 0xa64510
		}
		fill(dc, c.confirm, nativeBGR(color))
		fill(dc, c.hide, nativeBGR(0x17695f))
		nativeDrawCaption(dc, caption.detail, c.detail, 0xffffff, fonts.control, fonts.top)
		nativeDrawCaption(dc, caption.label, c.confirm, 0xffffff, fonts.control, fonts.top)
		nativeDrawCaption(dc, "收起并保留暂停", c.hide, 0xffffff, fonts.control, fonts.top)
	} else if f.noBand && a.o.InstalledTSF && (a.touchMessage == tsffrontend.ErrNoTerminalCapability.Error() || a.touchMessage == tsffrontend.ErrNotExecuted.Error()) {
		bar := f.reviewStrip()
		fill(dc, bar, nativeBGR(0x1c282b))
		nativeDrawCaption(dc, a.touchMessage, bar, 0xffd9a5, fonts.control, fonts.top)
	} else if f.noBand && a.o.InstalledTSF && (p.fault || a.tsf == nil) {
		// Retiring the diagnostic band never conceals a disconnected state.
		bar := f.reviewStrip()
		fill(dc, bar, nativeBGR(0x1c282b))
		hint := "未连接 · 点音元收起，再点启用"
		if a.host != nil && a.host.unreleasedID != "" {
			hint = "已结算 · 请返回原正文完成释放，不重发"
		} else if a.tray != nil && a.tray.activationFailed {
			hint = "音元启用失败 · 请检查输入法是否已启用"
		}
		nativeDrawCaption(dc, hint, bar, 0xffd9a5, fonts.control, fonts.top)
	}
}

// Presentation only. The press and release paths independently recheck eligibility.
type reviewCaption struct {
	title, detail, label string
	ready                bool
}

func (a *ui) reviewCaption() reviewCaption {
	g := a.host
	action := g.lastAction
	if action == "" {
		action = "上次操作"
	}
	if len(g.recoveryID) >= 8 {
		action += " #" + g.recoveryID[:8]
	}
	c := reviewCaption{title: "输入已暂停，旧操作不会重发", detail: action, label: "等待终止证据"}
	switch {
	case g.legacyPending:
		c.label = "旧记录无法核验"
	case a.canContinue():
		c.detail += " · 已终止，请核对原文档"
		c.label, c.ready = "已核对，继续", true
	case g.pending == nil:
		c.label = "保护记录无法核验"
	case g.pending.running:
		c.label = "原操作仍在途"
	case g.pending.terminal && !g.inFlight:
		if !a.reviewReady() {
			c.label = "请回原文档核对"
		} else {
			c.label = "正在复核原操作"
		}
	case g.recoveryID == "" && !g.inFlight:
		c.label = "无可核验编号"
	}
	return c
}

// A small keyboard pictogram stays legible even on a half-unit control.
func drawKeyboardSymbol(dc uintptr, box rect, color uint32) {
	cx, cy := (box.L+box.R)/2, (box.T+box.B)/2
	u := max(1, min(box.R-box.L, box.B-box.T)/14)
	line := func(x, y, x2, y2 int32) { fill(dc, rect{cx + x*u, cy + y*u, cx + x2*u, cy + y2*u}, nativeBGR(color)) }
	line(-6, -4, 6, -3)
	line(-6, 3, 6, 4)
	line(-6, -3, -5, 3)
	line(5, -3, 6, 3)
	for x := int32(-4); x <= 4; x += 2 {
		line(x, -2, x+1, -1)
		line(x, 0, x+1, 1)
	}
	line(-3, 2, 3, 3)
}

func (f *fourBoards) reviewStrip() rect {
	if f.mode == wide56 {
		return f.candidateStrip()
	}
	return f.box(1, 0, 8, 1)
}
