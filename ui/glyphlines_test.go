package ui

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"

	"gonativeui/gpu"
	"gonativeui/text"
)

// atlasShaper is the fake shaper with atlas entries that tell what they were
// looked up with: the atlas generation, the quarter pixel and the smoothing.
type atlasShaper struct{ *fakeShaper }

func (s atlasShaper) Glyph(face text.FaceID, gid uint16, sub uint8) text.GlyphEntry {
	e := s.fakeShaper.Glyph(face, gid, sub)
	if e.W != 0 {
		e.X, e.Y, e.Color = uint16(s.atlasGen)*8, uint16(sub), gid%7 == 0
		e.BearingX = float32(gid%5) - 2.5
	}
	return e
}

// A line drawn from the cells is the line drawn glyph by glyph, bit for bit:
// the first time, again, and further down.
func TestGlyphLineIsItsGlyphs(t *testing.T) {
	sh := atlasShaper{newFake()}
	c := New(sh)
	c.AtlasSync(&fakeUploader{})
	c.glyphLines.begin(sh.AtlasGeneration())
	rng := rand.New(rand.NewPCG(1, 2))
	dirty := gpu.Quad{UV: [4]float32{9, 9, 9, 9}, Radii: [4]float32{1, 2, 3, 4}, Border: 3, BorderColor: 5, Soft: 7, FadeX: [2]float32{5, 6}, Tex: 123}
	for i := 0; i < 2000; i++ {
		if i%97 == 96 {
			sh.atlasGen++
			c.glyphLines.begin(sh.AtlasGeneration())
		}
		b := &box{}
		if i%5 == 0 {
			b.flags = NoFontSmoothing
		}
		ref := sh.Shape(0, fmt.Appendf(nil, "line %d of text", rng.IntN(40)))
		v := sh.Run(ref)
		k := runLine(ref, sh.RunGeneration(), &v)
		x := []float32{12, 12.5, 700.3, rng.Float32() * 900}[rng.IntN(4)]
		clip := [4]float32{0, 0, x + rng.Float32()*200, 300}
		col := []uint32{0xFFFFFFFF, 0x000000FF, 0x80808080}[rng.IntN(3)]
		fade := [2]float32{}
		if i%4 == 0 {
			fade = [2]float32{x + 10, x + 40}
		}
		for _, y := range []float32{100, 100, 131, 296} {
			var want, got gpu.DrawList
			for range 20 {
				got.Quads = append(got.Quads, dirty)
			}
			got.Reset()
			c.emitGlyphs(&want, b, sh.Run(ref), x, y, clip, fade, col)
			c.emitLine(&got, b, k, sh.Run(ref), x, y, clip, fade, col)
			if !slices.Equal(want.Quads, got.Quads) {
				t.Fatalf("line %d at (%v, %v):\n got %+v\nwant %+v", i, x, y, got.Quads, want.Quads)
			}
		}
	}
}

// Frames that keep their lines from frame to frame are the frames that look
// every line up again, while text scrolls, moves sideways, changes, is cut and
// wrapped, and the atlas is recycled.
func TestGlyphLinesNeverStale(t *testing.T) {
	kept, fresh := New(atlasShaper{newFake()}), New(atlasShaper{newFake()})
	var lists [2]gpu.DrawList
	for f := 0; f < 400; f++ {
		for i, c := range []*Context{kept, fresh} {
			sh := c.sh.(atlasShaper)
			if f == 0 {
				c.AtlasSync(&fakeUploader{})
			}
			if f%90 == 89 {
				sh.atlasGen++
			}
			in := Input{Inside: true, MouseX: 50, MouseY: 50}
			in.AddScroll(0, -7.3, true)
			c.Begin(&in, 500, 400, 1, 1.0/60)
			c.NextSize(Pct(1), Pct(1))
			c.Open(ScrollY|Clip|Hoverable, "list")
			for r := f / 20; r < f/20+40; r++ {
				c.NextPadding(float32(f/50)*0.3, 1.5, 4, 1.5)
				c.NextSize(Px(float32(60+r%5*30)), Px(24))
				c.NextTextColor([]uint32{0xFFFFFFFF, 0x000000FF}[f/70%2])
				c.NextAlign(Align(r % 3))
				c.Box(DrawText, fmt.Sprintf("row %d is long enough##%d", r+f/60, r))
			}
			c.NextSize(Px(120), TextSize(0))
			c.Box(DrawText|WrapText, "a paragraph of several words that wraps to lines")
			c.Close()
			if i == 1 {
				c.glyphLines.drop()
			}
			c.End(&lists[i])
		}
		if len(lists[0].Quads) < 100 || !slices.Equal(lists[0].Quads, lists[1].Quads) {
			t.Fatalf("frame %d: %d quads kept, %d fresh, or they differ", f, len(lists[0].Quads), len(lists[1].Quads))
		}
	}
}
