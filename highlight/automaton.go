package highlight

import (
	"slices"
	"unicode/utf8"
)

// automaton matches every rule of one lexer state at once. The first rule
// that matches wins, however long its match, and within a rule the way a
// backtracking engine would find first: an ordered list of instructions is a
// state of the automaton, and a transition on one class of characters is
// worked out once, when text first needs it, and then is a table look-up. So
// a token costs a look-up per byte, not a try of each of 30 expressions
// (Go source: 1.0 MB/s with chroma's engine).
//
// Assertions about the character before (^, \b) are kept in the state as the
// bits of ctx; those about the next one are settled by the transition on it,
// so a match is known one character after its end.
type automaton struct {
	prog
	rules  []int32    // the rules of the state, in order: indexes into language.rules
	starts []uint32   // where each one's code starts
	easy   []uint32   // the starts of those the automaton runs
	hard   []hardRule // the others, for the backtracker

	// Characters no set tells apart are one class. in[class*words:] is the
	// sets that hold it, a bit each.
	ascii   [utf8.RuneSelf]uint8
	reps    []rune  // one character of each class; eot for the end of the text
	ctx     []uint8 // the ctx bits after a character of the class
	in      []uint64
	words   int
	beyond  [64]classed // the last characters beyond ASCII, by their low bits
	behind  []uint32    // the sets of iPrev, by ctx bit from ctxPrev
	needs   []uint8     // by instruction: the ctx bits its assertions read
	ctxMask uint8

	shift uint
	trans []uint32 // [state<<shift | class]: next state << ruleBits | rule + 1
	lists []uint32 // the states' instructions, one state after another
	at    []uint32 // where each state's list starts, and the end of the last
	sctx  []uint8  // by state
	index map[string]uint32
	start [256]uint32 // by ctx: state + 1

	next      []uint32
	mark, nmk []uint32 // the epoch each instruction was last visited and added in
	epoch     uint32
	stack     []uint32
	key       []byte
}

type classed struct {
	r rune
	c uint8
}

// hardRule is a rule the automaton cannot run (a back reference, a lookahead
// of several characters), with the characters it can start with.
type hardRule struct {
	alt   int32 // its place in rules
	any   bool
	other bool // a character beyond ASCII
	first [2]uint64
}

const (
	eot       = rune(-1)
	eotClass  = 0
	ruleBits  = 9
	unsetNext = ^uint32(0)
	maxStates = 4096 // then the table starts over

	ctxStart = 1 << 0
	ctxBOL   = 1 << 1
	ctxWord  = 1 << 2
	ctxPrev  = 3 // the first bit of behind
)

func newAutomaton(l *language, rules []int32) *automaton {
	a := &automaton{rules: rules}
	if len(rules) >= 1<<ruleBits {
		panic("highlight: too many rules in a state")
	}
	for i, r := range rules {
		n, _, err := parse(l.rules[r].pattern, l.fold, l.dotAll, l.multi)
		if err != nil {
			panic(err)
		}
		hard := false
		s := a.comp(n, a.emit(inst{op: iMatch, arg: uint32(i)}), &hard)
		a.starts = append(a.starts, s)
		if hard {
			a.hard = append(a.hard, a.firstOf(int32(i), s))
		} else {
			a.easy = append(a.easy, s)
		}
	}
	a.classes()
	a.mark, a.nmk = make([]uint32, len(a.code)), make([]uint32, len(a.code))
	a.reset()
	return a
}

// firstOf finds what the code at pc can start with, taking every assertion
// to hold.
func (a *automaton) firstOf(alt int32, pc uint32) hardRule {
	h := hardRule{alt: alt}
	seen := make([]bool, len(a.code))
	var walk func(pc uint32)
	walk = func(pc uint32) {
		if seen[pc] {
			return
		}
		seen[pc] = true
		switch i := &a.code[pc]; i.op {
		case iSet:
			s := a.sets[i.arg]
			for c := rune(0); c < utf8.RuneSelf; c++ {
				if s.has(c) {
					h.first[c>>6] |= 1 << (c & 63)
				}
			}
			h.other = h.other || s[len(s)-1].hi >= utf8.RuneSelf
		case iMatch, iBack:
			h.any = true
		case iSplit:
			walk(i.arg)
			walk(i.out)
		default:
			walk(i.out)
		}
	}
	walk(pc)
	return h
}

// classes splits the characters into classes and finds what each
// instruction's assertions read.
func (a *automaton) classes() {
	word, line := a.setID(setWord), a.setID(set{{'\n', '\n'}})
	direct := make([]uint8, len(a.code))
	for pc := range a.code {
		switch i := &a.code[pc]; i.op {
		case iStart:
			direct[pc] = ctxStart
		case iBOL:
			direct[pc] = ctxBOL
		case iWordB:
			direct[pc] = ctxWord
		case iPrev:
			k := slices.Index(a.behind, i.arg)
			if k < 0 {
				k = len(a.behind)
				a.behind = append(a.behind, i.arg)
			}
			if ctxPrev+k > 7 {
				panic("highlight: too many lookbehinds")
			}
			direct[pc] = 1<<(ctxPrev+k) | ctxStart
		}
		a.ctxMask |= direct[pc]
	}
	a.needs = direct
	for again := true; again; { // to the fixed point over the ways that read no character
		again = false
		for pc := range a.code {
			i := &a.code[pc]
			n := a.needs[pc]
			switch i.op {
			case iSet, iMatch:
				continue
			case iSplit:
				n |= a.needs[i.arg]
			}
			if n |= a.needs[i.out]; n != a.needs[pc] {
				a.needs[pc], again = n, true
			}
		}
	}

	a.words = (len(a.sets) + 63) / 64
	a.reps, a.ctx, a.in = []rune{eot}, []uint8{0}, make([]uint64, a.words)
	for c := range a.ascii {
		a.ascii[c] = a.addClass(rune(c), word, line)
	}
}

// addClass is the class of r, a new one if no class has its sets.
func (a *automaton) addClass(r rune, word, line uint32) uint8 {
	n := len(a.in)
	a.in = append(a.in, make([]uint64, a.words)...)
	sets := a.in[n:]
	for i, s := range a.sets {
		if s.has(r) {
			sets[i>>6] |= 1 << (i & 63)
		}
	}
	for c := 1; c < len(a.reps); c++ {
		if slices.Equal(a.in[c*a.words:(c+1)*a.words], sets) {
			a.in = a.in[:n]
			return uint8(c)
		}
	}
	if len(a.reps) > 255 {
		panic("highlight: too many classes")
	}
	var x uint8
	if a.sets[line].has(r) {
		x |= ctxBOL
	}
	if a.sets[word].has(r) {
		x |= ctxWord
	}
	for k, s := range a.behind {
		if a.sets[s].has(r) {
			x |= 1 << (ctxPrev + k)
		}
	}
	a.reps, a.ctx = append(a.reps, r), append(a.ctx, x)
	return uint8(len(a.reps) - 1)
}

// classOf is the class of a character beyond ASCII.
func (a *automaton) classOf(r rune) uint8 {
	k := &a.beyond[r&63]
	if k.r != r {
		k.r, k.c = r, a.addClass(r, a.setID(setWord), a.setID(set{{'\n', '\n'}}))
		if len(a.reps) > 1<<a.shift {
			a.reset() // wider rows
		}
	}
	return k.c
}

// has reports whether set s holds the characters of class c.
func (a *automaton) has(s uint32, c uint8) bool {
	return a.in[int(c)*a.words+int(s>>6)]>>(s&63)&1 != 0
}

// reset forgets the states and transitions.
func (a *automaton) reset() {
	a.shift = 0
	for 1<<a.shift < len(a.reps)+3 { // room for the first classes beyond ASCII
		a.shift++
	}
	a.trans, a.lists, a.at, a.sctx = a.trans[:0], a.lists[:0], append(a.at[:0], 0), a.sctx[:0]
	a.index = make(map[string]uint32)
	a.start = [256]uint32{}
	a.state(nil, 0) // 0: nothing can match any more
}

// state is the number of the state with the given instructions and context.
func (a *automaton) state(list []uint32, ctx uint8) uint32 {
	var need uint8
	for _, pc := range list {
		need |= a.needs[pc]
	}
	ctx &= need
	k := append(a.key[:0], ctx)
	for _, pc := range list {
		k = append(k, byte(pc), byte(pc>>8), byte(pc>>16))
	}
	a.key = k
	if s, ok := a.index[string(k)]; ok {
		return s
	}
	s := uint32(len(a.sctx))
	a.index[string(k)] = s
	a.lists = append(a.lists, list...)
	a.at = append(a.at, uint32(len(a.lists)))
	a.sctx = append(a.sctx, ctx)
	for range 1 << a.shift {
		a.trans = append(a.trans, unsetNext)
	}
	return s
}

// holds reports whether the assertion i holds between a character that left
// ctx and one of class c.
func (a *automaton) holds(i *inst, ctx, c uint8) bool {
	switch i.op {
	case iStart:
		return ctx&ctxStart != 0
	case iBOL:
		return ctx&ctxBOL != 0
	case iNext:
		return c == eotClass && i.eot || c != eotClass && a.has(i.arg, c)
	case iPrev:
		if ctx&ctxStart != 0 {
			return i.eot
		}
		return ctx>>(ctxPrev+slices.Index(a.behind, i.arg))&1 != 0
	case iWordB:
		return (ctx&ctxWord != 0) != (a.ctx[c]&ctxWord != 0) != i.neg
	}
	return true
}

// step works out the transition from state s on class c.
func (a *automaton) step(s uint32, c uint8) uint32 {
	a.epoch++
	if a.epoch == 0 {
		clear(a.mark)
		clear(a.nmk)
		a.epoch = 1
	}
	ctx, rule := a.sctx[s], uint32(0)
	next := a.next[:0]
	list := a.lists[a.at[s]:a.at[s+1]]
search:
	for _, pc := range list {
		stack := append(a.stack[:0], pc)
		for len(stack) > 0 {
			pc := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if a.mark[pc] == a.epoch {
				continue
			}
			a.mark[pc] = a.epoch
			switch i := &a.code[pc]; i.op {
			case iSet:
				if c != eotClass && a.has(i.arg, c) && a.nmk[i.out] != a.epoch {
					a.nmk[i.out] = a.epoch
					next = append(next, i.out)
				}
			case iSplit:
				stack = append(stack, i.arg, i.out)
			case iMatch: // what comes after is less preferred
				rule = i.arg + 1
				a.stack = stack
				break search
			default:
				if a.holds(i, ctx, c) {
					stack = append(stack, i.out)
				}
			}
		}
		a.stack = stack
	}
	a.next = next
	t := a.state(next, a.ctx[c])<<ruleBits | rule
	a.trans[s<<a.shift|uint32(c)] = t
	return t
}

// before is the context at text[at:].
func (a *automaton) before(text []byte, at int) uint8 {
	if at == 0 {
		return ctxStart | ctxBOL
	}
	if b := text[at-1]; b < utf8.RuneSelf {
		return a.ctx[a.ascii[b]]
	}
	r, _ := utf8.DecodeLastRune(text[:at])
	return a.ctx[a.classOf(r)]
}

// match finds the first of the easy rules that matches text at at: its place
// in rules (-1 for none) and the end of its match.
func (a *automaton) match(text []byte, at int) (alt int32, end int) {
	alt = -1
	if len(a.easy) == 0 {
		return
	}
	ctx := a.before(text, at) & a.ctxMask
	s := a.start[ctx]
	if s == 0 {
		s = a.state(a.easy, ctx) + 1
		a.start[ctx] = s
	}
	s--
	trans, shift := a.trans, a.shift
	for i := at; ; {
		c, n := uint8(eotClass), 1
		if i < len(text) {
			if b := text[i]; b < utf8.RuneSelf {
				c = a.ascii[b]
			} else {
				var r rune
				r, n = utf8.DecodeRune(text[i:])
				if c = a.classOf(r); a.shift != shift { // the states are gone: start again
					return a.match(text, at)
				}
			}
		}
		t := trans[s<<shift|uint32(c)]
		if t == unsetNext {
			if len(a.sctx) >= maxStates {
				list, x := slices.Clone(a.lists[a.at[s]:a.at[s+1]]), a.sctx[s]
				a.reset()
				s = a.state(list, x)
			}
			t = a.step(s, c)
			trans = a.trans
		}
		if r := t & (1<<ruleBits - 1); r != 0 {
			alt, end = int32(r-1), i
		}
		if s = t >> ruleBits; s == 0 {
			return
		}
		i += n
	}
}

// startsWith reports whether h can match text that starts with c (eot at
// its end).
func (h *hardRule) startsWith(text []byte) bool {
	switch {
	case h.any:
		return true
	case len(text) == 0:
		return false
	case text[0] < utf8.RuneSelf:
		return h.first[text[0]>>6]>>(text[0]&63)&1 != 0
	}
	return h.other
}
