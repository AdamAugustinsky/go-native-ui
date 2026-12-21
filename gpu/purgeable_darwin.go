//go:build darwin

package gpu

import (
	"slices"

	"gonativeui/internal/objc"
)

// SetPurgeable lends texture t's memory to the system (on), which may take it
// when it runs short, or takes it back. Memory lent does not count in the
// process's footprint. Lending reports false, and does nothing, while a frame
// that is not finished or a staged copy may use t. Taking back reports whether
// t still has its pixels; when it does not they are undefined, and t can be
// filled again. Do not draw from t, or write to it, while it is lent; freeing
// it is fine. It costs about 2 µs, and never waits.
func (r *Renderer) SetPurgeable(t TextureID, on bool) bool {
	i, ok := r.ids.lookup(t)
	if !ok || i == 0 || r.kinds[i] == texYUV {
		return false
	}
	if !on {
		return objc.Send1(r.textures[i], rsPurgeable, 2 /* nonVolatile */) != 4 /* empty */
	}
	for k := range r.slots {
		s := &r.slots[k]
		if slices.ContainsFunc(s.copies, func(c stagedCopy) bool { return c.tex == t }) {
			return false
		}
		if !slices.Contains(s.uses, int32(i)) {
			continue
		}
		for _, cb := range [2]objc.ID{s.ucb, s.cb} {
			if cb != 0 && objc.Send(cb, rsStatus) < 4 { // not Completed, nor Error
				return false
			}
		}
	}
	objc.Send1(r.textures[i], rsPurgeable, 3 /* volatile */)
	return true
}
