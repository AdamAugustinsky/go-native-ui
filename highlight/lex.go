package highlight

import (
	"bytes"
	"sync"
	"unicode/utf8"
)

// The lexer: chroma v2's rules (rules.go, generated from them) on one
// automaton per state (automaton.go). It gives the tokens chroma's engine
// gives (TestMatchesChroma, FuzzMatchesChroma compare the two), in place, over
// the bytes of the source.

// language is a lexer's rules and, once used, its automatons.
type language struct {
	name                        string
	fold, dotAll, multi, wantNL bool
	rules                       []rule
	states                      [][]int32 // by state (0 is root): its rules in order

	autos []*automaton
}

// rule is one of a lexer's rules: what matches pattern is emitted, then the
// stack of states changes.
type rule struct {
	pattern string
	// emit is what to emit: of the whole match, or with groups of each group.
	emit   []emit
	groups bool
	// sub names the language of group code by the text of group name
	// (Markdown's fences), when code is not 0.
	name, code uint8
	// stack are the changes to the stack: a state to push, pushSame, or -n to
	// pop n.
	stack []int16
}

const pushSame = 1 << 14

// emit is a role, or one of the kinds below.
type emit uint16

const (
	emitNone  emit = 1 << 8 // drops the text
	emitSelf  emit = 2 << 8 // lexed again from state emit&0xFF
	emitUsing emit = 3 << 8 // lexed as language emit&0xFF
	emitKind  emit = 0xFF << 8
)

// lexer runs the rules. One lexes at a time: the tables it fills are shared
// and a lex is short (about 10 µs a KB before they are filled).
type lexer struct {
	mu    sync.Mutex
	src   []byte // what the tokens are of
	off   int    // up to where they reach
	bad   bool   // a rule dropped or repeated text: there are no tokens
	dst   []Token
	first int // where this source's tokens start in dst
	nl    []byte
	stack []uint8
	bt    backtracker
}

var shared lexer

// tokens appends the tokens of src; false when the rules do not give its text
// back, as chroma's do not for text that is not UTF-8 or has carriage
// returns.
func (x *lexer) tokens(lang Lang, src []byte, dst []Token) ([]Token, bool) {
	if bytes.IndexByte(src, '\r') >= 0 || !utf8.Valid(src) {
		return dst, false
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	x.src, x.off, x.bad, x.dst, x.first = src, 0, false, dst, len(dst)
	if lang == Markdown {
		if n := frontMatter(src); n > 0 {
			x.run(&languages[YAML], 0, src[:n], 0, true)
			x.run(&languages[Markdown], 0, src[n:], n, true)
			return x.done()
		}
	}
	x.run(&languages[lang], 0, src, 0, true)
	return x.done()
}

func (x *lexer) done() ([]Token, bool) {
	if x.off < len(x.src) {
		x.add(x.off, len(x.src), Text)
	}
	dst, ok := x.dst, !x.bad
	x.src, x.dst = nil, nil
	if cap(x.nl) > 64<<10 {
		x.nl = nil
	}
	return dst, ok
}

// frontMatter is the length of the YAML block that starts a Markdown source.
func frontMatter(src []byte) int {
	if !bytes.HasPrefix(src, []byte("---\n")) {
		return 0
	}
	if i := bytes.Index(src[3:], []byte("\n---\n")); i >= 0 {
		return 3 + i + 5
	}
	return 0
}

// run lexes text, which is at base in the source, from the given state. top
// is a text of its own, which some languages want to end in a newline.
func (x *lexer) run(l *language, state uint8, text []byte, base int, top bool) {
	end := len(text)
	if top && l.wantNL && (end == 0 || text[end-1] != '\n') {
		if base+end == len(x.src) { // the caller's bytes are not ours to append to
			x.nl = append(append(x.nl[:0], text...), '\n')
			text = x.nl
		}
	}
	if l.autos == nil {
		l.autos = make([]*automaton, len(l.states))
	}
	bottom := len(x.stack)
	x.stack = append(x.stack, state)
	defer func() { x.stack = x.stack[:bottom] }()
	for at := 0; at < end; {
		if len(x.stack) == bottom { // every state was popped
			x.emit(text, at, len(text), base, Text)
			return
		}
		cur := x.stack[len(x.stack)-1]
		a := l.autos[cur]
		if a == nil {
			a = newAutomaton(l, l.states[cur])
			l.autos[cur] = a
		}
		alt, to := a.match(text, at)
		for i := range a.hard {
			h := &a.hard[i]
			if alt >= 0 && h.alt > alt {
				break
			}
			if h.startsWith(text[at:]) {
				if e, ok := x.bt.match(a, a.starts[h.alt], text, at, -1); ok {
					alt, to = h.alt, e
					break
				}
			}
		}
		if alt < 0 {
			// Nothing matches: a line break ends what was open, anything
			// else is text.
			if text[at] == '\n' && cur != state {
				x.stack = append(x.stack[:bottom], state)
				continue
			}
			_, n := utf8.DecodeRune(text[at:])
			x.emit(text, at, at+n, base, Text)
			at += n
			continue
		}
		r := &l.rules[a.rules[alt]]
		for _, s := range r.stack {
			switch {
			case s == pushSame:
				x.stack = append(x.stack, cur)
			case s >= 0:
				x.stack = append(x.stack, uint8(s))
			default:
				x.stack = x.stack[:max(len(x.stack)+int(s), bottom)]
			}
		}
		switch {
		case !r.groups:
			if len(r.emit) > 0 && to > at {
				x.part(l, r.emit[0], text, at, to, base)
			}
		case to > at:
			x.bt.match(a, a.starts[alt], text, at, to)
			var g [2 * maxGroups]int32
			copy(g[:], x.bt.groups[:])
			sub := (*language)(nil)
			if r.code != 0 && g[2*r.name] >= 0 {
				sub = named(text[g[2*r.name]:g[2*r.name+1]])
			}
			for i, e := range r.emit {
				lo, hi := g[2*i+2], g[2*i+3]
				if lo < 0 || lo == hi {
					continue
				}
				if sub != nil && i+1 == int(r.code) {
					x.run(sub, 0, text[lo:hi], base+int(lo), true)
					continue
				}
				x.part(l, e, text, int(lo), int(hi), base)
			}
		}
		at = to
	}
}

// part emits text[at:to] as e says.
func (x *lexer) part(l *language, e emit, text []byte, at, to, base int) {
	switch e & emitKind {
	case emitNone:
	case emitSelf:
		x.run(l, uint8(e), text[at:to], base+at, false)
	case emitUsing:
		x.run(&languages[Lang(e&^emitKind)], 0, text[at:to], base+at, false)
	default:
		x.emit(text, at, to, base, Role(e))
	}
}

// emit adds text[at:to], which is at base+at in the source, as role r. When
// the rules dropped text or gave some twice, it stands for what comes next in
// the source, and must be the same.
func (x *lexer) emit(text []byte, at, to, base int, r Role) {
	n := min(to-at, len(x.src)-x.off) // without the newline run may have added
	if n <= 0 || x.bad {
		return
	}
	if base+at != x.off && !bytes.Equal(x.src[x.off:x.off+n], text[at:at+n]) {
		x.bad = true
		return
	}
	x.add(x.off, x.off+n, r)
	x.off += n
}

// add appends the tokens of src[at:to], one a line.
func (x *lexer) add(at, to int, r Role) {
	for at < to {
		n := bytes.IndexByte(x.src[at:to], '\n')
		if n < 0 {
			n = to - at
		}
		if n > 0 {
			x.dst = appendToken(x.dst, x.first, at, n, r)
		}
		at += n + 1
	}
}

// appendToken appends a token, merged with the one before (from first on)
// when that has the same role and ends where this begins.
func appendToken(dst []Token, first, off, n int, r Role) []Token {
	if k := len(dst); k > first && dst[k-1].Role == r && int(dst[k-1].Off+dst[k-1].Len) == off {
		dst[k-1].Len += uint32(n)
		return dst
	}
	return append(dst, Token{Off: uint32(off), Len: uint32(n), Role: r})
}

// named is the language of a fence's name, nil for none.
func named(name []byte) *language {
	l, ok := fences[string(name)]
	if !ok {
		var low [32]byte
		if len(name) > len(low) {
			return nil
		}
		if l, ok = fences[string(bytes.ToLower(append(low[:0], name...)))]; !ok || l&fenceExact != 0 {
			return nil
		}
	}
	return &languages[l&^fenceExact]
}

// fenceExact marks the fence names that count only as they are written (file
// names and extensions).
const fenceExact Lang = 0x80
