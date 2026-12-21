package text

import (
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"testing"
)

// TestResumedLayout streams paragraphs of mixed scripts, emoji, styles and
// newlines in pieces cut anywhere, and compares every layout with one that takes
// no short cut (resume, fitRest): lines, glyphs, faces, clusters, spans and
// positions, bit for bit.
func TestResumedLayout(t *testing.T) {
	words := []string{"the", "cache", "keeps", "layouts,", "it", "was", "asked", "for", "office", "AVAToWa", "naïve", "“quoted”", "(see", "below)", "—", "3.14", "42%",
		"a/b/c_d.go", "x:=f(y)", "👩‍👩‍👧", "🎉", "e\u0301te\u0301", "日本語の文章", "漢字", "한국어", "שלום", "עולם", "مرحبا", "بالعالم", "ภาษาไทยคำ", "हिन्दी", "well-known", "https://example.com/a?b=c&d=e",
		"\u2067abc", "\u2069", "\u202b", "\u202c", "\t", "I", "i"}
	seps := []string{" ", " ", " ", " ", " ", " ", "  ", "\n", "\n\n", "\r\n", "", "-"}
	docs := 40
	if n, err := strconv.Atoi(os.Getenv("GNUI_RESUME_DOCS")); err == nil {
		docs = n
	}
	rng := rand.New(rand.NewPCG(uint64(docs), 3))
	s, whole := newSys(t), newSys(t)
	whole.pl.plain = true
	var fonts [2][]FontKey
	for i, sys := range []*System{s, whole} {
		for _, d := range []FontDesc{{SizePt: 13, Scale: 2}, {SizePt: 13, Scale: 2, Weight: 700}, {Family: "Menlo", SizePt: 12, Scale: 2}, {SizePt: 20, Scale: 2}} {
			fonts[i] = append(fonts[i], sys.Font(d))
		}
	}
	resumed, steps := 0, 0
	for doc := range docs {
		latin := doc%2 == 0 // half of them mostly Latin, as most streams are
		var src []byte
		var spans []Span
		for n := 5 + rng.IntN(120); n > 0; n-- {
			w := words[rng.IntN(len(words))]
			if latin && rng.IntN(8) > 0 {
				w = words[rng.IntN(9)]
			}
			if rng.IntN(6) == 0 {
				spans = append(spans, Span{Off: uint32(len(src)), Len: uint32(len(w)), Style: uint16(1 + rng.IntN(3)), Tag: uint32(n)})
			}
			src = append(append(src, w...), seps[rng.IntN(len(seps))]...)
		}
		p := Para{Width: float32(60 + rng.IntN(900)), Dir: Dir(rng.IntN(4) % 3)}
		if rng.IntN(3) == 0 {
			p.LineHeight = 40
		}
		if rng.IntN(8) == 0 {
			p.Width = 0
		}
		for end := 0; end < len(src); {
			end = min(end+1+rng.IntN(24), len(src))
			p.Text, p.Spans = src[:end], nil
			for _, sp := range spans {
				if int(sp.Off) < end {
					sp.Len = min(sp.Len, uint32(end)-sp.Off)
					p.Spans = append(p.Spans, sp)
				}
			}
			p.Fonts = fonts[0]
			got := s.Paragraph(s.Layout(&p))
			steps++
			if s.pl.resumed > 0 {
				resumed++
			}
			p.Fonts = fonts[1]
			want := whole.Paragraph(whole.Layout(&p))
			same := got.Width == want.Width && got.Height == want.Height && got.Truncated == want.Truncated && got.FitFrom == want.FitFrom && got.FitTo == want.FitTo &&
				slices.Equal(got.Lines, want.Lines) && slices.Equal(got.Glyphs, want.Glyphs) && slices.Equal(got.X, want.X) && slices.Equal(got.Clusters, want.Clusters) &&
				slices.Equal(got.SpanOf, want.SpanOf) && slices.Equal(got.carets, want.carets) && slices.Equal(got.groups, want.groups) && slices.Equal(got.stops, want.stops) &&
				slices.EqualFunc(got.Faces, want.Faces, func(a, b FaceID) bool { return s.faces[a].name == whole.faces[b].name })
			if !same {
				i := 0
				for i < min(len(got.Lines), len(want.Lines)) && got.Lines[i] == want.Lines[i] {
					i++
				}
				t.Fatalf("doc %d, width %v, dir %d, from byte %d of %q: %d lines, want %d; line %d differs\n got %+v\nwant %+v", doc, p.Width, p.Dir, s.pl.resumed, p.Text, len(got.Lines), len(want.Lines), i,
					got.Lines[min(i, len(got.Lines)-1)], want.Lines[min(i, len(want.Lines)-1)])
			}
		}
	}
	t.Logf("%d of %d layouts continued another", resumed, steps)
	if resumed < steps/10 {
		t.Error("the test hardly tested anything")
	}
}

// TestFitRest lays out one-line and few-line texts at widths around where they
// just fit, with and without the short cut that sets the rest of a text as one
// line.
func TestFitRest(t *testing.T) {
	s, plain := newSys(t), newSys(t)
	plain.pl.plain = true
	for _, text := range []string{"Send", "three words here", "a line of prose that ends in a space ", "tabs\tand\tmore", "MMMM WWWW", "iiii llll", "日本語の文章です", "👩‍👩‍👧 family", "שלום world",
		"two\nlines", "ends in a newline\n", "next\u0085line", "sep\u2028arated", "form\ffeed", "del\x7f", "soft\u00adhyphen", "x"} {
		for _, d := range []FontDesc{{SizePt: 13, Scale: 2}, {SizePt: 12, Scale: 2, Mono: true}, {SizePt: 28, Scale: 1, Weight: 700}} {
			a, b := []FontKey{s.Font(d)}, []FontKey{plain.Font(d)}
			p := Para{Text: []byte(text), Fonts: b}
			nat := plain.Paragraph(plain.Layout(&p)).Width
			for i := -30; i <= 30; i++ {
				p.Width = nat + float32(i)*0.17*d.Scale
				if i == -30 {
					p.Width = 0
				}
				p.MaxLines, p.Ellipsis = max(i%4, 0), i%8 == 1
				p.Fonts = b
				want := plain.Paragraph(plain.Layout(&p))
				p.Fonts = a
				got := s.Paragraph(s.Layout(&p))
				if !slices.Equal(got.Lines, want.Lines) || !slices.Equal(got.Glyphs, want.Glyphs) || !slices.Equal(got.X, want.X) || !slices.Equal(got.Clusters, want.Clusters) ||
					got.Width != want.Width || got.Height != want.Height || got.Truncated != want.Truncated || got.FitFrom != want.FitFrom || got.FitTo != want.FitTo {
					t.Fatalf("%q at %v (it is %v wide), %d lines at most: %+v, want %+v", text, p.Width, nat, p.MaxLines, got.Lines, want.Lines)
				}
			}
		}
	}
}
