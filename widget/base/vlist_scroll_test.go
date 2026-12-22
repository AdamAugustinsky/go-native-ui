package base

import (
	"math"
	"testing"

	"gonativeui/ui"
)

// Trackpad gestures on a VList: the body latches and rubber-bands like any
// scroll box, its piles (zero-height boxes scrolled to their end) never take
// a gesture, and the items stay together while stretched and after the
// spring, anchored or pinned to the bottom.

// gesture queues one precise trackpad event for the next frame.
func (h *vt) gesture(phase, momentum ui.ScrollPhase, dy float32) {
	h.in.AddScrollEvent(ui.ScrollEvent{DY: dy, Phase: phase, Momentum: momentum, Precise: true})
}

// pull rests the fingers on the list and pulls dy a frame, n times.
func (h *vt) pull(dy float32, n int) {
	h.gesture(ui.PhaseMayBegin, ui.PhaseNone, 0)
	h.frame()
	for i := 0; i < n; i++ {
		p := ui.PhaseChanged
		if i == 0 {
			p = ui.PhaseBegan
		}
		h.gesture(p, ui.PhaseNone, dy)
		h.frame()
	}
}

// release lifts the fingers and runs frames until nothing moves.
func (h *vt) release() {
	h.gesture(ui.PhaseEnded, ui.PhaseNone, 0)
	for i := 0; i < 120; i++ {
		h.frame()
		if !h.c.Animating() {
			return
		}
	}
	h.t.Fatal("the list never settles")
}

func (h *vt) stretch() float64 { _, s := h.c.ScrollStretch(h.v.Body); return s }

// together checks that the items seen in the view sit one under the other.
func (h *vt) together(what string) {
	h.t.Helper()
	var prevB float32
	prev := false
	for i := h.v.First; i < h.v.Last; i++ {
		id := h.st.ID(i)
		r := h.c.Rect(h.box[id])
		seen := r[3] > 0 && r[1] < float32(h.h)
		if seen && prev && math.Abs(float64(r[1]-prevB)) > 0.5 {
			h.t.Fatalf("%s: item %d starts at %v, the one before it ends at %v", what, id, r[1], prevB)
		}
		prevB, prev = r[3], seen
	}
}

func TestVListRubberBandsAtTheTop(t *testing.T) {
	h := newVT(t, 200, VListOpts{})
	h.frames(3)
	h.pull(20, 10)
	s := h.stretch()
	if s >= 0 {
		t.Fatalf("no stretch past the top: %v", s)
	}
	if y := h.y(1000); math.Abs(float64(y)+s) > 1 {
		t.Fatalf("the first item is at %v, want %v below the top", y, -s)
	}
	h.together("stretched")
	if id, off := h.st.Anchor(); id != 1000 || off != 0 {
		t.Fatalf("the anchor moved to %d+%v", id, off)
	}
	h.release()
	if y := h.y(1000); y != 0 || h.stretch() != 0 {
		t.Fatalf("after the spring the first item is at %v (stretch %v)", y, h.stretch())
	}
	h.together("settled")
}

func TestVListRubberBandsAtTheEnd(t *testing.T) {
	h := newVT(t, 200, VListOpts{})
	h.frames(3)
	h.in.AddScroll(0, -1e6, true) // to the end
	h.frames(6)
	if !h.v.AtEnd {
		t.Fatal("not at the end")
	}
	last := h.st.ID(h.v.Len - 1)
	h.pull(-25, 8)
	s := h.stretch()
	if s <= 0 {
		t.Fatalf("no stretch past the end: %v", s)
	}
	if b := h.c.Rect(h.box[last])[3]; math.Abs(float64(b)-(float64(h.h)-s)) > 1 {
		t.Fatalf("the last item ends at %v, want %v", b, float64(h.h)-s)
	}
	h.together("stretched")
	h.release()
	if b := h.c.Rect(h.box[last])[3]; b != float32(h.h) || !h.v.AtEnd {
		t.Fatalf("after the spring the last item ends at %v (at end %v)", b, h.v.AtEnd)
	}
	h.together("settled")
}

func TestVListPinnedRubberBands(t *testing.T) {
	h := newVT(t, 200, VListOpts{StickToBottom: true})
	h.frames(4)
	last := h.st.ID(h.v.Len - 1)
	if b := h.c.Rect(h.box[last])[3]; b != float32(h.h) {
		t.Fatalf("pinned: the last item ends at %v", b)
	}
	h.pull(-25, 8)
	s := h.stretch()
	if s <= 0 {
		t.Fatalf("no stretch past the bottom of a pinned list: %v", s)
	}
	for _, k := range []uint64{3, 4} { // the piles take no gesture
		if p, ok := h.c.BoxOf(ui.KeyN(h.v.okey, k)); ok {
			if _, ps := h.c.ScrollStretch(p); ps != 0 {
				t.Fatalf("a pile is stretched: %v", ps)
			}
		}
	}
	if b := h.c.Rect(h.box[last])[3]; math.Abs(float64(b)-(float64(h.h)-s)) > 1 {
		t.Fatalf("the last item ends at %v, want %v", b, float64(h.h)-s)
	}
	h.together("stretched")
	// a message arrives while stretched: the bottom stays pinned
	h.st.Append([]uint64{5000})
	h.frames(2)
	h.release()
	if b := h.c.Rect(h.box[5000])[3]; b != float32(h.h) || !h.v.AtEnd {
		t.Fatalf("after the spring the new item ends at %v (at end %v)", b, h.v.AtEnd)
	}
	h.together("settled")
	// and a pull the other way leaves the bottom as a scroll does
	h.pull(30, 3)
	h.release()
	if h.v.AtEnd {
		t.Fatal("scrolling up from the bottom did not leave it")
	}
}

// TestVListScrollToLetsGoOfTheStretch: a ScrollTo of a stretched list lands
// its item exactly at the top, while the anchoring of the frames before it
// kept the stretch (TestVListPinnedRubberBands).
func TestVListScrollToLetsGoOfTheStretch(t *testing.T) {
	h := newVT(t, 200, VListOpts{})
	h.frames(3)
	h.pull(20, 10) // the fingers stay down
	if h.stretch() >= 0 {
		t.Fatal("not stretched")
	}
	h.st.ScrollTo(50, AlignStart)
	h.frames(12)
	if y := h.y(h.st.ID(50)); y != 0 || h.stretch() != 0 {
		t.Fatalf("item 50 at %v after ScrollTo (stretch %v), want 0", y, h.stretch())
	}
}

// TestVListRequestAtTheOffsetLetsGoOfTheStretch: Home, or a ScrollTo of the
// item the view is at, lets go of a stretch past the top: while the fingers
// hold it, and while it springs back.
func TestVListRequestAtTheOffsetLetsGoOfTheStretch(t *testing.T) {
	for _, tc := range []struct {
		name    string
		release bool
		request func(h *vt)
	}{
		{"ScrollTo held", false, func(h *vt) { h.st.ScrollTo(0, AlignStart) }},
		{"ScrollTo springing", true, func(h *vt) { h.st.ScrollTo(0, AlignStart) }},
		{"Home held", false, func(h *vt) { h.in.PushKey(ui.KeyEvent{Code: ui.KeyHome, Down: true}) }},
		{"Home springing", true, func(h *vt) { h.in.PushKey(ui.KeyEvent{Code: ui.KeyHome, Down: true}) }},
	} {
		h := newVT(t, 200, VListOpts{})
		h.frames(3)
		h.c.SetFocus(h.v.Key())
		h.frame()
		h.pull(100, 20)
		if h.stretch() > -20 {
			t.Fatalf("%s: stretch %v", tc.name, h.stretch())
		}
		if tc.release {
			h.gesture(ui.PhaseEnded, ui.PhaseNone, 0)
			h.frames(2)
			if h.stretch() == 0 || !h.c.Animating() {
				t.Fatalf("%s: not springing (stretch %v)", tc.name, h.stretch())
			}
		}
		tc.request(h)
		h.frame()
		if y := h.y(1000); y != 0 || h.stretch() != 0 {
			t.Fatalf("%s: the first item at %v, stretch %v; want 0, 0", tc.name, y, h.stretch())
		}
	}
}

// TestVListPileFollowsTheStretch: items prepended while the list is
// stretched past its top go in the pile above the anchor, which sits right
// on the stretched flow, so nothing parts as the stretch springs back.
func TestVListPileFollowsTheStretch(t *testing.T) {
	h := newVT(t, 200, VListOpts{})
	h.frames(3)
	h.pull(100, 20)
	if h.stretch() > -20 {
		t.Fatalf("stretch %v", h.stretch())
	}
	h.edit = func() { h.st.Prepend(seq(1, 30)) }
	h.frame()
	if _, ok := h.box[30]; !ok {
		t.Fatalf("the prepended item above the anchor was not built (%d..%d)", h.v.First, h.v.Last)
	}
	adjacent := func(what string) {
		t.Helper()
		if a, b := h.c.Rect(h.box[30])[3], h.y(1000); math.Abs(float64(a-b)) > 0.5 {
			t.Fatalf("%s: item 30 ends at %v, item 1000 starts at %v (stretch %v)", what, a, b, h.stretch())
		}
		h.together(what)
	}
	adjacent("prepended while stretched")
	h.gesture(ui.PhaseEnded, ui.PhaseNone, 0)
	for i := 0; i < 120 && (i == 0 || h.c.Animating()); i++ {
		h.frame()
		adjacent("springing back")
	}
}

// topItem is the item under the top edge of the view and how far into it (in
// points) the view starts.
func (h *vt) topItem() (id uint64, into float64) {
	h.t.Helper()
	sc := float64(h.sc)
	if sc == 0 {
		sc = 1
	}
	for item, b := range h.box {
		if r := h.c.Rect(b); r[1] <= 0 && r[3] > 0 {
			return item, -float64(r[1]) / sc
		}
	}
	h.t.Fatal("no item at the top of the view")
	return 0, 0
}

// A list scrolled to near its end keeps its place in the content across a zoom
// and back: the same item at the top of the view, as far into it, and not at the
// end of the list that the new scale's layout has not been measured for yet.
func TestVListKeepsItsAnchorAcrossAZoom(t *testing.T) {
	h := newVT(t, 300, VListOpts{})
	h.content = func(id uint64) bool { // the items are laid out in points, as the widgets do
		h.c.NextSize(ui.Px(h.c.Pt(300)), ui.Px(h.c.Pt(h.height(id))))
		h.c.Box(0, "content")
		return true
	}
	h.frames(3)
	h.in.AddScroll(0, -1e6, true) // to the end
	h.frames(8)
	h.in.AddScroll(0, 120, true) // a little back from it
	h.frames(8)
	if h.v.AtEnd {
		t.Fatal("still at the end")
	}
	id0, into0 := h.topItem()
	for _, sc := range []float32{2, 1, 2.5, 1} {
		h.sc = sc
		h.frames(10)
		id, into := h.topItem()
		if id != id0 || math.Abs(into-into0) > 1 {
			t.Fatalf("at scale %v the view starts %.1f pt into item %d, was %.1f pt into item %d", sc, into, id, into0, id0)
		}
		if h.v.AtEnd {
			t.Fatalf("at scale %v the list jumped to its end", sc)
		}
	}
}

// A list given ContentW scrolls sideways, all its items by one offset, those
// in the pile above the anchor too: precise sideways deltas and a wheel's
// sideways notches move it, and a wheel's notches up and down still scroll
// it up and down (the body scrolls on both axes, so they are not turned
// sideways) and keep the sideways offset, as the anchor's restating does.
func TestVListScrollsSidewaysWithContentW(t *testing.T) {
	h := newVT(t, 1000, VListOpts{ContentW: 1000})
	h.c.WheelJumps = true
	h.frames(3)
	h.scrollTo(300, 7)
	xs := func(what string, want float32) {
		t.Helper()
		above := false
		for id, b := range h.box {
			r := h.c.Rect(b)
			if r[0] != want || r[2]-r[0] < 1000 {
				t.Fatalf("%s: item %d spans x %v..%v, want from %v and 1000 wide", what, id, r[0], r[2], want)
			}
			above = above || r[1] < 0
		}
		if !above {
			t.Fatalf("%s: no item of the pile above the anchor was built", what)
		}
	}
	xs("at rest", 0)
	if content, _ := h.c.ScrollExtent(h.v.Body); content[0] != 1000 {
		t.Fatalf("the body's content is %v wide, want 1000", content[0])
	}

	h.in.AddScroll(-120, 0, true)
	h.frame()
	xs("120 px sideways", -120)

	id, y := h.top()
	h.in.AddScroll(0, -1, false) // a wheel's notch down
	h.frame()
	if got := h.y(id); got != y-48 {
		t.Fatalf("a wheel notch moved item %d to y %v, want %v", id, got, y-48)
	}
	xs("after a notch down", -120)

	h.in.AddScroll(1, 0, false) // a notch sideways (Shift with the wheel)
	h.frames(2)
	xs("after a notch back", -72)

	h.in.PushKey(ui.KeyEvent{Code: ui.KeyEnd, Down: true})
	h.c.SetFocus(h.v.Key())
	h.frames(3)
	if !h.v.AtEnd {
		t.Fatal("End did not reach the end")
	}
	for _, b := range h.box {
		if r := h.c.Rect(b); r[0] != -72 {
			t.Fatalf("pinned at the end the items start at x %v, want -72", r[0])
		}
	}
}

// Items built with ItemFixedX in a list given ContentW (a diff's file
// headers) stay put across while the others scroll sideways: as wide as the
// view, at its left, in the flow and in the pile above the anchor, and
// pinned to the end; they still scroll up and down with the rest. Building
// them allocates nothing.
func TestVListItemFixedXStaysPutSideways(t *testing.T) {
	h := newVT(t, 1000, VListOpts{ContentW: 1000})
	h.c.WheelJumps = true
	h.fixed = func(id uint64) bool { return id%7 == 0 }
	h.frames(3)
	h.scrollTo(300, 7)
	h.in.AddScroll(-120, 0, true)
	h.frames(2)
	xs := func(what string) {
		t.Helper()
		var fixedIn, moved bool
		for id, b := range h.box {
			r := h.c.Rect(b)
			if h.fixed(id) {
				if r[0] != 0 || r[2] != float32(h.w) {
					t.Fatalf("%s: fixed item %d spans x %v..%v, want 0..%d", what, id, r[0], r[2], h.w)
				}
				fixedIn = fixedIn || r[1] >= 0
				continue
			}
			if r[0] != -120 || r[2]-r[0] < 1000 {
				t.Fatalf("%s: item %d spans x %v..%v, want from -120 and 1000 wide", what, id, r[0], r[2])
			}
			moved = true
		}
		if !fixedIn || !moved {
			t.Fatalf("%s: the frame built no fixed item in view, or no other", what)
		}
	}
	xs("120 px sideways")
	if content, _ := h.c.ScrollExtent(h.v.Body); content[0] != 1000 {
		t.Fatalf("the body's content is %v wide, want 1000", content[0])
	}
	id, y := h.top()
	h.in.AddScroll(0, -1, false) // a wheel's notch down
	h.frame()
	if got := h.y(id); got != y-48 {
		t.Fatalf("a wheel notch moved item %d to y %v, want %v", id, got, y-48)
	}
	xs("after a notch down")
	above := false
	for id, b := range h.box {
		if r := h.c.Rect(b); h.fixed(id) && r[1] < 0 {
			above = true
		}
	}
	if !above {
		t.Fatal("no fixed item in the pile above the anchor was built")
	}

	h.in.PushKey(ui.KeyEvent{Code: ui.KeyEnd, Down: true})
	h.c.SetFocus(h.v.Key())
	h.frames(3)
	if !h.v.AtEnd {
		t.Fatal("End did not reach the end")
	}
	xs("pinned at the end")

	if n := testing.AllocsPerRun(20, h.frame); n != 0 {
		t.Errorf("%v allocations per frame", n)
	}
}

// TestVListPrependWhileScrolling: an older page that comes while the wheel
// turns, or while its glide runs out, changes nothing of what is seen: the
// list scrolls on as one that held the page from the start.
func TestVListPrependWhileScrolling(t *testing.T) {
	const page = 100
	for _, turns := range []int{3, 60} { // the glide alone; the wheel turning on past the page
		whole, paged := newVT(t, 0, VListOpts{}), newVT(t, 0, VListOpts{})
		whole.st.Append(seq(1, page+40))
		paged.st.Append(seq(1+page, 40))
		whole.scrollTo(page+20, 0)
		paged.scrollTo(20, 0)
		for f := range turns + 60 {
			for _, h := range []*vt{whole, paged} {
				if f < turns {
					h.in.ScrollY = 1
				}
				if f == 4 && h == paged {
					h.edit = func() { h.st.Prepend(seq(1, page)) }
				}
				h.frame()
			}
			id, y := whole.top()
			if gid, gy := paged.top(); gid != id || math.Abs(float64(gy-y)) > 0.5 {
				t.Fatalf("%d turns, frame %d: item %d at %v; with the page from the start, %d at %v", turns, f, gid, gy, id, y)
			}
		}
		if id, _ := whole.top(); turns > 3 && id > page {
			t.Fatalf("the wheel only reached item %d", id)
		}
	}
}
