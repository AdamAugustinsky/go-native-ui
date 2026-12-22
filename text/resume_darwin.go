package text

import "bytes"

// A message that streams in is laid out again for every piece, and only its
// last lines can differ from the layout before: a line is closed once the text
// after it did not fit. Layout therefore looks for the paragraph its text grew
// out of among the last few it laid out, copies the closed lines, and has
// CoreText typeset the text from there on. Appending to a paragraph of 500 bytes
// costs a quarter, to one of 8 KB a fiftieth (M4), and TestResumedLayout compares
// every step with a layout of the whole.

// recentParas are the layouts a paragraph may have grown out of.
type recentParas struct {
	gen  uint32 // the cache's generation the refs are of
	refs [4]ParaRef
	next int
	from int // the slot the paragraph being laid out continues, or -1
}

// resume copies into pl.b the closed lines of the layout p continues and
// returns the byte offset layoutCT goes on from: 0 if there is none.
//
// The line before the last is typeset again too, since the end of the text can
// take part in where it breaks. The text goes on at a line that starts with an
// ASCII letter after a space or a newline, because nothing before such a letter
// changes what CoreText makes of the text after it: its font needs no context,
// it joins nothing, and it is a strong left-to-right character, so bidirectional
// order is settled on either side of it (but for controls that span it).
func (s *System) resume(p *Para) int {
	rc := &s.pl.recent
	rc.from = -1
	if rc.gen != s.paras.gen {
		*rc = recentParas{gen: s.paras.gen, from: -1}
	}
	if p.MaxLines > 0 || p.Dir == DirRTL || s.pl.plain {
		return 0
	}
	for i, r := range rc.refs {
		if r == 0 {
			continue
		}
		e := &s.paras.ents[r-1]
		if int(e.textLen) >= len(p.Text) || e.width != p.Width || e.lineH != p.LineHeight || e.dir != p.Dir {
			continue
		}
		v := s.paras.slabs.view(e)
		if !bytes.Equal(v.Text, p.Text[:len(v.Text)]) || !bytes.Equal(keyBytes(s.paras.slabs.fonts[e.fontOff:e.fontOff+e.fontN]), keyBytes(p.Fonts)) {
			continue
		}
		rc.from = i
		k := len(v.Lines) - 2
		for ; k > 0; k-- {
			at := v.Lines[k].Start
			if c, b := v.Text[at]|0x20, v.Text[at-1]; c >= 'a' && c <= 'z' && (b == ' ' || b == '\n') {
				break
			}
		}
		if k <= 0 {
			return 0
		}
		base, g := v.Lines[k].Start, v.Lines[k].G0
		if !spansAgree(v.Spans, p.Spans, base) || bidiControl(v.Text[:base]) {
			return 0
		}
		for j := range v.Lines[:k] {
			if v.Lines[j].Flags&LineRTL != 0 {
				return 0
			}
		}
		b := &s.pl.b
		b.lines = append(b.lines, v.Lines[:k]...)
		b.glyphs = append(b.glyphs, v.Glyphs[:g]...)
		b.xs = append(b.xs, v.X[:g]...)
		b.faces = append(b.faces, v.Faces[:g]...)
		b.clus = append(b.clus, v.Clusters[:g]...)
		b.spanOf = append(b.spanOf, v.SpanOf[:g]...)
		for j := range b.lines {
			b.width = max(b.width, b.lines[j].Width)
		}
		b.height = v.Lines[k].Top
		return int(base)
	}
	return 0
}

// remember makes r a layout the next one may continue, in place of the one it
// continued itself.
func (s *System) remember(p *Para, r ParaRef) {
	rc := &s.pl.recent
	if r == overRef || p.MaxLines > 0 || len(s.pl.b.lines) < 3 {
		return
	}
	if rc.gen != s.paras.gen { // inserting it evicted the others
		*rc = recentParas{gen: s.paras.gen, from: -1}
	}
	i := rc.from
	if i < 0 {
		i = rc.next
		rc.next = (rc.next + 1) % len(rc.refs)
	}
	rc.refs[i] = r
}

// spansAgree reports whether a and b style the text before end alike.
func spansAgree(a, b []Span, end uint32) bool {
	for i := 0; ; i++ {
		inA, inB := i < len(a) && a[i].Off < end, i < len(b) && b[i].Off < end
		if inA != inB {
			return false
		}
		if !inA {
			return true
		}
		x, y := a[i], b[i]
		x.Len, y.Len = min(x.Len, end-x.Off), min(y.Len, end-y.Off)
		if x != y {
			return false
		}
	}
}

// bidiControl reports whether b holds an embedding, an override or an isolate
// (U+202A-U+202E, U+2066-U+2069), whose effect can reach past the end of b.
func bidiControl(b []byte) bool {
	for {
		i := bytes.IndexByte(b, 0xE2)
		if i < 0 || i+2 >= len(b) {
			return false
		}
		if b[i+1] == 0x80 && b[i+2] >= 0xAA && b[i+2] <= 0xAE || b[i+1] == 0x81 && b[i+2] >= 0xA6 && b[i+2] <= 0xA9 {
			return true
		}
		b = b[i+1:]
	}
}
