//go:build darwin

package gpu

import (
	"math/rand/v2"
	"testing"
	"unsafe"

	"gonativeui/internal/objc"
)

// TestSetPurgeableKeepsThePixels: a texture lent and taken back holds every
// texel, unless the system took them and says so; one a staged copy still
// writes is not lent; one taken can be filled again.
func TestSetPurgeableKeepsThePixels(t *testing.T) {
	r := newTestRenderer(t)
	rng := rand.New(rand.NewPCG(3, 4))
	const w, h = 256, 128
	tex := r.NewTexture(TexRGBA8, w, h)
	pix := make([]byte, w*h*4)
	check := func(what string) {
		t.Helper()
		got := make([]byte, len(pix))
		i, _ := r.ids.lookup(tex)
		argRegion(objc.F.Reset().Arg(uintptr(r.textures[i])).Arg(uintptr(rsGetBytes)).
			Arg(uintptr(unsafe.Pointer(&got[0]))).Arg(uintptr(w*4)), 0, 0, w, h).Arg(0).Call(objc.MsgSend)
		for i := range pix {
			if got[i] != pix[i] {
				t.Fatalf("%s: byte %d is %d, want %d", what, i, got[i], pix[i])
			}
		}
	}
	fill := func() {
		for i := range pix {
			pix[i] = byte(rng.Uint32())
		}
	}
	var list DrawList
	list.Add(Quad{Rect: [4]float32{0, 0, 8, 8}, UV: [4]float32{0, 0, 8, 8}, Color: [4]uint32{^uint32(0), ^uint32(0), ^uint32(0), ^uint32(0)}, Mode: ModeRGBA, Tex: tex})
	out := make([]byte, 8*8*4)
	for range 5 {
		fill()
		r.Stage(tex, 0, 0, w, h, pix, w*4)
		if r.SetPurgeable(tex, true) {
			t.Fatal("lent with a staged copy to come")
		}
		r.RenderToRGBA(8, 8, black, &list, out) // waits for the GPU
		if !r.SetPurgeable(tex, true) {
			t.Fatal("not lent after the frame was done")
		}
		if r.SetPurgeable(tex, false) {
			check("taken back")
		}
		fill()
		r.Upload(tex, 0, 0, w, h, pix, w*4)
		check("filled again")
	}
	r.FreeTexture(tex)
	if r.SetPurgeable(tex, true) {
		t.Error("lent a freed texture")
	}
}
