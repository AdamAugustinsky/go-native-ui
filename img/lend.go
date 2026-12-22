package img

import "gonativeui/gpu"

// Images out of view keep their textures, so that scrolling back shows them
// at once, but the textures' memory is lent to the system: it may take the
// memory when it runs short, and until then the pixels stay where they are.
// Memory lent does not count as the app's (macOS: phys_footprint), and lending
// a texture or taking it back costs about 2 µs: 104 photos of 640×480 went
// from 134 MB to 2 and back with every pixel in place (M4). An image whose
// pixels the system took is one evicted: its handle stops resolving and the
// next Request decodes it again.
//
// An own texture is lent when its image has been out of view for lendAfter
// frames, an atlas page when the last of its images has.

// purger is a renderer that can lend a texture's memory to the system.
type purger interface {
	// SetPurgeable lends texture t's memory to the system (on), or takes it
	// back. Lending reports false and does nothing while a frame that is not
	// finished, or a staged copy, may use t. Taking back reports whether t
	// still has its pixels; when it does not they are undefined, and t can be
	// filled again. A texture is not drawn from or written to while it is lent.
	SetPurgeable(t gpu.TextureID, on bool) bool
}

// lendAfter is how many frames an image is out of view before its texture is
// lent: one more than eviction waits, so that the frames before have most
// likely finished on the GPU.
const lendAfter = 3

// lend lends the textures of the images that went out of view lendAfter
// frames ago. The cold entries are the end of the LRU list, in the order they
// went cold: it walks over the ones in view and those that just left.
func (c *Cache) lend() {
	last := int32(-1)
	for i := c.head; i >= 0 && !c.ents[i].cold; i = c.ents[i].next {
		if c.ents[i].lastUse+lendAfter <= c.frame {
			last = i
		}
	}
	for i := last; i >= 0; i = c.ents[i].prev {
		e := &c.ents[i]
		if e.lastUse+lendAfter > c.frame || !c.cool(e) {
			return // in view, or a frame still reads it: the next Poll looks again
		}
		e.cold = true
	}
}

// cool lends entry e's texture if e was the last to need it; false if the
// renderer cannot yet.
func (c *Cache) cool(e *entry) bool {
	if e.stage != stGPU {
		return true
	}
	if e.page < 0 {
		return c.purge.SetPurgeable(e.tex, true)
	}
	pg := c.pages[e.page]
	if pg.warm == 1 {
		if !c.purge.SetPurgeable(pg.tex, true) {
			return false
		}
		pg.lent = true
	}
	pg.warm--
	return true
}

// rewarm takes the texture of the cold entry i back. If the system took its
// pixels, the entry is evicted (freed, unless it is an animation, which has
// its frame in memory).
func (c *Cache) rewarm(i int32) {
	e := &c.ents[i]
	e.cold = false
	if e.stage != stGPU {
		return
	}
	if e.page < 0 {
		if !c.purge.SetPurgeable(e.tex, false) {
			c.st.Reclaimed++
			c.evictGPU(i)
		}
		return
	}
	pg := c.pages[e.page]
	pg.warm++
	c.takeBack(pg)
}

// takeBack takes page pg back if it is lent, and evicts its images if the
// system took their pixels.
func (c *Cache) takeBack(pg *page) {
	if !pg.lent {
		return
	}
	pg.lent = false
	if c.purge.SetPurgeable(pg.tex, false) {
		return
	}
	for v := pg.head; v >= 0; {
		next := c.ents[v].pageNext
		c.st.Reclaimed++
		c.evictGPU(v)
		v = next
	}
}

// lentBytes is the texture memory lent to the system now.
func (c *Cache) lentBytes() (n int64) {
	if c.purge == nil {
		return 0
	}
	for i := range c.ents {
		if e := &c.ents[i]; e.cold && e.stage == stGPU && e.page < 0 {
			n += e.cpuBytes()
		}
	}
	for _, pg := range c.pages {
		if pg != nil && pg.lent {
			n += int64(pg.dim) * int64(pg.dim) * 4
		}
	}
	return n
}
