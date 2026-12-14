//go:build windows && (amd64 || arm64)

package main

import (
	"math"
	"unicode/utf16"
	"unsafe"
)

type nativeCNFonts struct {
	sizes                       [4]int32
	center, control, top, glyph uintptr
	candidate                   map[int32]uintptr
}

func nativeCapFontSizes(unit float64) [4]int32 {
	px := func(ratio float64, ceiling int32) int32 {
		return max(9, min(ceiling, int32(math.Round(unit*ratio))))
	}
	// Size from vertical calibration only; horizontal widening never grows type.
	return [4]int32{px(.31, 46), px(.24, 36), px(.17, 25), px(.31, 46)}
}

func (f *nativeCNFonts) close() {
	for _, h := range []uintptr{f.center, f.control, f.top, f.glyph} {
		if h != 0 {
			G("DeleteObject").Call(h)
		}
	}
	for _, h := range f.candidate {
		G("DeleteObject").Call(h)
	}
	*f = nativeCNFonts{}
}

func (f *nativeCNFonts) ensure(unit float64) {
	sizes := nativeCapFontSizes(unit)
	if f.sizes == sizes {
		return
	}
	f.close()
	f.sizes = sizes
	makeFont := func(size int32, face string, weight uintptr) uintptr {
		h, _, _ := G("CreateFontW").Call(uintptr(-size), 0, 0, 0, weight, 0, 0, 0, 1, 0, 0, 5, 0, ptr(str(face)))
		return h
	}
	f.center = makeFont(sizes[0], "Segoe UI", 600)
	f.control = makeFont(sizes[1], "Segoe UI", 500)
	f.top = makeFont(sizes[2], "Segoe UI", 500)
	f.glyph = makeFont(sizes[3], "YinYuan", 400)
}

// The candidate row has its own font. Positive lfHeight requests the whole
// line cell, not just the em; the selected face/fallback can still differ,
// so measure the actual string before drawing. Width only controls ellipsis.
func (f *nativeCNFonts) drawCandidate(dc uintptr, label string, b rect, rowPx int32) {
	if label == "" {
		return
	}
	margin := max(int32(2), rowPx/16)
	b.L, b.R = b.L+4, b.R-4
	b.T, b.B = b.T+margin, b.B-margin
	if b.R <= b.L || b.B <= b.T {
		return
	}
	// Keep font size stable across the row's occasional one-pixel rounding.
	target := min(rowPx-2*margin, b.B-b.T)
	initial, _, _ := G("GetCurrentObject").Call(dc, 6) // OBJ_FONT
	defer G("SelectObject").Call(dc, initial)
	v := utf16.Encode([]rune(label))
	const single = uintptr(0x20) | drawTextNoPrefix
	for size := target; size >= 1; {
		h := f.candidate[size]
		if h == 0 {
			h, _, _ = G("CreateFontW").Call(uintptr(size), 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 5, 0, ptr(str("Microsoft YaHei UI")))
			if h == 0 {
				return
			}
			if f.candidate == nil {
				f.candidate = make(map[int32]uintptr)
			}
			f.candidate[size] = h
		}
		G("SelectObject").Call(dc, h)
		var m rect
		U("DrawTextW").Call(dc, uintptr(unsafe.Pointer(&v[0])), uintptr(len(v)), uintptr(unsafe.Pointer(&m)), single|0x400)
		if m.B > 0 && m.B <= target {
			G("SetTextColor").Call(dc, 0xffffff)
			text(dc, label, b, single|0x5|0x8000)
			return
		}
		if m.B <= 0 {
			return
		}
		size -= max(1, m.B-target)
	}
}

func nativeBGR(rgb uint32) uintptr {
	return uintptr((rgb&0xff)<<16 | rgb&0xff00 | (rgb>>16)&0xff)
}

func nativeCapBox(b rect, unit float64) rect {
	p := max(1, min(4, int32(math.Round(unit*.022))))
	return rect{b.L + p, b.T + p, b.R - p, b.B - p}
}

func nativeDrawCap(dc uintptr, b rect, rgb uint32, unit float64) {
	fill(dc, b, nativeBGR(rgb))
	shift := func(delta int) uintptr {
		var c uint32
		for s := 0; s < 24; s += 8 {
			c |= uint32(min(255, max(0, int((rgb>>s)&0xff)+delta))) << s
		}
		return nativeBGR(c)
	}
	edge := max(1, min(2, int32(math.Round(unit*.012))))
	light, shade := shift(12), shift(-12)
	fill(dc, rect{b.L, b.T, b.R, b.T + edge}, light)
	fill(dc, rect{b.L, b.T + edge, b.L + edge, b.B - edge}, light)
	fill(dc, rect{b.L, b.B - edge, b.R, b.B}, shade)
	fill(dc, rect{b.R - edge, b.T + edge, b.R, b.B - edge}, shade)
}

func nativeDrawCaption(dc uintptr, label string, b rect, rgb uint32, preferred, fallback uintptr) {
	nativeDrawCaptionBlock(dc, label, b, rgb, preferred, fallback, false)
}

func nativeDrawCaptionBlock(dc uintptr, label string, b rect, rgb uint32, preferred, fallback uintptr, stacked bool) {
	if label == "" {
		return
	}
	b.L, b.R = b.L+3, b.R-3
	flags := uintptr(0x25) | drawTextNoPrefix // centered single line
	if stacked {
		flags = 0x1 | drawTextNoPrefix // center each line; position the full block below
	}
	v := utf16.Encode([]rune(label))
	measure := func() rect {
		m := rect{}
		U("DrawTextW").Call(dc, uintptr(unsafe.Pointer(&v[0])), uintptr(len(v)), uintptr(unsafe.Pointer(&m)), (flags&^0x4)|0x400)
		return m
	}
	initial, _, _ := G("GetCurrentObject").Call(dc, 6) // OBJ_FONT
	defer G("SelectObject").Call(dc, initial)
	if preferred != 0 {
		G("SelectObject").Call(dc, preferred)
		m := measure()
		if m.R > b.R-b.L || m.B > b.B-b.T {
			if fallback != 0 {
				G("SelectObject").Call(dc, fallback)
			}
		}
	} else if fallback != 0 {
		G("SelectObject").Call(dc, fallback)
	}
	G("SetTextColor").Call(dc, nativeBGR(rgb))
	if stacked {
		b.T += max(0, (b.B-b.T-measure().B)/2)
	} else {
		flags |= 0x8000
	}
	text(dc, label, b, flags)
}
