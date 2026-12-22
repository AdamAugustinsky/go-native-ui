package main

import (
	"io/fs"
	"testing"
	"time"
)

func TestParseSession(t *testing.T) {
	got, err := parseSession("# open\nclick ListItem \"Launch meeting\" # the note\n\nrepeat 2\nscroll List \"\" -40 x 3\nrepeat 2\nsleep 5ms\nend\nend\nsample scrolled\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1+2*(1+2)+1 {
		t.Fatalf("%d steps: %+v", len(got), got)
	}
	if s := got[0].step; s.Action != "click" || s.Role != "ListItem" || s.Name != "Launch meeting" {
		t.Errorf("click: %+v", s)
	}
	if s := got[4].step; s.Action != "scroll" || s.Dy != -40 || s.N != 3 {
		t.Errorf("the second scroll: %+v", s)
	}
	if got[6].sleep != 5*time.Millisecond || got[7].sample != "scrolled" {
		t.Errorf("the end: %+v", got[6:])
	}
	for _, bad := range []string{"repeat 2\nsettle", "end", "repeat 0\nend", "fly", "click \"Button", "sleep", "scroll List \"\" -4 x y",
		"repeat 100000\nsettle\nsettle\nend"} {
		if l, err := parseSession(bad); err == nil {
			t.Errorf("%q: no error, %d steps", bad, len(l))
		}
	}
}

func TestBuiltinSessionsParse(t *testing.T) {
	names, err := fs.Glob(builtin, "sessions/*.txt")
	if err != nil || len(names) == 0 {
		t.Fatalf("sessions: %v, %v", names, err)
	}
	for _, n := range names {
		b, _ := builtin.ReadFile(n)
		if l, err := parseSession(string(b)); err != nil || len(l) == 0 {
			t.Errorf("%s: %d steps, %v", n, len(l), err)
		}
	}
}

func TestParseSplit(t *testing.T) {
	s, err := parseSplit([]byte(`{"processes":[{"footprint":1000,"regions":[
		{"name":"__TEXT /a/my app","addr":1},{"name":"__DATA /a/my app","addr":2,"dirty":10},
		{"name":"__DATA /usr/lib/x.dylib","addr":3,"dirty":20},{"name":"Untagged","addr":4415389696,"dirty":100},
		{"name":"Untagged","addr":1374389534720,"dirty":200,"swapped":300},{"name":"IOSurface","dirty":40,"reclaimable":9},
		{"name":"Owned physical footprint (unmapped) (graphics)","dirty":50},{"name":"Malloc Small","dirty":60},
		{"name":"Stack","dirty":70},{"name":"page table","dirty":150}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	want := [numKinds]uint64{goHeap: 500, goRuntime: 100, goBinary: 10, graphics: 90, malloc: 60, stacks: 70, systemData: 20, other: 150}
	if s.Kinds != want || s.Total != 1000 {
		t.Errorf("got %+v, want %v", s, want)
	}
	if _, err := parseSplit([]byte(`{"processes":[{"footprint":1000,"regions":[]}]}`)); err == nil {
		t.Error("a footprint without its regions was accepted")
	}
}
