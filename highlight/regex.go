package highlight

import (
	"fmt"
	"slices"
	"strconv"
	"unicode"
)

// The regular expressions of the rules: the part of .NET's syntax (the one
// chroma's rules are written in) that they use, compiled to instructions the
// automaton (dfa.go) and the backtracker (backtrack.go) share. \w, \d, \s
// and \b know Unicode, as .NET's do.

// set is a set of characters: sorted, separate ranges.
type set []span

type span struct{ lo, hi rune }

func (s set) has(r rune) bool {
	lo, hi := 0, len(s)
	for lo < hi {
		m := int(uint(lo+hi) >> 1)
		if s[m].hi < r {
			lo = m + 1
		} else {
			hi = m
		}
	}
	return lo < len(s) && s[lo].lo <= r
}

// norm sorts and merges the ranges.
func norm(s set) set {
	slices.SortFunc(s, func(a, b span) int { return int(a.lo - b.lo) })
	out := s[:0]
	for _, r := range s {
		if n := len(out); n > 0 && r.lo <= out[n-1].hi+1 {
			out[n-1].hi = max(out[n-1].hi, r.hi)
		} else {
			out = append(out, r)
		}
	}
	return out
}

func not(s set) set {
	var out set
	at := rune(0)
	for _, r := range s {
		if r.lo > at {
			out = append(out, span{at, r.lo - 1})
		}
		at = r.hi + 1
	}
	if at <= unicode.MaxRune {
		out = append(out, span{at, unicode.MaxRune})
	}
	return out
}

func union(ss ...set) set {
	var out set
	for _, s := range ss {
		out = append(out, s...)
	}
	return norm(out)
}

// fold adds the characters that differ from the set's in case alone.
func fold(s set) set {
	out := slices.Clone(s)
	for _, r := range s {
		if r.hi-r.lo > 0x300 { // a negated or Unicode class: it holds its cases already
			continue
		}
		for c := r.lo; c <= r.hi; c++ {
			for f := unicode.SimpleFold(c); f != c; f = unicode.SimpleFold(f) {
				out = append(out, span{f, f})
			}
		}
	}
	return norm(out)
}

func tables(ts ...*unicode.RangeTable) set {
	var out set
	add := func(lo, hi, stride rune) {
		if stride == 1 {
			out = append(out, span{lo, hi})
			return
		}
		for r := lo; r <= hi; r += stride {
			out = append(out, span{r, r})
		}
	}
	for _, t := range ts {
		for _, r := range t.R16 {
			add(rune(r.Lo), rune(r.Hi), rune(r.Stride))
		}
		for _, r := range t.R32 {
			add(rune(r.Lo), rune(r.Hi), rune(r.Stride))
		}
	}
	return norm(out)
}

// The classes, made with the first expression.
var (
	setLetter = tables(unicode.L)
	setNumber = tables(unicode.N)
	setDigit  = tables(unicode.Nd)
	setSpace  = tables(unicode.White_Space)
	setWord   = union(tables(unicode.L, unicode.Mn, unicode.Nd, unicode.Pc), set{{0x200C, 0x200D}})
	setAny    = set{{0, unicode.MaxRune}}
	setLine   = not(set{{'\n', '\n'}}) // what . matches
)

// node is a parsed expression.
type node struct {
	op       nodeOp
	set      set
	subs     []*node
	min, max int // nLoop; max -1 is none
	lazy     bool
	n        int // a group's or a back reference's number
	neg      bool
}

type nodeOp uint8

const (
	nEmpty  nodeOp = iota
	nSet           // one character
	nCat           // subs in order
	nAlt           // the first of subs that lets the whole match
	nLoop          // subs[0], min to max times
	nGroup         // subs[0], kept as group n
	nBack          // group n again
	nAhead         // subs[0] matches here (neg: does not)
	nBehind        // the character before is in set (neg: it is not, or there is none)
	nStart         // \A
	nBOL           // ^ in multiline mode
	nEOL           // $ in multiline mode
	nWordB         // \b (neg: \B)
)

type parser struct {
	src        []rune
	at         int
	groups     int
	fold, dotS bool
	multi      bool // ^ and $ are of lines
}

// parse parses pattern; a pattern the rules do not need fails.
func parse(pattern string, foldCase, dotAll, multi bool) (n *node, groups int, err error) {
	p := &parser{src: []rune(pattern), fold: foldCase, dotS: dotAll, multi: multi}
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("highlight: %q at %d: %v", pattern, p.at, r)
		}
	}()
	n = p.alt()
	if p.at < len(p.src) {
		panic("unmatched )")
	}
	return n, p.groups, nil
}

func (p *parser) more() bool { return p.at < len(p.src) }
func (p *parser) peek() rune { return p.src[p.at] }
func (p *parser) next() rune { p.at++; return p.src[p.at-1] }
func (p *parser) take(s string) bool {
	r := []rune(s)
	if p.at+len(r) > len(p.src) || !slices.Equal(p.src[p.at:p.at+len(r)], r) {
		return false
	}
	p.at += len(r)
	return true
}

func (p *parser) alt() *node {
	alts := []*node{p.cat()}
	for p.more() && p.peek() == '|' {
		p.at++
		alts = append(alts, p.cat())
	}
	if len(alts) == 1 {
		return alts[0]
	}
	return &node{op: nAlt, subs: alts}
}

func (p *parser) cat() *node {
	var subs []*node
	for p.more() && p.peek() != '|' && p.peek() != ')' {
		if n := p.quantified(); n != nil {
			subs = append(subs, n)
		}
	}
	switch len(subs) {
	case 0:
		return &node{op: nEmpty}
	case 1:
		return subs[0]
	}
	return &node{op: nCat, subs: subs}
}

func (p *parser) quantified() *node {
	n := p.atom()
	for n != nil && p.more() {
		lo, hi := 0, -1
		switch {
		case p.take("*"):
		case p.take("+"):
			lo = 1
		case p.take("?"):
			hi = 1
		case p.peek() == '{':
			var ok bool
			if lo, hi, ok = p.count(); !ok {
				return n
			}
		default:
			return n
		}
		n = &node{op: nLoop, subs: []*node{n}, min: lo, max: hi, lazy: p.take("?")}
	}
	return n
}

// count reads {n}, {n,} or {n,m}; anything else is text, as in .NET.
func (p *parser) count() (lo, hi int, ok bool) {
	at := p.at
	num := func() (int, bool) {
		s := p.at
		for p.more() && p.peek() >= '0' && p.peek() <= '9' {
			p.at++
		}
		n, err := strconv.Atoi(string(p.src[s:p.at]))
		return n, err == nil
	}
	p.at++
	if lo, ok = num(); ok {
		hi = lo
		if p.take(",") {
			if hi, ok = num(); !ok {
				hi, ok = -1, true
			}
		}
		if ok = p.take("}"); ok {
			return lo, hi, true
		}
	}
	p.at = at
	return 0, 0, false
}

func (p *parser) single(s set) *node {
	if p.fold {
		s = fold(s)
	}
	return &node{op: nSet, set: s}
}

func (p *parser) atom() *node {
	switch c := p.next(); c {
	case '(':
		return p.group()
	case '[':
		return p.single(p.class())
	case '.':
		if p.dotS {
			return &node{op: nSet, set: setAny}
		}
		return &node{op: nSet, set: setLine}
	case '^':
		if !p.multi {
			return &node{op: nStart}
		}
		return &node{op: nBOL}
	case '$':
		if !p.multi {
			panic("$ of a whole text")
		}
		return &node{op: nEOL}
	case '\\':
		switch e := p.peek(); {
		case e == 'b' || e == 'B':
			p.at++
			return &node{op: nWordB, neg: e == 'B'}
		case e == 'A':
			p.at++
			return &node{op: nStart}
		case e >= '1' && e <= '9':
			p.at++
			return &node{op: nBack, n: int(e - '0')}
		}
		return p.single(p.escape())
	case '*', '+', '?':
		panic("a quantifier of nothing")
	default:
		return p.single(set{{c, c}})
	}
}

func (p *parser) group() *node {
	end := func(n *node) *node {
		if !p.take(")") {
			panic("no )")
		}
		return n
	}
	f, d := p.fold, p.dotS
	defer func() { p.fold, p.dotS = f, d }()
	switch {
	case p.take("?:"):
		return end(p.alt())
	case p.take("?="):
		return end(&node{op: nAhead, subs: []*node{p.alt()}})
	case p.take("?!"):
		return end(&node{op: nAhead, subs: []*node{p.alt()}, neg: true})
	case p.take("?<="), p.take("?<!"):
		neg := p.src[p.at-1] == '!'
		n := p.alt()
		if n.op != nSet {
			panic("a lookbehind of more than one character")
		}
		return end(&node{op: nBehind, set: n.set, neg: neg})
	case p.take("?i)"):
		f = true // for the rest of the enclosing group
		return nil
	case p.take("?s)"):
		d = true
		return nil
	case p.more() && p.peek() == '?':
		panic("an unknown group")
	}
	p.groups++
	n := &node{op: nGroup, n: p.groups}
	n.subs = []*node{p.alt()}
	return end(n)
}

func (p *parser) escape() set {
	switch c := p.next(); c {
	case 'w':
		return setWord
	case 'W':
		return not(setWord)
	case 'd':
		return setDigit
	case 'D':
		return not(setDigit)
	case 's':
		return setSpace
	case 'S':
		return not(setSpace)
	case 'p':
		switch {
		case p.take("{L}"):
			return setLetter
		case p.take("{N}"):
			return setNumber
		}
		panic("an unknown category")
	default:
		if r, ok := map[rune]rune{'n': '\n', 'r': '\r', 't': '\t', 'f': '\f', 'v': '\v', 'a': '\a', 'e': 0x1B}[c]; ok {
			c = r
		} else if n := map[rune]int{'x': 2, 'u': 4}[c]; n > 0 {
			v, err := strconv.ParseUint(string(p.src[p.at:min(p.at+n, len(p.src))]), 16, 32)
			if err != nil {
				panic(err)
			}
			p.at += n
			c = rune(v)
		} else if unicode.IsLetter(c) || unicode.IsDigit(c) {
			panic("an unknown escape")
		}
		return set{{c, c}}
	}
}

// class reads a character class after its [.
func (p *parser) class() set {
	var out []set
	neg := p.take("^")
	for first := true; ; first = false {
		c := p.next()
		if c == ']' && !first {
			break
		}
		one := set{{c, c}}
		if c == '\\' {
			one = p.escape()
		}
		if len(one) == 1 && one[0].lo == one[0].hi && p.at+1 < len(p.src) && p.peek() == '-' && p.src[p.at+1] != ']' {
			p.at++
			hi := p.next()
			if hi == '\\' {
				hi = p.escape()[0].lo
			}
			if hi < one[0].lo {
				panic("a reversed range")
			}
			one = set{{one[0].lo, hi}}
		}
		out = append(out, one)
	}
	s := union(out...)
	if p.fold {
		s = fold(s)
	}
	if neg {
		s = not(s)
	}
	return s
}

// inst is one instruction. Instructions are tried in order: a split's first
// way is preferred to its second.
type inst struct {
	op  opcode
	neg bool   // iWordB, iAhead
	eot bool   // iNext: also at the end of the text; iPrev: also at its start
	arg uint32 // iSet, iNext, iPrev: a set; iSplit: the second way; iSave: a slot; iMatch: a rule; iBack: a group; iAhead: the expression's start
	out uint32
}

type opcode uint8

const (
	iSet   opcode = iota // one character of set arg
	iSplit               // out, or else arg
	iSave                // slot arg is here
	iMatch               // rule arg matches (iAhead's expression: it does)
	iStart               // at the start of the text
	iBOL                 // at the start of a line
	iNext                // the next character is in set arg
	iPrev                // the character before is in set arg
	iWordB               // at a word boundary
	iAhead               // the expression at arg matches here
	iBack                // group arg again
)

// prog is compiled expressions over shared sets.
type prog struct {
	code []inst
	sets []set
}

func (p *prog) setID(s set) uint32 {
	for i, t := range p.sets {
		if slices.Equal(s, t) {
			return uint32(i)
		}
	}
	p.sets = append(p.sets, s)
	return uint32(len(p.sets) - 1)
}

func (p *prog) emit(i inst) uint32 {
	p.code = append(p.code, i)
	return uint32(len(p.code) - 1)
}

// comp compiles n, to go on at out, and returns where it starts. hard is set
// for what only the backtracker does.
func (p *prog) comp(n *node, out uint32, hard *bool) uint32 {
	switch n.op {
	case nEmpty:
		return out
	case nSet:
		return p.emit(inst{op: iSet, arg: p.setID(n.set), out: out})
	case nCat:
		for i := len(n.subs) - 1; i >= 0; i-- {
			out = p.comp(n.subs[i], out, hard)
		}
		return out
	case nAlt:
		at := p.comp(n.subs[len(n.subs)-1], out, hard)
		for i := len(n.subs) - 2; i >= 0; i-- {
			at = p.emit(inst{op: iSplit, out: p.comp(n.subs[i], out, hard), arg: at})
		}
		return at
	case nLoop:
		split := func(into, past uint32) inst {
			if n.lazy {
				into, past = past, into
			}
			return inst{op: iSplit, out: into, arg: past}
		}
		at := out
		if n.max < 0 {
			if nullable(n.subs[0]) {
				panic("highlight: a loop over nothing")
			}
			l := p.emit(inst{})
			p.code[l] = split(p.comp(n.subs[0], l, hard), out)
			at = l
		}
		for i := n.min; i < n.max; i++ {
			at = p.emit(split(p.comp(n.subs[0], at, hard), out))
		}
		for range n.min {
			at = p.comp(n.subs[0], at, hard)
		}
		return at
	case nGroup:
		end := p.emit(inst{op: iSave, arg: uint32(2*n.n + 1), out: out})
		return p.emit(inst{op: iSave, arg: uint32(2 * n.n), out: p.comp(n.subs[0], end, hard)})
	case nBack:
		*hard = true
		return p.emit(inst{op: iBack, arg: uint32(n.n), out: out})
	case nAhead:
		if s, eot, ok := oneAhead(n.subs[0]); ok {
			if n.neg {
				s, eot = not(s), !eot
			}
			return p.emit(inst{op: iNext, arg: p.setID(s), eot: eot, out: out})
		}
		*hard = true
		m := p.emit(inst{op: iMatch})
		return p.emit(inst{op: iAhead, neg: n.neg, arg: p.comp(n.subs[0], m, hard), out: out})
	case nBehind:
		s, bot := n.set, false
		if n.neg {
			s, bot = not(s), true
		}
		return p.emit(inst{op: iPrev, arg: p.setID(s), eot: bot, out: out})
	case nStart:
		return p.emit(inst{op: iStart, out: out})
	case nBOL:
		return p.emit(inst{op: iBOL, out: out})
	case nEOL:
		return p.emit(inst{op: iNext, arg: p.setID(set{{'\n', '\n'}}), eot: true, out: out})
	case nWordB:
		return p.emit(inst{op: iWordB, neg: n.neg, out: out})
	}
	panic("highlight: node")
}

// oneAhead is the set of characters a lookahead of one character accepts,
// and whether it accepts the end of the text.
func oneAhead(n *node) (s set, eot, ok bool) {
	switch n.op {
	case nSet:
		return n.set, false, true
	case nEOL:
		return set{{'\n', '\n'}}, true, true
	case nGroup:
		return oneAhead(n.subs[0])
	case nAlt:
		for _, a := range n.subs {
			t, e, ok := oneAhead(a)
			if !ok {
				return nil, false, false
			}
			s, eot = union(s, t), eot || e
		}
		return s, eot, true
	}
	return nil, false, false
}

// nullable reports whether n can match nothing.
func nullable(n *node) bool {
	switch n.op {
	case nSet, nBack: // the rules' references are to groups of a character or more
		return false
	case nCat:
		for _, s := range n.subs {
			if !nullable(s) {
				return false
			}
		}
		return true
	case nAlt:
		return slices.ContainsFunc(n.subs, nullable)
	case nLoop:
		return n.min == 0 || nullable(n.subs[0])
	case nGroup:
		return nullable(n.subs[0])
	}
	return true
}
