//go:build windows && (amd64 || arm64)

package main

import (
	"fmt"
	"math"
	"strings"
)

// Inside the existing non-activating keyboard window. No host mutation on this page.
type fourPreferences struct {
	developer          bool
	installedFour      bool
	section            int
	quiet              bool
	delta              [2]int
	symbols, pad       bool
	note, digits       string
	info, tip          int
	base               float64
	initialized        bool
	open               bool
	page, face, cand   int
	blue, ruler        bool
	bounds             rect
	key                int
	id                 uint32
	epoch, gen, follow uint64
	target             hostTarget
	block              bool
}

var fourPrefKeys = []string{"back", "symbols26", "ids26", "developer", "variable", "full", "shorthand", "cn", "en", "lock"}
var fourModeNames = map[string]string{"variable": "变长码", "full": "全码", "shorthand": "简码"}

func (a *ui) fourPrefAllowed() bool {
	if a.host == nil || a.follow == nil || a.hostBusy || a.autoMinimized || !a.autoFocusAllowed() || a.hasLocalInput() || len(a.preview.snapshot.State.Candidates) != 0 || a.preview.snapshot.SymbolChoice {
		return false
	}
	if a.reviewing() {
		return a.reviewReady() && a.review.target == a.host.reviewTarget
	}
	return !a.preview.fault && a.tsf != nil && a.host.valid(a.host.ticket())
}

var fourPrefTabs = []string{"输入显示", "外观声音", "诊断帮助", "尺寸设置"}
var fourPrefStyle = []string{"back", "graphite", "ocean", "sound", "fontS", "fontM", "fontL", "candS", "candM", "candL"}
var fourPrefInfo = []string{"back", "latest", "ruler", "help", "", "", "", "", "", ""}

func (m *fourPreferences) cmd(i int) string {
	if i >= 10 {
		if i >= 14 {
			if m.pad && m.page == 3 {
				return calibrationActions[i-14]
			}
			return ""
		}
		return []string{"input", "style", "info", "display"}[i-10]
	}
	if m.page == 0 && m.installedFour && i == 3 {
		return "reviewHelp"
	}
	if m.page == 0 && m.developer && !m.installedFour {
		return [10]string{"back", "quiet", "exitdev"}[i]
	}
	if m.page == 3 {
		if i > 0 && m.pad {
			return ""
		}
		if i < 4 {
			return []string{"back", "zoomTab", "fitTab", "physicalTab"}[i]
		}
		return [3][6]string{{"minus", "reset", "plus", "", "", ""}, {"large", "small", "width", "", "", ""}, {"measure", "physicalReset", "ref", "", "", ""}}[m.section][i-4]
	}
	if m.page == 1 {
		return fourPrefStyle[i]
	}
	if m.page == 2 {
		return fourPrefInfo[i]
	}
	return fourPrefKeys[i]
}
func (m *fourPreferences) box(i int) rect {
	if m.cmd(i) == "" {
		return rect{}
	}
	w, h := m.bounds.R, m.bounds.B
	if i == 0 {
		return rect{w * 76 / 100, h / 40, w * 98 / 100, h * 16 / 100}
	}
	if i >= 10 {
		if i >= 14 {
			j := int32(i - 14)
			x, y := w*(26+14*(j%5))/100, h*(38+14*(j/5))/100
			return rect{x, y, x + w*13/100, y + h*13/100}
		}
		y := int32(19 + 15*(i-10))
		return rect{w / 50, h * y / 100, w * 23 / 100, h * (y + 14) / 100}
	}
	col, row := int32((i-1)%3), int32((i-1)/3)
	x, y := w*(26+24*col)/100, h*(22+21*row)/100
	return rect{x, y, x + w*23/100, y + h*14/100}
}
func (a *ui) fourStyleChoice(k string) bool {
	m := &a.nativeCN.prefs
	for i, s := range []string{"fontS", "fontM", "fontL"} {
		if k == s {
			m.face = i
			return true
		}
	}
	for i, s := range []string{"candS", "candM", "candL"} {
		if k == s {
			m.cand = i
			return true
		}
	}
	switch k {
	case "graphite", "ocean":
		m.blue = k == "ocean"
	case "sound":
		if a.o.KeySound == "click" {
			a.o.KeySound = "off"
			a.stopKeySound()
		} else {
			a.o.KeySound = "click"
			a.clickFeedback()
		}
	case "fit":
		f := a.nativeCN.four
		if f.mode == wide56 {
			a.o.NativeCNWide = true
		} else {
			f.enlarged = true
		}
		if a.h == 0 {
			a.fourGeometry()
		} else if !a.resize() {
			m.note = "未能调整键盘尺寸"
		}
	default:
		return false
	}
	return true
}
func (m *fourPreferences) candPx(px int32) int32 { return max(8, px*int32(80+10*m.cand)/100) }
func (a *ui) fourPrefDraw(dc uintptr, b rect) {
	v := a.nativeCN
	f := v.four
	m := &v.prefs
	m.bounds = b
	w, h := b.R, b.B
	bg, panel, accent, muted := uint32(0x111b20), uint32(0x24343a), uint32(0x85e9ce), uint32(0xb1c6c9)
	if m.blue {
		bg = 0x101d35
		panel = 0x223c62
		accent = 0x92d7ff
		muted = 0xc1d4ee
	}
	paint := func(r rect, c uint32) { fill(dc, r, nativeBGR(c)) }
	label := func(s string, r rect, c uint32) { nativeDrawCaption(dc, s, r, c, v.fonts.control, v.fonts.top) }
	paint(b, bg)
	paint(rect{0, 0, w * 24 / 100, h}, panel)
	label("音元拼音", rect{0, 0, w * 24 / 100, h * 18 / 100}, accent)
	label("设置  /  "+fourPrefTabs[m.page], rect{w / 4, 0, w * 72 / 100, h * 18 / 100}, 0xf5f8fa)
	paint(rect{w / 4, h * 18 / 100, w, h*18/100 + 2}, panel)
	can := a.fourPrefAllowed()
	for i, s := range fourPrefTabs {
		r := m.box(10 + i)
		c := muted
		if i == m.page {
			paint(r, bg)
			paint(rect{r.L, r.T, r.L + w/300 + 1, r.B}, accent)
			c = accent
		}
		label(s, r, c)
	}
	lg := f.mode == wide56
	size := "适应屏宽"
	wide := a.o.NativeCNWide
	if !lg {
		wide = f.enlarged
		size = "放大小盘"
	}
	if wide {
		if lg {
			size = "默认宽度"
		} else {
			size = "默认小盘"
		}
	}
	mode := a.previewMode()
	locked := v.lock == "shiftLock"
	lock := "Shift 关"
	if locked {
		lock = "Shift 锁定"
	}
	active := []bool{false, m.symbols, !m.symbols, false, mode == "variable", mode == "full", mode == "shorthand", f.lang == 0, f.lang == 1, locked}
	names := []string{"返回键盘", "音元字形", "音元编号", "开发者选项", "变长码", "全码", "简码", "中文", "英文", lock}
	if m.page == 1 {
		sound := "按键音关"
		on := a.o.KeySound == "click"
		if on {
			sound = "按键音开"
			if a.soundUnavailable {
				sound = "音频不可用"
			}
		}
		names = []string{"返回键盘", "石墨", "深蓝", sound, "键面小", "键面中", "键面大", "候选小", "候选中", "候选大"}
		active = []bool{false, !m.blue, m.blue, on, m.face == 0, m.face == 1, m.face == 2, m.cand == 0, m.cand == 1, m.cand == 2}
	}
	if m.page == 2 {
		names = []string{"返回键盘", "最近诊断", "参考尺", "操作帮助"}
		active = []bool{false, m.info == 0, m.info == 1, m.info == 2}
		line := func(s string, y int32) { label(s, rect{w / 4, h * y / 100, w, h * (y + 12) / 100}, muted) }
		switch m.info {
		case 0:
			latest := "暂无交付结果"
			if a.host.lastAction != "" {
				latest = a.host.lastAction + " · " + a.host.lastOutcome
			}
			line(latest, 39)
			if a.reviewing() {
				line(a.reviewCaption().label, 52)
			} else {
				line("上次回执不代表正文结果", 52)
			}
			line(a.host.unknownSummary(), 65)
		case 1:
			n := a.fourRuler(dc, w, h, h*52/100, accent)
			line(fmt.Sprintf("参考长度 %d mm", n), 54)
			line("尺寸设置 → 物理校准", 66)
		case 2:
			tips := [][]string{{"核对与恢复", "等待操作终止，再核对原文档", "收起后仍暂停，旧操作不会重发"}, {"字形与编号", "没有配套字形时保留编号", "只改键帽，编码不变"}, {"尺寸设置", "用直尺量取 100 mm 参考线", "实测修正标尺，缩放只改键盘"}}
			for j, s := range tips[m.tip] {
				line(s, 38+int32(j)*13)
			}
			names[3] = fmt.Sprintf("帮助 %d/3 ›", m.tip+1)
		}
	}
	if m.page == 3 {
		if m.pad {
			a.fourRuler(dc, w, h, h*26/100, accent)
			text := "100 mm 实测 " + m.digits + " mm"
			if m.note != "" {
				text = m.note
			}
			label(text, rect{w / 4, h * 27 / 100, w, h * 37 / 100}, accent)
			for j, s := range []string{"7", "8", "9", "4", "5", "6", "1", "2", "3", ".", "0", "退格", "取消", "清空", "应用"} {
				r := m.box(14 + j)
				paint(r, panel)
				label(s, r, muted)
			}
			names = names[:1]
		} else {
			if m.base == 0 {
				m.base = a.ppm
			}
			idx := 0
			if !lg {
				idx = 1
			}
			names = []string{"返回键盘", "键盘缩放", "屏幕适配", "物理校准"}
			active = []bool{false, m.section == 0, m.section == 1, m.section == 2, false, false, false}
			hint := ""
			switch m.section {
			case 0:
				names = append(names, "−1%", "还原缩放", "+1%")
				hint = "按当前盘微调，保留适配与校准"
			case 1:
				names = append(names, "大键盘", "小键盘", size)
				active[4], active[5], active[6] = lg, !lg, wide
				hint = "宽屏仅拉宽，窄屏等比缩小"
				if !lg {
					hint = "小盘单独放大，保留大盘设置"
				}
			case 2:
				names = append(names, "实测校准", "还原校准", "参考尺")
				hint = "量取 100 mm 线，输入实际长度"
			}
			if m.note != "" {
				hint = m.note
			}
			line := fmt.Sprintf("缩放 %d%% · %s · 校准 %.1f%%", 100+m.delta[idx], map[bool]string{true: "已适配", false: "默认宽"}[wide], 100*a.ppm/m.base)
			label(line, rect{w / 4, h * 58 / 100, w, h * 69 / 100}, accent)
			label(hint, rect{w / 4, h * 69 / 100, w, h * 81 / 100}, muted)
		}
	}

	if m.page == 0 && m.installedFour {
		names[3] = "核对帮助"
	} else if m.page == 0 && m.developer {
		names = []string{"返回键盘", map[bool]string{true: "显示状态栏 · 关", false: "显示状态栏 · 开"}[m.quiet], "返回设置"}
		active = []bool{false, !m.quiet, false}
		label("开发者选项", rect{w / 4, h * 39 / 100, w, h * 51 / 100}, accent)
		label("关闭后按住齿轮拖动，轻点打开设置", rect{w / 4, h * 51 / 100, w, h * 64 / 100}, 0xe2edf3)
		label(size+" · "+[]string{"中文", "英文"}[f.lang]+" · "+fourModeNames[mode]+" · "+lock, rect{w / 4, h * 65 / 100, w, h * 78 / 100}, 0xe2edf3)
	}
	for i, s := range names {
		r := m.box(i)
		c, t := panel, uint32(0xf0f6fa)
		if active[i] {
			c = accent
			t = bg
		}
		if i == 0 {
			c = 0x325275
		} else if !can && m.page != 2 && m.cmd(i) != "quiet" && m.cmd(i) != "reviewHelp" {
			t = muted
			c = panel
			if active[i] {
				t = accent
			}
		}
		paint(r, c)
		if m.key == i+1 {
			paint(rect{r.L, r.B - 4, r.R, r.B}, accent)
		}
		label(s, r, t)
	}
	state := "检查连接中"
	c := uint32(0xffc582)
	if a.reviewing() {
		state = "待核对 · 只读"
		if can {
			state = "待核对 · 已选" + fourModeNames[mode] + " · 核对后加载"
		}
	} else if can {
		state = "已连接 · 已加载" + fourModeNames[a.preview.mode] + " · 无组码"
		c = accent
	}
	paint(rect{0, h * 82 / 100, w, h}, bg)
	label(state, rect{0, h * 82 / 100, w, h}, c)
}

func (a *ui) fourPrefDown(id uint32, x, y int32) {
	m := &a.nativeCN.prefs
	if m.key != 0 || a.hostBusy || a.follow == nil {
		m.key = 0
		return
	}
	for i := 0; i < 29; i++ {
		if inside(m.box(i), x, y) {
			k := m.cmd(i)
			if k == "" {
				return
			}
			if i != 0 && (i < 10 || i >= 14) && m.page != 2 && !(m.page == 3 && i <= 3) && k != "quiet" && k != "reviewHelp" && k != "developer" && k != "exitdev" && k != "ref" && k != "measure:cancel" && !a.fourPrefAllowed() {
				return
			}
			m.id = id
			m.key = i + 1
			m.target = a.host.current()
			m.epoch = a.host.epoch
			m.gen = a.cancelGeneration
			m.follow = a.follow.generation
			m.block = a.host.blocked
			a.invalidate()
			return
		}
	}
}
func (a *ui) fourPrefUp(id uint32, x, y int32) {
	v := a.nativeCN
	f := v.four
	m := &v.prefs
	i := m.key - 1
	m.key = 0
	if i < 0 || m.id != id || !inside(m.box(i), x, y) || a.hostBusy || a.autoMinimized || a.follow == nil || m.gen != a.cancelGeneration || m.follow != a.follow.generation || m.epoch != a.host.epoch || m.target != a.host.current() || m.block != a.host.blocked {
		return
	}
	k := m.cmd(i)
	defer a.invalidate()
	if i == 0 {
		m.developer = false
		m.open = false
		m.pad = false
		m.digits = ""
		a.review.pressed = false
		return
	}
	if i >= 10 && i < 14 {
		m.developer = false
		m.page = i - 10
		m.pad = false
		m.digits = ""
		m.note = ""
		m.info = 0
		m.ruler = false
		return
	}
	if m.page == 2 {
		m.ruler = k == "ruler"
		if k == "help" && m.info == 2 {
			m.tip = (m.tip + 1) % 3
		} else {
			m.tip = 0
		}
		m.info = i - 1
		return
	}
	if m.page == 3 && i >= 1 && i <= 3 {
		m.section = i - 1
		m.note = ""
		return
	}
	if k == "reviewHelp" {
		m.page, m.info, m.tip, m.ruler = 2, 2, 0, false
		return
	}
	if k == "ref" {
		m.page = 2
		m.info = 1
		m.ruler = true
		return
	}
	if k == "developer" || k == "exitdev" {
		m.developer = k == "developer"
		return
	}
	if !a.fourPrefAllowed() && k != "quiet" && k != "measure:cancel" {
		return
	}
	if k == "quiet" {
		m.quiet = !m.quiet
		f.noBand = m.quiet
		a.review.button = rect{}
		if a.h == 0 {
			a.fourGeometry()
		} else if !a.resize() {
			m.quiet = !m.quiet
			f.noBand = m.quiet
			a.resize()
		}
		return
	}
	if k == "minus" || k == "plus" || k == "reset" || k == "width" {
		a.fourAdjustWidth(k)
		return
	}
	if k == "symbols26" || k == "ids26" || m.page == 3 && k != "large" && k != "small" && k != "width" {
		if k == "symbols26" || k == "ids26" {
			m.symbols = k == "symbols26"
			if m.symbols && len(a.glyphs) == 0 {
				m.note = "没有配套字形，保留编号"
			}
			m.note = ""
			return
		}
		m.fourCalibrate(a, k)
		return
	}
	if a.fourStyleChoice(k) {
		return
	}
	switch k {
	case "variable", "full", "shorthand":
		if k != a.previewMode() {
			a.preferredHostMode = k
			if !a.host.blocked {
				a.loseHostFocus("编码切换，重新连接")
			}
		}
	case "lock":
		if v.lock == "shiftLock" {
			v.lock = "unlocked"
		} else {
			v.lock = "shiftLock"
		}
	default:
		m.note = ""
		mode, lang := f.mode, f.lang
		switch k {
		case "large":
			mode = wide56
		case "small":
			mode = compact48
		case "cn":
			lang = 0
		case "en":
			lang = 1
		case "width":
			if mode == wide56 {
				a.o.NativeCNWide = !a.o.NativeCNWide
			} else {
				f.enlarged = !f.enlarged
			}
		}
		v.selectBoard(mode, lang)
		m.bounds = rect{}
		if a.h == 0 {
			a.fourGeometry()
		} else if !a.resize() {
			m.note = "未能调整键盘尺寸"
		}
	}
}

func (a *ui) fourLegend(dc uintptr, l nativeCNLayer, b rect, c uint32, font, small uintptr) {
	if a.nativeCN.prefs.symbols && l.Action.Kind == "encode" && a.glyphs[l.Action.Value] != "" {
		nativeDrawCaption(dc, a.glyphs[l.Action.Value], b, c, a.nativeCN.fonts.glyph, a.nativeCN.fonts.glyph)
		return
	}
	nativeDrawCaption(dc, l.Legend, b, c, font, small)
}
func (m *fourPreferences) fourCalibrate(a *ui, k string) bool {
	if m.base == 0 {
		m.base = a.ppm
	}
	ppm := a.ppm
	m.note = ""
	switch k {
	case "minus":
		ppm -= m.base * .01
	case "plus":
		ppm += m.base * .01
	case "physicalReset":
		ppm = m.base
	case "measure":
		if int32(100*a.ppm) > m.bounds.R*68/100 {
			m.note = "请先切到大键盘"
			return false
		}
		m.pad = true
		m.digits = ""
		return true
	case "measure:apply":
		p, e := measuredPPM(ppm, m.digits)
		if e != nil {
			m.note = "请填实测毫米"
			return false
		}
		ppm = p
	case "measure:cancel":
		m.pad = false
		m.digits = ""
		return true
	case "measure:clear":
		m.digits = ""
		return true
	case "measure:back":
		if len(m.digits) > 0 {
			m.digits = m.digits[:len(m.digits)-1]
		}
		return true
	default:
		s := strings.TrimPrefix(k, "measure:")
		if len(s) != 1 || !strings.Contains("0123456789.", s) || len(m.digits) >= 7 || s == "." && strings.Contains(m.digits, ".") {
			return false
		}
		m.digits += s
		return true
	}
	if !(ppm >= .8*m.base && ppm <= 1.2*m.base) {
		m.note = "超出试用范围 80%–120%"
		return false
	}
	old := a.ppm
	a.ppm = ppm
	if a.h != 0 && !a.resize() {
		a.ppm = old
		a.resize()
		m.note = "未应用，已还原"
		return false
	}
	m.pad = false
	m.digits = ""
	return true
}
func (a *ui) fourRuler(dc uintptr, w, h, y int32, c uint32) int32 {
	n := int32(100)
	for int32(float64(n)*a.ppm) > w*68/100 && n > 1 {
		n /= 2
	}
	x := w*62/100 - int32(math.Round(float64(n)*a.ppm))/2
	for j := int32(0); j <= n; j++ {
		xx := x + int32(math.Round(float64(j)*a.ppm))
		l := h / 50
		if j%5 == 0 {
			l *= 2
		}
		if j%10 == 0 {
			l += h / 60
		}
		fill(dc, rect{xx, y - l, xx + 2, y}, nativeBGR(c))
	}
	fill(dc, rect{x, y, x + int32(math.Round(float64(n)*a.ppm)), y + 2}, nativeBGR(c))
	return n
}

func (a *ui) fourAdjustWidth(k string) bool {
	v := a.nativeCN
	m := &v.prefs
	f := v.four
	idx := 0
	fit := &a.o.NativeCNWide
	if f.mode != wide56 {
		idx = 1
		fit = &f.enlarged
	}
	old, d := *fit, m.delta[idx]
	w, h, _ := a.fourGeometry()
	m.note = ""
	switch k {
	case "width":
		*fit = !old
	case "reset":
		m.delta[idx] = 0
	case "plus":
		m.delta[idx]++
	case "minus":
		m.delta[idx]--
	default:
		return false
	}
	undo := func() { *fit = old; m.delta[idx] = d; a.fourGeometry() }
	if m.delta[idx] < -20 || m.delta[idx] > 20 {
		undo()
		m.note = "微调上限"
		return false
	}
	nw, nh, _ := a.fourGeometry()
	if (k == "plus" || k == "minus") && w == nw && h == nh {
		undo()
		m.note = "已到边界"
		return false
	}
	if a.h != 0 && !a.resize() {
		undo()
		a.resize()
		m.note = "已回退"
		return false
	}
	return true
}

func (f *fourBoards) pullGear(dx, dy int32) bool {
	return f.noBand && math.Hypot(float64(dx), float64(dy)) >= math.Max(8, f.unitY*.18)
}
