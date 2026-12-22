//go:build darwin

package text

import (
	"fmt"
	"strings"
	"testing"
)

// The bodies a chat shows: English prose, Portuguese, prose with emoji and an
// Arabic word, Japanese and code.
var perfBodies = []struct{ name, body string }{
	{"ascii", "The cache keeps the layouts it was asked for last, so a message that scrolls back into view is not shaped again. "},
	{"latin", "A conversa já está aberta; não é preciso começar de novo, só responder à última mensagem que você recebeu. "},
	{"mixed", "Deploy is done 🎉 and the مرحبا banner is back, see you on Friday 👍🏽 at the café near the station. "},
	{"cjk", "このメッセージは段落のレイアウトを測るためのもので、行の折り返しと禁則処理を含みます。"},
}

func perfText(s string, n int) []byte {
	b := []byte(strings.Repeat(s, n/len(s)+1))[:n]
	for len(b) > 0 && !IsGraphemeBoundary([]byte(string(b)+"x"), len(b)) {
		b = b[:len(b)-1]
	}
	return []byte(strings.ToValidUTF8(string(b), ""))
}

// perfKey writes i in base 16 as eight letters, so that no two keys are equal.
func perfKey(dst []byte, i uint64) {
	for k := range dst[:8] {
		dst[k] = 'a' + byte(i>>(4*k)&15)
	}
}

func perfSystem(b *testing.B) (*System, FontKey, FontKey) {
	s, err := New()
	if err != nil {
		b.Skip(err)
	}
	b.Cleanup(s.Close)
	s.ReserveRuns(WorkingSetRuns, WorkingSetGlyphs, WorkingSetTextBytes)
	return s, s.Font(FontDesc{SizePt: 14, Scale: 2}), s.Font(FontDesc{SizePt: 12, Scale: 2, Mono: true})
}

// A label never seen before: shaped by CoreText.
func BenchmarkPerfShapeMiss(b *testing.B) {
	for _, t := range perfBodies {
		b.Run(t.name, func(b *testing.B) {
			s, f, _ := perfSystem(b)
			body := append(make([]byte, 8), perfText(t.body, 32)...)
			b.ReportAllocs()
			i := uint64(0)
			for b.Loop() {
				i++
				perfKey(body, i)
				s.Shape(f, body)
			}
		})
	}
}

// A paragraph never laid out before, at a chat column's width.
func BenchmarkPerfLayoutMiss(b *testing.B) {
	for _, t := range perfBodies {
		for _, n := range []int{120, 1000, 8000} {
			b.Run(fmt.Sprintf("%s/%d", t.name, n), func(b *testing.B) {
				s, f, _ := perfSystem(b)
				p := Para{Text: perfText(t.body, n), Fonts: []FontKey{f}, Width: 1200}
				b.ReportAllocs()
				b.SetBytes(int64(len(p.Text)))
				w := float32(0)
				for b.Loop() {
					w += 1.0 / 1024
					p.Width = 1200 + w
					s.Layout(&p)
				}
			})
		}
	}
}

// One line of code, never laid out before.
func BenchmarkPerfCodeLineMiss(b *testing.B) {
	s, _, m := perfSystem(b)
	line := []byte("AAAAAAAA	for i := range d.Blocks { b := &d.Blocks[i]; sum += int(b.Text[1]-b.Text[0]) }")
	sp := []Span{{Off: 9, Len: 3, Style: 1}, {Off: 18, Len: 5, Style: 1}, {Off: 40, Len: 1, Style: 3}, {Off: 57, Len: 3, Style: 2}, {Off: 64, Len: 3, Style: 4}}
	p := Para{Text: line, Spans: sp, Fonts: []FontKey{m, m, m, m, m}, Dir: DirLTR, Width: 1 << 20}
	b.ReportAllocs()
	i := uint64(0)
	for b.Loop() {
		i++
		perfKey(line, i)
		s.Layout(&p)
	}
}

// A paragraph that grows by a token at a time, laid out after each, as a
// streaming reply is: the cost of one append at the given length.
func BenchmarkPerfLayoutStream(b *testing.B) {
	for _, n := range []int{500, 2000, 8000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			s, f, _ := perfSystem(b)
			body := perfText(perfBodies[0].body, n+400)
			p := Para{Fonts: []FontKey{f}, Width: 1200, LineHeight: 46}
			b.ReportAllocs()
			at := n
			for b.Loop() {
				if at += 4; at > n+400 {
					at = n
					body[0]++
				}
				p.Text = body[:at]
				s.Layout(&p)
			}
		})
	}
}

// Cache hits: what every frame pays per text in view.
func BenchmarkPerfHit(b *testing.B) {
	s, f, _ := perfSystem(b)
	for _, n := range []int{20, 200, 2000} {
		body := perfText(perfBodies[0].body, n)
		p := Para{Text: body, Fonts: []FontKey{f}, Width: 1200}
		b.Run(fmt.Sprintf("para/%d", n), func(b *testing.B) {
			for b.Loop() {
				s.Layout(&p)
			}
		})
		if n <= 200 {
			b.Run(fmt.Sprintf("run/%d", n), func(b *testing.B) {
				for b.Loop() {
					s.Shape(f, body)
				}
			})
		}
	}
}

// Rasterising one glyph, and finding it again.
func BenchmarkPerfGlyph(b *testing.B) {
	s, f, _ := perfSystem(b)
	v := s.Run(s.Shape(f, []byte("Hamburgefonstiv")))
	face, gl := v.Faces[0], append([]uint16(nil), v.Glyphs...)
	b.Run("raster", func(b *testing.B) {
		b.ReportAllocs()
		i := 0
		for b.Loop() {
			s.rasterize(face, gl[i%len(gl)], uint8(i)&3, 1)
			i++
		}
	})
	b.Run("hit", func(b *testing.B) {
		i := 0
		for b.Loop() {
			s.Glyph(face, gl[i%len(gl)], GlyphVariant(uint8(i)&3, 1))
			i++
		}
	})
}
