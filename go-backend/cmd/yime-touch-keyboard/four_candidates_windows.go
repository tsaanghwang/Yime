//go:build windows && (amd64 || arm64)

package main

import (
	"fmt"
	"math"
	"unicode/utf8"

	"github.com/tsaanghwang/Yime/go-backend/input_methods/yime/engineapi"
)

type candidateReader interface {
	CandidatePage(string, uint64, int) (engineapi.State, error)
}

type gridItem struct {
	id, text string
	page     int
}

// The panel borrows space from the key rows, keeping the status row, both
// toggles and the bottom row (including Page Up/Down and Space) accessible.
type candidateGrid struct {
	stamp      previewStamp
	panel      rect
	cols, rows int
	offset     float64 // rows, fractional while dragging
	items      []gridItem
	next       int
	more       bool
	wheel      int
}

func (f *fourBoards) candidateStrip() rect {
	if f.mode == wide56 {
		return f.box(1.5, 0, 15, .5)
	}
	return f.box(1.8, 0, 6.4, 1)
}
func (f *fourBoards) compactToggles() [2]rect {
	return [2]rect{f.box(1, 0, .8, 1), f.box(8.2, 0, .8, 1)}
}

// Keep compact targets finger-sized. A horizontal swipe first reveals the
// remaining items of this engine page, then moves to the next one.
func (a *ui) compactRange() (int, int) {
	f, p := a.nativeCN.four, a.preview
	cs := p.snapshot.State.Candidates
	if f.stripStamp != p.stamp() {
		f.stripStamp, f.stripStart = p.stamp(), 0
	}
	count := 5
	for _, c := range cs {
		if utf8.RuneCountInString(c.Text) > 1 {
			count = 3
			break
		}
	}
	return f.stripStart, min(len(cs), f.stripStart+count)
}

func (a *ui) swipeCandidates(delta int) error {
	f, p := a.nativeCN.four, a.preview
	if f == nil || f.mode == wide56 {
		return p.page(delta)
	}
	clear(a.nativeCN.contacts)
	start, end := a.compactRange()
	if delta > 0 && end < len(p.snapshot.State.Candidates) {
		f.stripStart = end
		return nil
	}
	if delta < 0 && start > 0 {
		f.stripStart = 0
		_, count := a.compactRange()
		f.stripStart = max(0, start-count)
		return nil
	}
	previous := p.stamp()
	if err := p.page(delta); err != nil {
		return err
	}
	if delta < 0 && p.stamp() != previous {
		_, count := a.compactRange()
		if count > 0 {
			f.stripStart = (len(p.snapshot.State.Candidates) - 1) / count * count
		}
	}
	return nil
}

func drawCandidateToggle(dc uintptr, b rect, open bool) {
	x, y := (b.L+b.R)/2, (b.T+b.B)/2
	u := min(b.R-b.L, b.B-b.T)
	ink := nativeBGR(0xaaffe7)
	if !open {
		d := max(2, u/8)
		for i := int32(-1); i <= 1; i++ {
			left, top := x+i*(u/4)-d/2, y-d/2
			fill(dc, rect{left, top, left + d, top + d}, ink)
		}
		return
	}
	for i := int32(0); i <= u/4; i++ {
		top := y - u/6 + i*2/3
		for _, col := range []int32{x - i, x + i} {
			fill(dc, rect{col, top, col + 1, top + max(2, u/10)}, ink)
		}
	}
}
func (a *ui) currentGrid() *candidateGrid {
	f := a.nativeCN.four
	if f.grid != nil && (f.grid.stamp != a.preview.stamp() || !a.preview.candidatesEnabled()) {
		f.grid = nil
	}
	return f.grid
}

func (a *ui) toggleGrid() error {
	v, p := a.nativeCN, a.preview
	f := v.four
	clear(v.contacts)
	if a.currentGrid() != nil {
		f.grid = nil
		return nil
	}
	if len(p.snapshot.State.Candidates) == 0 || !p.candidatesEnabled() {
		return nil
	}
	grid := &candidateGrid{stamp: p.stamp(), panel: f.box(0, .5, 18, 4), cols: 3, rows: 6, more: true}
	if f.mode != wide56 {
		grid.panel = f.box(0, 1, 10, 5)
		grid.cols, grid.rows = 2, 5
	}
	if err := grid.scroll(p, 0); err != nil {
		return err
	}
	f.grid = grid
	return nil
}

// Only fetch pages needed by this viewport, with one row of lookahead.
// A large one-code result never needs to be materialized just to open it.
func (b *candidateGrid) scroll(p *preview, offset float64) error {
	if b.stamp != p.stamp() || !p.candidatesEnabled() {
		return fmt.Errorf("候选已更新")
	}
	offset = max(0., min(offset, b.offset+float64(b.rows)))
	want := (int(math.Ceil(offset)) + b.rows + 1) * b.cols
	for b.more && len(b.items) < want {
		state := p.snapshot.State
		if state.HasNext || state.HasPrevious {
			reader, ok := p.sessions.(candidateReader)
			if !ok {
				return fmt.Errorf("当前会话不支持展开候选")
			}
			var err error
			state, err = reader.CandidatePage(b.stamp.session, b.stamp.revision, b.next)
			if err != nil {
				return fmt.Errorf("无法读取候选，请收起后重新展开")
			}
		}
		if state.PageNumber != b.next || len(state.Candidates) == 0 || state.RawInput != p.snapshot.State.RawInput {
			return fmt.Errorf("候选页已更新")
		}
		for _, c := range state.Candidates {
			b.items = append(b.items, gridItem{c.ID, c.Text, b.next})
		}
		b.next++
		b.more = state.HasNext
	}
	b.offset = min(offset, float64(max(0, b.totalRows()-b.rows)))
	return nil
}

func (b *candidateGrid) totalRows() int { return (len(b.items) + b.cols - 1) / b.cols }
func (b *candidateGrid) first() int     { return int(b.offset) * b.cols }
func (b *candidateGrid) limit() int {
	return min(len(b.items), (int(math.Ceil(b.offset))+b.rows)*b.cols)
}
func (b *candidateGrid) rowHeight() float64 { return float64(b.panel.B-b.panel.T) / float64(b.rows) }
func (b *candidateGrid) cell(i int) rect {
	x := func(c int) int32 { return b.panel.L + (b.panel.R-b.panel.L)*int32(c)/int32(b.cols) }
	y := func(r int) int32 { return b.panel.T + int32(math.Round((float64(r)-b.offset)*b.rowHeight())) }
	return rect{x(i % b.cols), y(i / b.cols), x(i%b.cols + 1), y(i/b.cols + 1)}
}

func (a *ui) gridDown(g *nativeCNContact, x, y int32) bool {
	v, p := a.nativeCN, a.preview
	f := v.four
	b := a.currentGrid()
	if f.mode != wide56 && len(p.snapshot.State.Candidates) > 0 && p.candidatesEnabled() {
		for _, box := range f.compactToggles() {
			if inside(box, x, y) {
				g.toggle = true
				g.area = box
				return true
			}
		}
	}
	if b == nil || !inside(b.panel, x, y) {
		return false
	}
	g.grid, g.startRow, g.area = b, b.offset, b.panel
	for i := b.first(); i < b.limit(); i++ {
		box := b.cell(i)
		if inside(box, x, y) {
			g.candidate, g.area = i, box
			break
		}
	}
	// Empty cells still own the contact; no hidden key can receive it.
	return true
}

func (a *ui) gridMove(g *nativeCNContact, x, y int32) {
	b := g.grid
	wasLeft := g.left
	if b != a.currentGrid() {
		g.left = true
		return
	}
	dx, dy := float64(x-g.x), float64(y-g.y)
	if !inside(g.area, x, y) || math.Hypot(dx, dy) > 7 {
		g.left = true
	}
	if !g.left || math.Abs(dy) <= 7 && !g.moved {
		if g.left != wasLeft {
			a.invalidate()
		}
		return
	}
	g.moved = true
	oldOffset := b.offset
	if err := b.scroll(a.preview, g.startRow-dy/b.rowHeight()); err != nil {
		a.nativeCN.four.grid = nil
		a.nativeError(err)
	}
	if wasLeft != g.left || oldOffset != b.offset || a.nativeCN.four.grid != b {
		a.invalidate()
	}
}

func (a *ui) scrollGrid(rows int) error {
	b := a.currentGrid()
	if b == nil {
		return nil
	}
	clear(a.nativeCN.contacts)
	defer a.invalidate()
	return b.scroll(a.preview, math.Round(b.offset)+float64(rows))
}

func (a *ui) gridWheel(delta int, x, y int32) bool {
	if a.nativeCN == nil || a.nativeCN.four == nil || a.hostBusy || a.autoMinimized {
		return false
	}
	b := a.currentGrid()
	if b == nil || !inside(b.panel, x, y) {
		return false
	}
	b.wheel += delta
	if ticks := b.wheel / 120; ticks != 0 {
		b.wheel %= 120
		a.nativeError(a.scrollGrid(-ticks * 2))
	}
	return true
}

// Only a validated tap or explicit confirmation can advance the live engine.
// Use the owning page and verify both ID and text before the normal selection.
func (a *ui) chooseGrid(b *candidateGrid, i int) error {
	p := a.preview
	if b == nil || a.currentGrid() != b || i < 0 || i >= len(b.items) {
		return fmt.Errorf("候选已更新，请重新点选")
	}
	item, raw := b.items[i], p.snapshot.State.RawInput
	a.nativeCN.four.grid = nil
	clear(a.nativeCN.contacts)
	for p.snapshot.State.PageNumber != item.page {
		page := p.snapshot.State.PageNumber
		delta := 1
		if item.page < page {
			delta = -1
		}
		if err := p.page(delta); err != nil {
			return err
		}
		if p.snapshot.State.RawInput != raw || p.snapshot.State.PageNumber != page+delta {
			return fmt.Errorf("候选页已更新")
		}
	}
	for j, c := range p.snapshot.State.Candidates {
		if c.ID == item.id && c.Text == item.text {
			return p.selectCandidate(p.candidate(j))
		}
	}
	return fmt.Errorf("候选已更新，请重新点选")
}

func (a *ui) drawGrid(dc uintptr, b *candidateGrid) {
	fonts := &a.nativeCN.fonts
	strip := a.nativeCN.four.candidateStrip()
	label := fmt.Sprintf("候选 %d–%d", b.first()+1, b.limit())
	if b.more {
		label += "   ·   上下滑动"
	} else {
		label += fmt.Sprintf("   /   %d", len(b.items))
	}
	nativeDrawCaption(dc, label, strip, 0x99b4b7, fonts.control, fonts.top)
	fill(dc, b.panel, nativeBGR(0x101b20))
	saved, _, _ := G("SaveDC").Call(dc)
	if saved == 0 {
		return
	}
	defer G("RestoreDC").Call(dc, saved)
	box := b.panel
	if ok, _, _ := G("IntersectClipRect").Call(dc, uintptr(box.L), uintptr(box.T), uintptr(box.R), uintptr(box.B)); ok == 0 {
		return
	}
	for i := b.first(); i < b.limit(); i++ {
		cell := b.cell(i)
		face := 0x254744
		if i == b.first() {
			face = 0x256259
		}
		for _, g := range a.nativeCN.contacts {
			if g.grid == b && g.candidate == i && !g.left {
				face = 0x368678
			}
		}
		fill(dc, rect{cell.L + 1, cell.T + 1, cell.R - 1, cell.B - 1}, nativeBGR(uint32(face)))
		fonts.drawCandidate(dc, b.items[i].text, cell, a.nativeCN.prefs.candPx(int32(b.rowHeight()*.82)))
	}
	if b.totalRows() > b.rows {
		// The track reflects the loaded range. More pages are fetched at the tail.
		step := float64(box.B-box.T) / float64(b.totalRows())
		top := box.T + int32(step*b.offset)
		height := max(4, int32(step*float64(b.rows)))
		top = min(top, box.B-height)
		fill(dc, rect{box.R - max(3, int32(b.rowHeight()/14)), top, box.R, top + height}, nativeBGR(0x86e4c4))
	}
}
