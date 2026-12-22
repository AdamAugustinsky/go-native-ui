package img

import (
	"image"
	"image/color/palette"
	"math/rand"
	"slices"
	"testing"
)

// resampleRef is resample as its definition reads: every destination pixel
// sums the source pixels under it, each weighted by the part inside.
func resampleRef(dst []byte, stride, tw, th int, src image.Image, orient int) {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	fetch := fetcher(src)
	ow, oh := sw, sh
	if orient >= 5 {
		ow, oh = sh, sw
	}
	// In x, a source pixel is tw units wide and a destination pixel ow, so
	// the weights of one destination pixel add up to ow (to oh in y), and
	// a sum of 8-bit samples is at most 255·ow·oh: 64 bits hold it for any
	// image.
	total := uint64(ow) * uint64(oh)
	for dy := 0; dy < th; dy++ {
		ya, yb := dy*oh, (dy+1)*oh
		y0, y1 := ya/th, (yb+th-1)/th
		for dx := 0; dx < tw; dx++ {
			xa, xb := dx*ow, (dx+1)*ow
			x0, x1 := xa/tw, (xb+tw-1)/tw
			var r, g, bl, a uint64
			for oy := y0; oy < y1; oy++ {
				wy := uint64(min((oy+1)*th, yb) - max(oy*th, ya))
				for ox := x0; ox < x1; ox++ {
					wt := wy * uint64(min((ox+1)*tw, xb)-max(ox*tw, xa))
					sx, sy := orientedToStored(ox, oy, sw, sh, orient)
					p := fetch(b.Min.X+sx, b.Min.Y+sy)
					r += uint64(p[0]) * wt
					g += uint64(p[1]) * wt
					bl += uint64(p[2]) * wt
					a += uint64(p[3]) * wt
				}
			}
			d := dst[dy*stride+dx*4:]
			d[0], d[1], d[2], d[3] = byte((r+total/2)/total), byte((g+total/2)/total), byte((bl+total/2)/total), byte((a+total/2)/total)
		}
	}
}

// TestResample compares resample with its definition, bit for bit, over sizes,
// orientations and pixel formats, enlarging and reducing, in 32 and in 64 bits
// a channel.
func TestResample(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	check := func(m image.Image, tw, th, orient int) {
		t.Helper()
		const pad = 8 // bytes after a row, which stay as they are
		got, want := make([]byte, (tw*4+pad)*th), make([]byte, (tw*4+pad)*th)
		resample(got, tw*4+pad, tw, th, m, orient)
		resampleRef(want, tw*4+pad, tw, th, m, orient)
		if !slices.Equal(got, want) {
			t.Fatalf("%T %v at %d×%d, orientation %d, differs", m, m.Bounds(), tw, th, orient)
		}
	}
	for n := range 3000 {
		w, h := 1+rng.Intn(40), 1+rng.Intn(40)
		r := image.Rect(0, 0, w, h).Add(image.Pt(rng.Intn(3), rng.Intn(3)))
		var m image.Image
		var pix [][]byte
		switch n % 5 {
		case 0, 1:
			g := image.NewRGBA(r)
			m, pix = g, [][]byte{g.Pix}
		case 2:
			g := image.NewNRGBA(r)
			m, pix = g, [][]byte{g.Pix}
		case 3:
			g := image.NewYCbCr(r, image.YCbCrSubsampleRatio420)
			m, pix = g, [][]byte{g.Y, g.Cb, g.Cr}
		case 4:
			g := image.NewPaletted(r, palette.Plan9)
			m, pix = g, [][]byte{g.Pix}
		}
		white := rng.Intn(8) == 0 // the largest sums
		for _, p := range pix {
			for i := range p {
				if p[i] = byte(rng.Intn(256)); white {
					p[i] = 255
				}
			}
		}
		orient := 1 + rng.Intn(8)
		check(m, 1+rng.Intn(50), 1+rng.Intn(50), orient)
		if ow, oh := w, h; ow%2 == 0 && oh%2 == 0 { // half the size has its own loop
			if orient >= 5 {
				ow, oh = oh, ow
			}
			check(m, ow/2, oh/2, orient)
		}
	}
	// Around 2²⁴ pixels, where 32 bits a channel end.
	for _, size := range [][2]int{{4096, 4096}, {4097, 4096}} {
		m := image.NewRGBA(image.Rect(0, 0, size[0], size[1]))
		for i := range m.Pix {
			m.Pix[i] = 255 - byte(i*i>>20)&3
		}
		check(m, 3, 2, 1)
		check(m, 1, 1, 6)
	}
}
