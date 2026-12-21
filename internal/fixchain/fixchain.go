// Package fixchain rewrites the dyld information of an executable that Go
// linked for macOS as chained fixups.
//
// A position-independent executable holds pointers that dyld must slide to
// where the program was loaded: 38,000 of them in the notes example, 150,000
// in Zap, nearly all in the type data of __DATA_CONST. Go's linker lists them
// in the old LC_DYLD_INFO_ONLY form, which dyld applies at launch: it writes
// to every one of those pages, and they stay in the process's footprint for
// good. The form Apple's linker has written since macOS 12 threads each page's
// pointers into a chain. From macOS 13 the kernel then slides a page when it
// is first read, and the page stays clean: it is not charged to the process
// and can be dropped and read again.
//
// Measured on an M4: Zap's demo 62.3 → 58.5 MB of phys_footprint (3.8 → 0.7 MB
// of it the executable's data) and an executable 1 MB smaller; the notes
// example 37.7 → 37.2 MB.
package fixchain

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
)

// Load commands and constants of <mach-o/loader.h>, <mach-o/fixup-chains.h>.
const (
	magic64  = 0xfeedfacf
	cpuARM64 = 0x0100000c

	lcReqDyld       = 0x80000000
	lcSymtab        = 0x2
	lcUnixThread    = 0x5
	lcDysymtab      = 0xb
	lcLoadDylib     = 0xc
	lcLoadDylinker  = 0xe
	lcSegment64     = 0x19
	lcUUID          = 0x1b
	lcCodeSignature = 0x1d
	lcFuncStarts    = 0x26
	lcDataInCode    = 0x29
	lcSourceVersion = 0x2a
	lcBuildVersion  = 0x32
	lcLoadWeakDylib = 0x18 | lcReqDyld
	lcRpath         = 0x1c | lcReqDyld
	lcDyldInfoOnly  = 0x22 | lcReqDyld
	lcMain          = 0x28 | lcReqDyld
	lcExportsTrie   = 0x33 | lcReqDyld
	lcChainedFixups = 0x34 | lcReqDyld

	platformMacOS = 1
	minMacOS      = 12 << 16 // the first to read chainedPtr64Offset

	headerSize = 32
	pageSize   = 0x4000

	chainedPtr64Offset = 6      // DYLD_CHAINED_PTR_64_OFFSET: a target is an offset from the image's start
	chainedImport      = 1      // DYLD_CHAINED_IMPORT
	pageStartNone      = 0xffff // DYLD_CHAINED_PTR_START_NONE
	maxOrdinal         = 0xf0   // of a library; the special ones are above, as negative bytes
	bindBit            = 1 << 63
	nextShift          = 51 // the distance to the next pointer of the page, in 4-byte steps
	targetMask         = 1<<36 - 1
)

var le = binary.LittleEndian

// ErrNotNeeded is returned for an executable that has chained fixups.
var ErrNotNeeded = errors.New("fixchain: the executable has chained fixups already")

// Stats says what Rewrite did.
type Stats struct {
	Rebases, Binds int // pointers to slide, and to fill with an imported symbol's address
	Before, After  int // the file's size
}

type segment struct {
	vmaddr, vmsize, off, size uint64
	cmd                       int // where its load command is
}

// symbol is an imported symbol: its library's ordinal (or a special one, ≤ 0).
type symbol struct {
	name    string
	ordinal int
	weak    bool
}

// fixup is a pointer dyld fills in: a rebase (sym -1), or a bind.
type fixup struct {
	addr uint64
	sym  int
}

// blob is a table of __LINKEDIT that a load command points to.
type blob struct{ at, size int }

type image struct {
	b         []byte
	cmds      int // bytes of load commands
	segs      []segment
	info, sig int // LC_DYLD_INFO_ONLY's and LC_CODE_SIGNATURE's place, 0: none
	blobs     []blob
	fixups    []fixup
	syms      []symbol
}

// Rewrite returns the thin arm64 executable exe with chained fixups instead of
// LC_DYLD_INFO_ONLY. The result is not signed and must be, or it will not
// start. exe is left alone. Rewrite refuses what it does not know rather than
// guess, and reads its own result back before returning it: every pointer must
// be there, with the target it had.
func Rewrite(exe []byte) ([]byte, Stats, error) {
	m, err := parse(bytes.Clone(exe))
	if err != nil {
		return nil, Stats{}, err
	}
	want := make([]uint64, len(m.fixups)) // the targets, which the chains overwrite
	for i, f := range m.fixups {
		at, err := m.fileOffset(f.addr)
		if err != nil {
			return nil, Stats{}, err
		}
		want[i] = le.Uint64(m.b[at:])
	}
	out, err := m.rewrite()
	if err != nil {
		return nil, Stats{}, err
	}
	if err := verify(out, m, want); err != nil {
		return nil, Stats{}, fmt.Errorf("fixchain: the result does not check out: %w", err)
	}
	st := Stats{Before: len(exe), After: len(out)}
	for _, f := range m.fixups {
		if f.sym < 0 {
			st.Rebases++
		} else {
			st.Binds++
		}
	}
	return out, st, nil
}

// parse reads the load commands and the fixups.
func parse(b []byte) (*image, error) {
	if len(b) < headerSize || le.Uint32(b) != magic64 || le.Uint32(b[4:]) != cpuARM64 {
		return nil, errors.New("fixchain: not a thin arm64 Mach-O file")
	}
	m := &image{b: b, cmds: int(le.Uint32(b[20:]))}
	if m.cmds > len(b)-headerSize {
		return nil, errors.New("fixchain: truncated load commands")
	}
	p, end := headerSize, headerSize+m.cmds
	for range le.Uint32(b[16:]) {
		if p+8 > end {
			return nil, errors.New("fixchain: truncated load commands")
		}
		cmd, size := le.Uint32(b[p:]), int(le.Uint32(b[p+4:]))
		if size < 8 || size > end-p || size < minSize(cmd) {
			return nil, fmt.Errorf("fixchain: load command %#x has size %d", cmd, size)
		}
		field := func(o int) int { return int(le.Uint32(b[p+o:])) }
		switch cmd {
		case lcSegment64:
			m.segs = append(m.segs, segment{le.Uint64(b[p+24:]), le.Uint64(b[p+32:]), le.Uint64(b[p+40:]), le.Uint64(b[p+48:]), p})
		case lcDyldInfoOnly:
			m.info = p
		case lcCodeSignature:
			m.sig = p
		case lcSymtab:
			m.blobs = append(m.blobs, blob{p + 8, field(12) * 16}, blob{p + 16, field(20)})
		case lcDysymtab: // the indirect symbols; the other tables are for relocatable files
			m.blobs = append(m.blobs, blob{p + 56, field(60) * 4})
			for _, n := range [...]int{36, 44, 52, 68, 76} {
				if field(n) != 0 {
					return nil, errors.New("fixchain: LC_DYSYMTAB has relocations or modules")
				}
			}
		case lcFuncStarts, lcDataInCode:
			m.blobs = append(m.blobs, blob{p + 8, field(12)})
		case lcChainedFixups:
			return nil, ErrNotNeeded
		case lcBuildVersion:
			if field(8) != platformMacOS || field(12) < minMacOS {
				return nil, errors.New("fixchain: not made for macOS 12 or later")
			}
		case lcMain, lcUnixThread, lcLoadDylib, lcLoadWeakDylib, lcLoadDylinker, lcUUID, lcSourceVersion, lcRpath:
			// nothing of theirs is in __LINKEDIT
		default:
			return nil, fmt.Errorf("fixchain: unknown load command %#x", cmd)
		}
		p += size
	}
	if m.info == 0 {
		return nil, errors.New("fixchain: no LC_DYLD_INFO_ONLY")
	}
	if len(m.segs) < 2 || string(bytes.TrimRight(b[m.segs[len(m.segs)-1].cmd+8:][:16], "\x00")) != "__LINKEDIT" {
		return nil, errors.New("fixchain: __LINKEDIT is not the last segment")
	}
	for _, s := range m.segs {
		if s.off > uint64(len(b)) || s.size > uint64(len(b))-s.off || s.size > s.vmsize && s.vmsize != 0 {
			return nil, errors.New("fixchain: a segment lies outside the file")
		}
	}
	for _, l := range m.blobs {
		if l.size > 0 && int(le.Uint32(b[l.at:])) > len(b)-l.size {
			return nil, errors.New("fixchain: a table lies outside the file")
		}
	}
	return m, m.readFixups()
}

// minSize is the shortest a load command may be for the fields read from it.
func minSize(cmd uint32) int {
	switch cmd {
	case lcSegment64:
		return 72
	case lcDyldInfoOnly:
		return 48
	case lcDysymtab:
		return 80
	case lcSymtab, lcBuildVersion:
		return 24
	case lcCodeSignature, lcFuncStarts, lcDataInCode:
		return 16
	}
	return 8
}

// opcodes reads the byte code of LC_DYLD_INFO_ONLY.
type opcodes struct {
	b    []byte
	segs []segment
	err  error
}

func (o *opcodes) uleb() uint64 {
	v, n := binary.Uvarint(o.b)
	if n <= 0 {
		o.fail("a bad number")
		return 0
	}
	o.b = o.b[n:]
	return v
}

func (o *opcodes) fail(what string) {
	if o.err == nil {
		o.err = fmt.Errorf("fixchain: dyld opcodes: %s", what)
	}
	o.b = nil
}

// segment is the address of a segment and offset operand.
func (o *opcodes) segment(i byte) uint64 {
	off := o.uleb()
	if int(i) >= len(o.segs) {
		o.fail("no such segment")
		return 0
	}
	return o.segs[i].vmaddr + off
}

// readFixups decodes the rebase and bind opcodes, in address order.
func (m *image) readFixups() error {
	table := func(o int) ([]byte, error) {
		off, n := int(le.Uint32(m.b[m.info+o:])), int(le.Uint32(m.b[m.info+o+4:]))
		if n == 0 {
			return nil, nil
		}
		if off > len(m.b)-n {
			return nil, errors.New("fixchain: dyld information outside the file")
		}
		return m.b[off : off+n], nil
	}
	for _, t := range [...]struct {
		at   int
		name string
	}{{24, "weak binds"}, {32, "lazy binds"}, {40, "exports"}} {
		if d, err := table(t.at); err != nil || len(d) != 0 {
			return fmt.Errorf("fixchain: the executable has %s", t.name)
		}
	}
	d, err := table(8)
	if err != nil {
		return err
	}
	if err := m.readRebases(d); err != nil {
		return err
	}
	if d, err = table(16); err != nil {
		return err
	}
	if err := m.readBinds(d); err != nil {
		return err
	}
	slices.SortFunc(m.fixups, func(a, b fixup) int { return cmp.Compare(a.addr, b.addr) })
	return nil
}

func (m *image) readRebases(d []byte) error {
	o := &opcodes{b: d, segs: m.segs}
	limit := len(m.b) / 8
	var addr uint64
	slide := func(n, skip uint64) {
		if n > uint64(limit) || len(m.fixups) > limit {
			o.fail("more pointers than the file has room for")
			return
		}
		for range n {
			m.fixups = append(m.fixups, fixup{addr, -1})
			addr += 8 + skip
		}
	}
	for len(o.b) > 0 {
		op, imm := o.b[0]&0xf0, o.b[0]&0x0f
		o.b = o.b[1:]
		switch op {
		case 0x00: // done
			o.b = nil
		case 0x10: // set type
			if imm != 1 {
				o.fail("a rebase that is not a pointer")
			}
		case 0x20:
			addr = o.segment(imm)
		case 0x30:
			addr += o.uleb()
		case 0x40:
			addr += uint64(imm) * 8
		case 0x50:
			slide(uint64(imm), 0)
		case 0x60:
			slide(o.uleb(), 0)
		case 0x70:
			slide(1, o.uleb())
		case 0x80:
			n := o.uleb()
			slide(n, o.uleb())
		default:
			o.fail(fmt.Sprintf("unknown rebase %#x", op))
		}
	}
	return o.err
}

func (m *image) readBinds(d []byte) error {
	o := &opcodes{b: d, segs: m.segs}
	index := map[symbol]int{}
	var addr uint64
	var cur symbol
	for len(o.b) > 0 {
		op, imm := o.b[0]&0xf0, o.b[0]&0x0f
		o.b = o.b[1:]
		switch op {
		case 0x00: // done
			o.b = nil
		case 0x10:
			cur.ordinal = int(imm)
		case 0x20:
			cur.ordinal = int(o.uleb())
		case 0x30: // this image, the main executable, or a flat lookup
			cur.ordinal = 0
			if imm != 0 {
				cur.ordinal = int(int8(0xf0 | imm))
			}
		case 0x40:
			n := bytes.IndexByte(o.b, 0)
			if n < 0 {
				o.fail("a name without an end")
				break
			}
			cur.name, cur.weak = string(o.b[:n]), imm&1 != 0
			o.b = o.b[n+1:]
		case 0x50:
			if imm != 1 {
				o.fail("a bind that is not a pointer")
			}
		case 0x70:
			addr = o.segment(imm)
		case 0x80:
			addr += o.uleb()
		case 0x90:
			i, ok := index[cur]
			if !ok {
				i = len(m.syms)
				index[cur] = i
				m.syms = append(m.syms, cur)
			}
			m.fixups = append(m.fixups, fixup{addr, i})
			addr += 8
		default:
			o.fail(fmt.Sprintf("unknown bind %#x", op))
		}
	}
	if o.err == nil && slices.ContainsFunc(m.syms, func(s symbol) bool { return s.ordinal < -3 || s.ordinal > maxOrdinal }) {
		return errors.New("fixchain: a library ordinal does not fit an import")
	}
	return o.err
}

func (m *image) fileOffset(addr uint64) (uint64, error) {
	for _, s := range m.segs {
		if o := addr - s.vmaddr; addr >= s.vmaddr && o < s.size && s.size-o >= 8 {
			return s.off + o, nil
		}
	}
	return 0, fmt.Errorf("fixchain: a pointer at %#x is not in the file", addr)
}

// base is the address of the image's start, the first segment in the file.
func (m *image) base() uint64 {
	for _, s := range m.segs {
		if s.size > 0 {
			return s.vmaddr
		}
	}
	return 0
}

// rewrite threads the chains through the segments and writes __LINKEDIT and
// the load commands anew.
func (m *image) rewrite() ([]byte, error) {
	fix, err := m.chains()
	if err != nil {
		return nil, err
	}
	link := m.segs[len(m.segs)-1]
	pad := func(b []byte) []byte { return append(b, make([]byte, -len(b)&7)...) }
	data := pad(slices.Clone(fix))
	for _, l := range m.blobs {
		if l.size == 0 {
			continue
		}
		old := le.Uint32(m.b[l.at:])
		le.PutUint32(m.b[l.at:], uint32(link.off)+uint32(len(data)))
		data = pad(append(data, m.b[old:][:l.size]...))
	}

	var cmds []byte
	n := uint32(0)
	for p := headerSize; p < headerSize+m.cmds; {
		size := int(le.Uint32(m.b[p+4:]))
		c := m.b[p : p+size]
		switch p {
		case m.info: // 48 bytes become two commands of 16
			for _, e := range [...][4]uint32{
				{lcChainedFixups, 16, uint32(link.off), uint32(len(fix))},
				{lcExportsTrie, 16, uint32(link.off) + uint32(len(data)), 0},
			} {
				for _, v := range e {
					cmds = le.AppendUint32(cmds, v)
				}
				n++
			}
		case m.sig: // void now: codesign adds its own
		default:
			at := len(cmds)
			cmds = append(cmds, c...)
			if p == link.cmd {
				le.PutUint64(cmds[at+32:], (uint64(len(data))+pageSize-1)&^(pageSize-1))
				le.PutUint64(cmds[at+48:], uint64(len(data)))
			}
			n++
		}
		p += size
	}
	area := m.b[headerSize : headerSize+m.cmds]
	clear(area[copy(area, cmds):])
	le.PutUint32(m.b[16:], n)
	le.PutUint32(m.b[20:], uint32(len(cmds)))
	return append(m.b[:link.off:link.off], data...), nil
}

// chains writes the chains into the segments and returns the table that
// describes them (dyld_chained_fixups_header and what it points to).
func (m *image) chains() ([]byte, error) {
	base := m.base()
	starts := make([]byte, 4+4*len(m.segs)) // dyld_chained_starts_in_image
	le.PutUint32(starts, uint32(len(m.segs)))
	rest := m.fixups
	for i, s := range m.segs {
		n := 0
		for n < len(rest) && rest[n].addr-s.vmaddr < s.vmsize {
			n++
		}
		if n == 0 {
			continue
		}
		starts = append(starts, make([]byte, -len(starts)&7)...)
		le.PutUint32(starts[4+4*i:], uint32(len(starts)))
		seg, err := m.chainSegment(s, rest[:n], base)
		if err != nil {
			return nil, err
		}
		starts, rest = append(starts, seg...), rest[n:]
	}
	if len(rest) > 0 {
		return nil, fmt.Errorf("fixchain: a pointer at %#x is in no segment", rest[0].addr)
	}
	starts = append(starts, make([]byte, -len(starts)&3)...)

	names := []byte{0}
	var imports []byte
	for _, s := range m.syms { // dyld_chained_import: ordinal 8 bits, weak 1, name 23
		v := uint32(uint8(s.ordinal)) | uint32(len(names))<<9
		if s.weak {
			v |= 1 << 8
		}
		imports = le.AppendUint32(imports, v)
		names = append(append(names, s.name...), 0)
	}
	if len(names) >= 1<<23 {
		return nil, errors.New("fixchain: too many symbol names")
	}
	const hdr = 32 // dyld_chained_fixups_header, padded to 8 bytes
	out := make([]byte, 0, hdr+len(starts)+len(imports)+len(names))
	for _, v := range [hdr / 4]uint32{0, hdr, uint32(hdr + len(starts)), uint32(hdr + len(starts) + len(imports)), uint32(len(m.syms)), chainedImport} {
		out = le.AppendUint32(out, v)
	}
	return append(append(append(out, starts...), imports...), names...), nil
}

// chainSegment links the pointers of segment s, page by page, and returns
// its dyld_chained_starts_in_segment.
func (m *image) chainSegment(s segment, fix []fixup, base uint64) ([]byte, error) {
	pages := (fix[len(fix)-1].addr-s.vmaddr)/pageSize + 1
	if pages > 0xffff {
		return nil, errors.New("fixchain: a segment has too many pages")
	}
	t := make([]byte, 22+2*pages)
	le.PutUint32(t, uint32(len(t)))
	le.PutUint16(t[4:], pageSize)
	le.PutUint16(t[6:], chainedPtr64Offset)
	le.PutUint64(t[8:], s.vmaddr-base)
	le.PutUint16(t[20:], uint16(pages))
	for i := range pages {
		le.PutUint16(t[22+2*i:], pageStartNone)
	}
	for i, f := range fix {
		o := f.addr - s.vmaddr
		if o%8 != 0 || o+8 > s.size {
			return nil, fmt.Errorf("fixchain: a pointer at %#x is not aligned or not in the file", f.addr)
		}
		if start := t[22+2*(o/pageSize):]; le.Uint16(start) == pageStartNone {
			le.PutUint16(start, uint16(o%pageSize))
		}
		var v uint64
		if i+1 < len(fix) && (fix[i+1].addr-s.vmaddr)/pageSize == o/pageSize {
			next := fix[i+1].addr - f.addr
			if next == 0 {
				return nil, fmt.Errorf("fixchain: two fixups at %#x", f.addr)
			}
			v = next / 4 << nextShift
		}
		at := m.b[s.off+o:]
		if f.sym >= 0 {
			if le.Uint64(at) != 0 {
				return nil, fmt.Errorf("fixchain: the bind at %#x has an addend", f.addr)
			}
			v |= bindBit | uint64(f.sym)
		} else {
			target := le.Uint64(at) - base
			if target > targetMask {
				return nil, fmt.Errorf("fixchain: the pointer at %#x points outside the image", f.addr)
			}
			v |= target
		}
		le.PutUint64(at, v)
	}
	return t, nil
}
