package highlight

import (
	"bytes"
	"unicode/utf8"
)

const (
	maxGroups = 16
	// maxSteps bounds one match of a hard rule (some 50 ms; chroma gives one
	// 250 ms): past it the rule does not match.
	maxSteps = 8 << 20
)

// backtracker matches one rule, trying its ways in order: for the groups of a
// match the automaton found, and for the rules the automaton cannot run.
type backtracker struct {
	groups [2 * maxGroups]int32 // the start and end of each group, -1 for none
	stack  []retry
	seen   []uint64 // a bit per instruction and position, when the end is known
	steps  int
}

// retry is a way not tried yet, or with pc < 0 a group's old value.
type retry struct {
	pc  int32 // or ^slot
	pos int32
}

// match matches the code at pc against text at at. With to >= 0 the match is
// known to end there, which bounds the search to a visit of each instruction
// at each position.
func (b *backtracker) match(a *automaton, pc uint32, text []byte, at, to int) (end int, ok bool) {
	for i := range b.groups {
		b.groups[i] = -1
	}
	b.steps = maxSteps
	if to >= 0 {
		n := (len(a.code)*(to-at+1) + 63) / 64
		if cap(b.seen) < n {
			b.seen = make([]uint64, n)
		}
		b.seen = b.seen[:n]
		clear(b.seen)
	}
	b.stack = b.stack[:0]
	return b.run(a, pc, text, at, at, to)
}

func (b *backtracker) run(a *automaton, start uint32, text []byte, from, pos, to int) (int, bool) {
	bottom := len(b.stack)
	limit := len(text)
	if to >= 0 {
		limit = to
	}
	pc := start
	for {
		i := &a.code[pc]
		ok := false
		b.steps--
		switch i.op {
		case iSet:
			if pos < limit {
				c, n := uint8(0), 1
				if t := text[pos]; t < utf8.RuneSelf {
					c = a.ascii[t]
				} else {
					var r rune
					r, n = utf8.DecodeRune(text[pos:])
					c = a.classOf(r)
				}
				if ok = a.has(i.arg, c); ok {
					pos += n
				}
			}
		case iSplit:
			ok = true
			if to >= 0 {
				bit := int(pc)*(to-from+1) + pos - from
				if ok = b.seen[bit>>6]>>(bit&63)&1 == 0; ok {
					b.seen[bit>>6] |= 1 << (bit & 63)
				}
			}
			if ok {
				b.stack = append(b.stack, retry{int32(i.arg), int32(pos)})
			}
		case iSave:
			b.stack = append(b.stack, retry{^int32(i.arg), b.groups[i.arg]})
			b.groups[i.arg] = int32(pos)
			ok = true
		case iMatch:
			if to < 0 || pos == to {
				b.stack = b.stack[:bottom]
				return pos, true
			}
		case iAhead:
			_, m := b.run(a, i.arg, text, from, pos, -1)
			ok = m != i.neg
		case iBack:
			if lo, hi := b.groups[2*i.arg], b.groups[2*i.arg+1]; lo >= 0 && hi >= lo {
				if ok = bytes.HasPrefix(text[pos:limit], text[lo:hi]); ok {
					pos += int(hi - lo)
				}
			}
		default:
			c := uint8(eotClass)
			if pos < len(text) {
				if t := text[pos]; t < utf8.RuneSelf {
					c = a.ascii[t]
				} else {
					r, _ := utf8.DecodeRune(text[pos:])
					c = a.classOf(r)
				}
			}
			ok = a.holds(i, a.before(text, pos), c)
		}
		if ok && b.steps > 0 {
			pc = i.out
			continue
		}
		for { // the last way not tried
			if len(b.stack) == bottom || b.steps <= 0 {
				b.stack = b.stack[:bottom]
				return 0, false
			}
			r := b.stack[len(b.stack)-1]
			b.stack = b.stack[:len(b.stack)-1]
			if r.pc >= 0 {
				pc, pos = uint32(r.pc), int(r.pos)
				break
			}
			b.groups[^r.pc] = r.pos
		}
	}
}
