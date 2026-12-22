package img

import (
	"math/rand/v2"
	"testing"
	"time"
)

// TestLend: the textures of images out of view are lent, an atlas page only
// when nothing on it is in view, and come back with the same handles; what
// the system took is decoded again.
func TestLend(t *testing.T) {
	c, g := newTestCache(t, Options{})
	big, bigData := thumbs(t, 2, 300, 300)
	small, smallData := thumbs(t, 2, 32, 32)
	keys, data := append(big, small...), append(bigData, smallData...)
	hs := make([]Handle, len(keys))
	view := func(is ...int) func() {
		return func() {
			for _, i := range is {
				hs[i], _ = c.Request(keys[i], Bytes(data[i]))
			}
		}
	}
	frames := func(n int, build func()) {
		for range n {
			c.Poll()
			build()
		}
	}
	const own, page = 300 * 300 * 4, 512 * 512 * 4
	lent := func(what string, want int64) {
		t.Helper()
		var n int64
		for _, tx := range g.tex {
			if tx.live && tx.lent {
				n += int64(tx.w * tx.h * 4)
			}
		}
		if got := c.Stats().LentBytes; got != want || n != want {
			t.Fatalf("%s: %d bytes lent (%d in the renderer), want %d", what, got, n, want)
		}
	}
	settle(t, c, view(0, 1, 2, 3))
	was := append([]Handle(nil), hs...)
	frames(5, view(0, 1, 2, 3))
	lent("all in view", 0)
	frames(lendAfter-1, view(1, 3))
	lent("just left", 0)
	g.busy = true
	frames(4, view(1, 3))
	lent("a frame still reads them", 0)
	g.busy = false
	frames(1, view(1, 3))
	lent("one of each kind out of view", own)
	frames(lendAfter, view(1))
	lent("only one own texture in view", own+page)
	frames(1, view(0, 1, 2, 3))
	lent("all back", 0)
	if n := c.Stats(); n.Reclaimed != 0 || n.Decodes != 4 {
		t.Fatalf("lending lost something: %+v", n)
	}
	for i := range hs {
		if hs[i] != was[i] || c.State(hs[i]) != Ready {
			t.Fatalf("image %d: handle %#x became %#x (%v)", i, was[i], hs[i], c.State(hs[i]))
		}
	}

	frames(lendAfter+1, view())
	lent("nothing in view", 2*own+page)
	for i := range g.tex {
		g.tex[i].taken = g.tex[i].lent
	}
	if _, _, st := c.Use(was[0]); st != Pending {
		t.Fatalf("a taken image is %v", st)
	}
	frames(1, view(2))
	if c.State(was[3]) != Pending {
		t.Fatal("an image of a taken page still resolves")
	}
	settle(t, c, view(0, 1, 2, 3))
	if n := c.Stats(); n.Reclaimed != 4 || n.Decodes != 8 || n.Ready != 4 {
		t.Fatalf("after the system took all: %+v", n)
	}
	// A new image on a page the system took: the page is filled again.
	frames(lendAfter+1, view())
	more, moreData := thumbs(t, 3, 40, 40)
	for i := range g.tex {
		g.tex[i].taken = g.tex[i].lent
	}
	settle(t, c, func() { hs[0], _ = c.Request(more[2], Bytes(moreData[2])) })
	if c.State(hs[0]) != Ready || c.State(hs[2]) != Pending || c.Stats().Pages != 1 {
		t.Fatalf("new image %v, the page's old one %v, %+v", c.State(hs[0]), c.State(hs[2]), c.Stats())
	}
}

// TestLendRandom scrolls over a table of images under a tight budget while
// the system takes lent memory at random: no texture is written to or drawn
// from while it is lent (the fake panics), and none stays lent in view.
func TestLendRandom(t *testing.T) {
	const n = 60
	c, g := newTestCache(t, Options{GPUBytes: 6 << 20, Entries: 48})
	big, bigData := thumbs(t, n/4, 260, 260)
	small, smallData := thumbs(t, n-n/4, 90, 90)
	keys, data := append(big, small...), append(bigData, smallData...)
	rng := rand.New(rand.NewPCG(1, 2))
	rng.Shuffle(n, func(i, j int) { keys[i], keys[j], data[i], data[j] = keys[j], keys[i], data[j], data[i] })
	top := 0
	for f := range 1500 {
		for i := range c.jobs { // let the decodes keep up with the frames
			for st := c.jobs[i].Load(); st == jobQueued || st == jobRunning; st = c.jobs[i].Load() {
				time.Sleep(20 * time.Microsecond)
			}
		}
		c.Poll()
		if rng.IntN(4) == 0 {
			top = rng.IntN(n - 8)
		}
		g.busy = rng.IntN(5) == 0
		for i := top; i < top+8; i++ {
			h, _ := c.Request(keys[i], Bytes(data[i]))
			if tex, _, st := c.Use(h); st == Ready && (g.tex[tex].lent || !g.tex[tex].live) {
				t.Fatalf("frame %d: image %d draws from a lent or freed texture", f, i)
			}
		}
		for i := range g.tex {
			if g.tex[i].lent && rng.IntN(30) == 0 {
				g.tex[i].taken = true
			}
		}
		for k, pg := range c.pages {
			if pg == nil {
				continue
			}
			warm := int32(0)
			for v := pg.head; v >= 0; v = c.ents[v].pageNext {
				if !c.ents[v].cold {
					warm++
				}
			}
			if warm != pg.warm || pg.lent && warm > 0 || pg.lent != g.tex[pg.tex].lent {
				t.Fatalf("frame %d: page %d has %d warm images, counts %d, lent %v", f, k, warm, pg.warm, pg.lent)
			}
		}
	}
	settle(t, c, func() {
		for i := top; i < top+8; i++ {
			c.Request(keys[i], Bytes(data[i]))
		}
	})
	st := c.Stats()
	if st.Reclaimed == 0 || st.LentBytes == 0 || st.EvictedGPU == st.Reclaimed {
		t.Fatalf("the run tested nothing: %+v", st)
	}
	t.Logf("%+v", st)
}

// BenchmarkPoll is a frame's cache work with 40 images in view of 1000, one
// row of 8 leaving and one coming into view.
func BenchmarkPoll(b *testing.B) {
	c, _ := newTestCache(b, Options{UploadBytes: 1 << 30})
	keys, data := thumbs(b, 1000, 40, 40)
	for i := 0; i < len(keys); i += 40 {
		settle(b, c, func() {
			for j := i; j < i+40; j++ {
				c.Request(keys[j], Bytes(data[j]))
			}
		})
	}
	b.ReportAllocs()
	top := 0
	for b.Loop() {
		c.Poll()
		for j := range 40 {
			k := (top + j) % len(keys)
			h, _ := c.Request(keys[k], Bytes(data[k]))
			c.Use(h)
		}
		top += 8
	}
	if s := c.Stats(); s.Decodes != len(keys) {
		b.Fatalf("%d decodes", s.Decodes)
	}
}
