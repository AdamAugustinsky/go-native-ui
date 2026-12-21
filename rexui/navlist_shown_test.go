package rexui_test

import (
	"math/rand/v2"
	"testing"

	"gonativeui/gpu"
	"gonativeui/rexui"
	"gonativeui/theme"
	"gonativeui/ui"
	"gonativeui/widget/base"
)

// shownFixture is a list of headers, rows in a padded box, rows followed by a
// second box and rows with nothing at all, built whole or with Shown.
type shownFixture struct {
	nav     base.ListNav
	names   []string
	version uint64
	whole   bool // Version 0
	built   int  // rows built in the last frame
}

func (f *shownFixture) build(g *rig) {
	k, c := g.k, g.k.Context()
	theme.At(c, 0, 0, 300, 400)
	c.NextAxis(ui.AxisY)
	c.Push(c.Box(base.Floating, "root"))
	k.NextSize(ui.Pct(1), ui.Grow(1))
	o := rexui.NavListOpts{Gap: 3, Pad: [4]float32{4, 7, 4, 12}, Version: f.version}
	if f.whole {
		o.Version = 0
	}
	l := rexui.BeginNavList(k, "Results", &f.nav, len(f.names), o)
	f.built = 0
	for i, name := range f.names {
		if !l.Shown(i) {
			continue
		}
		f.built++
		kind := int(name[len(name)-1]) % 7
		switch kind {
		case 0:
			l.Header(i, name)
			continue
		case 1: // nothing of it shows
			continue
		}
		if kind == 2 {
			c.NextSize(ui.Pct(1), ui.Children(1))
			c.NextPadding(0, 5, 0, 2)
			c.Push(c.Box(0, "wrap:"+name))
		}
		row := l.Row(i, name, rexui.ListRowOpts{Height: 18 + 7*float32(kind)})
		rexui.Label(k, name, rexui.LabelOpts{Color: row.Text()})
		l.EndRow()
		if kind == 2 {
			c.Pop()
		}
		if kind == 3 {
			k.NextWidth(ui.Pct(1))
			rexui.Label(k, "note of "+name, rexui.LabelOpts{Wrap: true})
		}
	}
	rexui.EndNavList(k, &l)
	c.Pop()
}

// drawn is the frame's quads, or its text alone.
func drawn(g *rig, text bool) []gpu.Quad {
	var qs []gpu.Quad
	for _, q := range g.list.Quads {
		if !text || q.Mode != gpu.ModeShape {
			qs = append(qs, q)
		}
	}
	return qs
}

// TestNavListShownDrawsTheSame: a list whose rows out of view are left out
// draws what the whole list draws, frame by frame, and its selection goes to
// the same rows, through the wheel, the keys, type-to-find, clicks, rows that
// come, go and change their height, and views that change their width.
func TestNavListShownDrawsTheSame(t *testing.T) {
	rnd := rand.New(rand.NewPCG(5, 6))
	letter := func() string { return string(rune('a' + rnd.IntN(26))) }
	var names []string
	for range 150 {
		names = append(names, letter()+letter()+" row "+letter())
	}
	a := &shownFixture{names: names, version: 1, whole: true}
	b := &shownFixture{names: names, version: 1}
	ga, gb := newRig(t, theme.Light, nil, a.build), newRig(t, theme.Light, nil, b.build)
	both := func(what string, do func(g *rig)) {
		t.Helper()
		do(ga)
		do(gb)
		if a.nav.Sel != b.nav.Sel {
			t.Fatalf("%s: row %d is selected, want %d", what, b.nav.Sel, a.nav.Sel)
		}
		// At rest all is the same. While something moves, a glide's offset is
		// a fraction and text rounds to a pixel, and the fill of a row that
		// went out of view and came back does not go on fading.
		moving, tol := ga.c.Animating(), float32(0.01)
		if moving {
			tol = 1.01
		}
		qa, qb := drawn(ga, moving), drawn(gb, moving)
		if len(qa) != len(qb) {
			t.Fatalf("%s: %d quads, want %d", what, len(qb), len(qa))
		}
		for i := range qa {
			for j := range qa[i].Rect {
				if d := qa[i].Rect[j] - qb[i].Rect[j]; d > tol || d < -tol {
					t.Fatalf("%s: quad %d at %v, want %v", what, i, qb[i].Rect, qa[i].Rect)
				}
			}
			if qa[i].Mode != qb[i].Mode || qa[i].Color != qb[i].Color {
				t.Fatalf("%s: quad %d is %+v, want %+v", what, i, qb[i], qa[i])
			}
		}
	}
	frame := func(g *rig) { g.frame() }
	keys := []ui.KeyCode{ui.KeyDown, ui.KeyUp, ui.KeyPageDown, ui.KeyPageUp, ui.KeyHome, ui.KeyEnd}
	both("a click", func(g *rig) { g.click(100, 200) })
	least := len(names)
	for range 700 {
		switch n := rnd.IntN(20); {
		case n < 7:
			d := float32(rnd.IntN(500) - 250)
			both("the wheel", func(g *rig) {
				g.in.MouseX, g.in.MouseY = 100, 200
				g.in.ScrollY = d
				g.frame()
			})
		case n < 13:
			k := keys[rnd.IntN(len(keys))]
			both("a key", func(g *rig) { g.key(k, 0) })
		case n < 14:
			s := letter()
			both("typing", func(g *rig) { g.typeText(s) })
		case n < 15:
			y := float32(20 + rnd.IntN(360))
			both("a click", func(g *rig) { g.click(100, y) })
		case n < 16: // rows change
			names = append([]string(nil), names...)
			i := rnd.IntN(len(names))
			switch rnd.IntN(3) {
			case 0:
				names = append(names[:i], names[i+1:]...)
			case 1:
				names[i] = letter() + " again " + letter()
			case 2:
				names = append(names, names[i]+letter())
				names[i], names[len(names)-1] = names[len(names)-1], names[i]
			}
			a.names, b.names = names, names
			b.version++
			both("other rows", frame)
		}
		for range rnd.IntN(12) {
			both("a frame", frame)
		}
		least = min(least, b.built)
	}
	both("the end", func(g *rig) { g.settle() })
	if err := gb.c.Verify(); err != nil {
		t.Error(err)
	}
	if least > 45 {
		t.Errorf("a frame builds at least %d of %d rows", least, len(names))
	}
	if allocs := testing.AllocsPerRun(20, gb.frame); allocs != 0 {
		t.Errorf("a still frame allocates %v times", allocs)
	}
}
