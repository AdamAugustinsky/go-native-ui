package ui

import (
	"math"
	"math/bits"

	"gonativeui/gpu"
	"gonativeui/text"
)

// glyphLines keeps the lines of text drawn lately with every glyph resolved:
// where its ink starts, its texels and its texture. A line drawn again with
// its pen at the same x (a still frame, a list that scrolls down) copies them
// instead of looking every glyph up in the atlas, which saves some 200
// instructions a glyph and a fifth of a frame full of text. Lines are found by
// what they show, not by box.
//
// Entries hold for one atlas generation; begin drops them when it changed.
type glyphLines struct {
	slots []glyphLine // open addressing, a power of two; n == 0 is empty
	cells []glyphCell // the lines' glyphs with ink; never grows during a frame
	used  int         // slots in use
	gen   uint32      // the atlas generation of the entries
	// lines and glyphs (with ink) drawn this frame, and how many frames in a
	// row needed a quarter of the room or less
	lines, drawn, low int
}

// lineKey names the glyphs of a line of text: a run's, or some of a
// paragraph's (a line, or the part of one that is drawn alike).
type lineKey struct {
	ref, gen uint32
	first    uint32 // 0 for a run, 1 + the first glyph for a paragraph
	glyphs   uint32 // how many: the same line may be drawn whole or in parts
}

func runLine(r text.RunRef, gen uint32, v *text.RunView) lineKey {
	return lineKey{ref: uint32(r), gen: gen, glyphs: uint32(len(v.Glyphs))}
}

func paraLine(p text.ParaRef, gen, g0, g1 uint32) lineKey {
	return lineKey{ref: uint32(p), gen: gen, first: 1 + g0, glyphs: g1 - g0}
}

type glyphLine struct {
	lineKey
	x      float32 // the pen, exactly: the glyphs' quarter pixels depend on it
	off, n uint32  // in cells
	smooth uint8
}

type glyphCell struct {
	x          float32 // the ink's left edge on the screen
	up         float32 // the ink's top edge above the baseline
	u, v, w, h uint16  // texels
	tex        gpu.TextureID
	mode       gpu.Mode
}

const (
	minLineSlots = 256
	// minLineCells holds twice what a phone-sized window full of text draws
	// (900 to 1250 glyphs, 480×800 points of chat). With less, such a window
	// would grow its cells at some later frame, whenever a denser screen came.
	minLineCells = 4096
)

func (g *glyphLines) drop() {
	clear(g.slots)
	g.cells, g.used = g.cells[:0], 0
}

// begin starts an emit attempt against atlas generation gen. It makes room
// for twice what the last frame drew, so that a scroll refills the cells about
// once a screen, and gives a peak back only after a minute of frames of low
// use: given back sooner, a window that goes between a busy and a quiet layout
// would allocate at every turn.
func (g *glyphLines) begin(gen uint32) {
	slots, cells := max(minLineSlots, 3*g.lines), max(minLineCells, 2*g.drawn)
	if slots <= len(g.slots)/4 || cells <= cap(g.cells)/4 {
		g.low++
	} else {
		g.low = 0
	}
	if slots > len(g.slots) || cells > cap(g.cells) || g.low >= 3600 {
		g.low = 0
		if n := pow2(slots); n != len(g.slots) {
			g.slots = make([]glyphLine, n)
		}
		if n := pow2(cells); n != cap(g.cells) {
			g.cells = make([]glyphCell, 0, n)
		}
		g.drop()
	}
	// A slot in three stays empty: it ends the probes.
	if gen != g.gen || g.used+g.lines > len(g.slots)*2/3 || len(g.cells)+g.drawn > cap(g.cells) {
		g.drop()
	}
	g.gen, g.lines, g.drawn = gen, 0, 0
}

func pow2(n int) int { return 1 << bits.Len(uint(n-1)) }

// slot is the slot of line k at pen x drawn with smooth, or the empty one where it goes.
func (g *glyphLines) slot(k lineKey, x float32, smooth uint8) *glyphLine {
	h := (uint64(k.ref)<<32 | uint64(math.Float32bits(x))) * 0x9E3779B97F4A7C15
	h ^= uint64(k.first) * 0xC2B2AE3D27D4EB4F
	mask := len(g.slots) - 1
	for i := int(h>>40) & mask; ; i = (i + 1) & mask {
		if s := &g.slots[i]; s.n == 0 || s.lineKey == k && s.x == x && s.smooth == smooth {
			return s
		}
	}
}

// emitLine draws the glyphs v of the line of text k with the pen starting at
// (x, baseline). Quads outside the clip are dropped.
func (c *Context) emitLine(l *gpu.DrawList, b *box, k lineKey, v text.RunView, x, baseline float32, tclip [4]float32, fade [2]float32, col uint32) {
	g := &c.glyphLines
	if c.finalPass || len(g.slots) == 0 { // the last attempt watches the atlas glyph by glyph
		c.emitGlyphs(l, b, v, x, baseline, tclip, fade, col)
		return
	}
	var smooth uint8
	if b.flags&NoFontSmoothing == 0 && !c.Theme.NoFontSmoothing {
		smooth = text.SmoothLevel(col)
	}
	g.lines++
	s := g.slot(k, x, smooth)
	if s.n == 0 && !c.resolveLine(s, k, v, x, smooth) {
		c.emitGlyphs(l, b, v, x, baseline, tclip, fade, col)
		return
	}
	cells := g.cells[s.off : s.off+s.n]
	g.drawn += len(cells)
	fade = fadeOf(fade, c.emitFade)

	n := len(l.Quads)
	for cap(l.Quads)-n < len(cells) {
		l.Quads = append(l.Quads[:cap(l.Quads)], gpu.Quad{})
	}
	quads := l.Quads[n : n+len(cells)]
	w := 0
	for i := range cells {
		e := &cells[i]
		gw, gh := float32(e.w), float32(e.h)
		x0, y0 := e.x, baseline-e.up
		x1, y1 := x0+gw, y0+gh
		if x1 <= tclip[0] || x0 >= tclip[2] || y1 <= tclip[1] || y0 >= tclip[3] {
			continue
		}
		q := &quads[w]
		w++
		q.Rect[0], q.Rect[1], q.Rect[2], q.Rect[3] = x0, y0, x1, y1
		q.Clip = tclip
		u, v := float32(e.u), float32(e.v)
		q.UV[0], q.UV[1], q.UV[2], q.UV[3] = u, v, u+gw, v+gh
		q.Color[0], q.Color[1], q.Color[2], q.Color[3] = col, col, col, col
		// Reused slots may have held shapes or shadows in the previous frame.
		q.Radii = [4]float32{}
		q.Border, q.BorderColor, q.Soft = 0, 0, 0
		q.FadeX = fade
		q.Mode, q.Tex = e.mode, e.tex
	}
	l.Quads = l.Quads[:n+w]
}

// resolveLine looks the glyphs of a line up into the cells and s. It reports
// false for a line without ink, or when the cells are full until the next frame.
func (c *Context) resolveLine(s *glyphLine, k lineKey, v text.RunView, x float32, smooth uint8) bool {
	g := &c.glyphLines
	off := len(g.cells)
	if cap(g.cells)-off < len(v.Glyphs) || g.used >= len(g.slots)*2/3 {
		g.drawn += len(v.Glyphs) // counted, so that begin makes room
		return false
	}
	cells := g.cells
	for i, gid := range v.Glyphs {
		pen := x + v.X[i]
		ix := float32(math.Floor(float64(pen)))
		sub := int((pen-ix)*4 + 0.5)
		if sub == 4 {
			sub, ix = 0, ix+1
		}
		e := c.sh.Glyph(v.Faces[i], gid, text.GlyphVariant(uint8(sub), smooth))
		if e.W == 0 {
			continue
		}
		mode := gpu.ModeMaskR8
		if e.Color {
			mode = gpu.ModeRGBA
		}
		cells = append(cells, glyphCell{x: ix + e.BearingX, up: e.BearingY, u: e.X, v: e.Y, w: e.W, h: e.H,
			tex: c.pageTexture(int(e.Page)), mode: mode})
	}
	if len(cells) == off {
		return false
	}
	g.cells = cells
	g.used++
	*s = glyphLine{lineKey: k, x: x, off: uint32(off), n: uint32(len(cells) - off), smooth: smooth}
	return true
}
