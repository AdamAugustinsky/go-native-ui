package fixchain

import (
	"bytes"
	"errors"
	"fmt"
)

// decoded is what dyld would make of a pointer: a target address, or an
// imported symbol.
type decoded struct {
	addr, target uint64
	sym          symbol
	bind         bool
}

// decode follows the chains of an executable, as dyld does.
func decode(b []byte) ([]decoded, error) {
	var segs []segment
	table := 0
	for p, n := headerSize, le.Uint32(b[16:]); n > 0; n-- {
		switch le.Uint32(b[p:]) {
		case lcSegment64:
			segs = append(segs, segment{vmaddr: le.Uint64(b[p+24:]), off: le.Uint64(b[p+40:]), size: le.Uint64(b[p+48:])})
		case lcChainedFixups:
			table = int(le.Uint32(b[p+8:]))
		}
		p += int(le.Uint32(b[p+4:]))
	}
	if table == 0 {
		return nil, errors.New("no chained fixups")
	}
	base := (&image{segs: segs}).base()
	t := b[table:]
	starts, imports, names := t[le.Uint32(t[4:]):], t[le.Uint32(t[8:]):], t[le.Uint32(t[12:]):]
	var out []decoded
	for i, s := range segs {
		o := le.Uint32(starts[4+4*i:])
		if o == 0 {
			continue
		}
		seg := starts[o:]
		if le.Uint64(seg[8:]) != s.vmaddr-base {
			return nil, fmt.Errorf("segment %d starts elsewhere", i)
		}
		for page := range uint64(le.Uint16(seg[20:])) {
			at := uint64(le.Uint16(seg[22+2*page:]))
			if at == pageStartNone {
				continue
			}
			for {
				off := page*pageSize + at
				v := le.Uint64(b[s.off+off:])
				d := decoded{addr: s.vmaddr + off, bind: v&bindBit != 0}
				if d.bind {
					imp := le.Uint32(imports[4*(v&0xffffff):])
					name, ordinal := names[imp>>9:], int(uint8(imp))
					if ordinal > maxOrdinal { // -1 to -3
						ordinal -= 256
					}
					d.sym = symbol{string(name[:bytes.IndexByte(name, 0)]), ordinal, imp>>8&1 != 0}
				} else {
					d.target = v&targetMask + base
				}
				out = append(out, d)
				next := v >> nextShift & 0xfff * 4
				if next == 0 {
					break
				}
				at += next
			}
		}
	}
	return out, nil
}

// verify checks that the chains of out hold m's fixups, whose pointers had
// the values want, and no others.
func verify(out []byte, m *image, want []uint64) error {
	got, err := decode(out)
	if err != nil {
		return err
	}
	if len(got) != len(m.fixups) {
		return fmt.Errorf("%d pointers in the chains, want %d", len(got), len(m.fixups))
	}
	for i, f := range m.fixups {
		switch g := got[i]; {
		case g.addr != f.addr:
			return fmt.Errorf("a pointer at %#x, want one at %#x", g.addr, f.addr)
		case g.bind != (f.sym >= 0):
			return fmt.Errorf("the pointer at %#x changed its kind", f.addr)
		case g.bind && g.sym != m.syms[f.sym]:
			return fmt.Errorf("the pointer at %#x is %v, want %v", f.addr, g.sym, m.syms[f.sym])
		case !g.bind && g.target != want[i]:
			return fmt.Errorf("the pointer at %#x points to %#x, want %#x", f.addr, g.target, want[i])
		}
	}
	return nil
}
