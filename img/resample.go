package img

import (
	"encoding/binary"
	"image"
	"image/color"
	"image/draw"
	"math"
	"math/bits"
	"slices"
	"sync"
	"unsafe"
)

// resample scales src, shown with EXIF orientation orient (1 to 8), to
// tw×th premultiplied RGBA by area averaging, into dst (stride bytes per
// row): each destination pixel is the mean of the source area it covers,
// every source pixel weighted by the part of it inside (a fractional
// reduction splits a source pixel between two destination pixels). Every
// source pixel is read straight from the decoder's image (YCbCr, RGBA, NRGBA,
// paletted and grey without a conversion pass).
//
// A pixel's weight is one for its column times one for its row, so a source
// row is summed into tw columns once, and those sums go to the one or two
// destination rows the source row covers: half the cycles of summing the
// pixels under each destination pixel (512×512 at 320×320, M4: 4.2 -> 2.0
// million).
func resample(dst []byte, stride, tw, th int, src image.Image, orient int) {
	b := src.Bounds()
	ow, oh := b.Dx(), b.Dy()
	if orient >= 5 {
		ow, oh = oh, ow
	}
	rgba, _ := src.(*image.RGBA)
	if rgba != nil && ow == 2*tw && oh == 2*th {
		halve(dst, stride, tw, th, rgba, orient)
		return
	}
	s := scalers.Get().(*scaler)
	defer scalers.Put(s)
	s.cols, s.row = sized(s.cols, 2*tw), sized(s.row, ow)
	var fetch func(x, y int) [4]uint8
	var base, xs, ys int
	if rgba != nil {
		base, xs, ys = orientSteps(rgba, orient)
	} else {
		fetch = fetcher(src)
	}
	photo, _ := src.(*image.YCbCr)
	next := func(y int) {
		row := s.row
		switch {
		case photo != nil && orient <= 1: // color.YCbCrToRGB, a row at a time
			s.img = image.RGBA{Pix: unsafe.Slice((*byte)(unsafe.Pointer(&row[0])), 4*ow), Stride: 4 * ow, Rect: image.Rect(0, 0, ow, 1)}
			draw.Draw(&s.img, s.img.Rect, photo, b.Min.Add(image.Pt(0, y)), draw.Src)
		case fetch != nil:
			for x := range row {
				sx, sy := orientedToStored(x, y, b.Dx(), b.Dy(), orient)
				c := fetch(b.Min.X+sx, b.Min.Y+sy)
				row[x] = binary.LittleEndian.Uint32(c[:])
			}
		case xs == 4:
			pix := rgba.Pix[base+y*ys:][:4*ow]
			row = unsafe.Slice((*uint32)(unsafe.Pointer(&pix[0])), ow)
		default:
			p := base + y*ys
			for x := range row {
				row[x] = binary.LittleEndian.Uint32(rgba.Pix[p:])
				p += xs
			}
		}
		sumColumns(s.cols, row)
	}
	// In x, a source pixel is tw units wide and a destination pixel ow, so
	// the weights of one destination pixel add up to ow (to oh in y), and a
	// rounded sum of 8-bit samples is less than 256·ow·oh: 32 bits hold it for
	// an image of up to 16.7 megapixels, 64 bits for any.
	total := uint64(ow) * uint64(oh)
	packed := total > 1 && total <= 1<<24
	half := total / 2 // rounds
	if packed {
		half |= half << 32
		s.sum = sized(s.sum, 2*tw)
	} else {
		s.sum = sized(s.sum, 4*tw)
	}
	y, left := -1, 0 // left: the units of source row y no destination row has had
	for dy := range th {
		for i := range s.sum {
			s.sum[i] = half
		}
		for need := oh; need > 0; {
			if left == 0 {
				y, left = y+1, th
				next(y)
			}
			w := min(need, left)
			need, left = need-w, left-w
			if packed {
				addPacked(s.sum, s.cols, uint64(w))
			} else {
				addWide(s.sum, s.cols, uint64(w))
			}
		}
		if d := dst[dy*stride:][:tw*4]; packed {
			dividePacked(d, s.sum, total)
		} else {
			for i, v := range s.sum {
				d[i] = byte(v / total)
			}
		}
	}
}

// scaler is resample's scratch: a source row as shown, its columns and a
// destination row's sums.
type scaler struct {
	row       []uint32
	img       image.RGBA // over row
	cols, sum []uint64
}

var scalers = sync.Pool{New: func() any { return new(scaler) }}

func sized[T any](s []T, n int) []T { return slices.Grow(s[:0], n)[:n] }

// sumColumns sums a row of pixels into len(cols)/2 columns, two words each: red
// and blue, then green and alpha, 32 bits a channel (255 times the row).
func sumColumns(cols []uint64, row []uint32) {
	tw, ow := uint64(len(cols)/2), uint64(len(row))
	var rb, ga uint64
	i, room := 0, ow // the column, and the units it still takes
	for _, c := range row {
		const lanes = 0x000000ff_000000ff
		p := uint64(c) | uint64(c)<<16
		prb, pga := p&lanes, p>>8&lanes
		w := tw
		for w >= room && i+1 < len(cols) { // the column ends inside this pixel
			cols[i], cols[i+1] = rb+prb*room, ga+pga*room
			i += 2
			rb, ga = 0, 0
			w, room = w-room, ow
		}
		rb += prb * w
		ga += pga * w
		room -= w
	}
}

// addPacked adds w times the columns to a destination row's sums, laid out
// like the columns.
func addPacked(sum, cols []uint64, w uint64) {
	sum = sum[:len(cols)]
	for i, v := range cols {
		sum[i] += v * w
	}
}

// addWide is addPacked with 64 bits a channel, in the order of a pixel.
func addWide(sum, cols []uint64, w uint64) {
	for i, v := range cols {
		s := sum[i&^1*2+i&1:][:3]
		s[0] += v & 0xffffffff * w
		s[2] += v >> 32 * w
	}
}

// dividePacked writes a row of pixels, the sums divided by total. Multiplying
// by the inverse rounded up gives the exact quotient of a 32-bit number.
func dividePacked(d []byte, sum []uint64, total uint64) {
	inv := math.MaxUint64/total + 1
	for ; len(d) >= 4 && len(sum) >= 2; d, sum = d[4:], sum[2:] {
		r, _ := bits.Mul64(sum[0]&0xffffffff, inv)
		g, _ := bits.Mul64(sum[1]&0xffffffff, inv)
		b, _ := bits.Mul64(sum[0]>>32, inv)
		a, _ := bits.Mul64(sum[1]>>32, inv)
		binary.LittleEndian.PutUint32(d, uint32(r|g<<8|b<<16|a<<24))
	}
}

// orientSteps is where the first pixel of src as shown is in Pix, and the
// steps from one to the next in x and in y.
func orientSteps(src *image.RGBA, orient int) (base, xs, ys int) {
	sw, sh := src.Rect.Dx(), src.Rect.Dy()
	switch orient {
	case 2:
		return (sw - 1) * 4, -4, src.Stride
	case 3:
		return (sh-1)*src.Stride + (sw-1)*4, -4, -src.Stride
	case 4:
		return (sh - 1) * src.Stride, 4, -src.Stride
	case 5:
		return 0, src.Stride, 4
	case 6:
		return (sh - 1) * src.Stride, -src.Stride, 4
	case 7:
		return (sh-1)*src.Stride + (sw-1)*4, -src.Stride, -4
	case 8:
		return (sw - 1) * 4, src.Stride, -4
	}
	return 0, 4, src.Stride
}

// halve is resample at half the size.
func halve(dst []byte, stride, tw, th int, src *image.RGBA, orient int) {
	base, xs, ys := orientSteps(src, orient)
	for y := 0; y < th; y++ {
		d := dst[y*stride:][:tw*4]
		p := base + 2*y*ys
		for x := 0; x < tw; x++ {
			a := binary.LittleEndian.Uint32(src.Pix[p:])
			b := binary.LittleEndian.Uint32(src.Pix[p+xs:])
			c := binary.LittleEndian.Uint32(src.Pix[p+ys:])
			e := binary.LittleEndian.Uint32(src.Pix[p+ys+xs:])
			// Two 16-bit lanes hold four 8-bit sums without carry.
			const mask, round = uint32(0x00ff00ff), uint32(0x00020002)
			rb := (((a & mask) + (b & mask) + (c & mask) + (e & mask) + round) >> 2) & mask
			ga := ((((a >> 8) & mask) + ((b >> 8) & mask) + ((c >> 8) & mask) + ((e >> 8) & mask) + round) >> 2) & mask
			binary.LittleEndian.PutUint32(d[x*4:], rb|ga<<8)
			p += 2 * xs
		}
	}
}

// fetcher returns a function that reads pixel (x, y) of m as premultiplied
// RGBA8.
func fetcher(m image.Image) func(x, y int) [4]uint8 {
	switch m := m.(type) {
	case *image.YCbCr:
		return func(x, y int) [4]uint8 {
			yi, ci := m.YOffset(x, y), m.COffset(x, y)
			r, g, b := color.YCbCrToRGB(m.Y[yi], m.Cb[ci], m.Cr[ci])
			return [4]uint8{r, g, b, 255}
		}
	case *image.RGBA:
		return func(x, y int) [4]uint8 {
			i := m.PixOffset(x, y)
			return [4]uint8{m.Pix[i], m.Pix[i+1], m.Pix[i+2], m.Pix[i+3]}
		}
	case *image.NRGBA:
		return func(x, y int) [4]uint8 {
			i := m.PixOffset(x, y)
			a := uint32(m.Pix[i+3])
			return [4]uint8{premul(m.Pix[i], a), premul(m.Pix[i+1], a), premul(m.Pix[i+2], a), uint8(a)}
		}
	case *image.Gray:
		return func(x, y int) [4]uint8 {
			v := m.Pix[m.PixOffset(x, y)]
			return [4]uint8{v, v, v, 255}
		}
	case *image.Paletted:
		var pal [256][4]uint8
		for i, c := range m.Palette {
			r, g, b, a := c.RGBA()
			pal[i] = [4]uint8{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8), uint8(a >> 8)}
		}
		return func(x, y int) [4]uint8 { return pal[m.Pix[m.PixOffset(x, y)]] }
	}
	return func(x, y int) [4]uint8 {
		r, g, b, a := m.At(x, y).RGBA()
		return [4]uint8{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8), uint8(a >> 8)}
	}
}

func premul(c uint8, a uint32) uint8 { return uint8((uint32(c)*a + 127) / 255) }

// orientInto copies the sw×sh RGBA image stored into dst (stride bytes per
// row) as shown with EXIF orientation orient.
func orientInto(dst []byte, stride int, stored []byte, sw, sh, orient int) {
	ow, oh := sw, sh
	if orient >= 5 {
		ow, oh = sh, sw
	}
	for y := 0; y < oh; y++ {
		row := dst[y*stride:]
		for x := 0; x < ow; x++ {
			sx, sy := orientedToStored(x, y, sw, sh, orient)
			copy(row[x*4:x*4+4], stored[(sy*sw+sx)*4:])
		}
	}
}

// orientedToStored maps a pixel of the image as shown (EXIF orientation
// orient applied) to the stored sw×sh pixel it comes from.
func orientedToStored(x, y, sw, sh, orient int) (int, int) {
	switch orient {
	case 2: // mirrored horizontally
		return sw - 1 - x, y
	case 3: // rotated 180°
		return sw - 1 - x, sh - 1 - y
	case 4: // mirrored vertically
		return x, sh - 1 - y
	case 5: // transposed
		return y, x
	case 6: // shown rotated 90° clockwise
		return y, sh - 1 - x
	case 7: // transversed
		return sw - 1 - y, sh - 1 - x
	case 8: // shown rotated 90° counter-clockwise
		return sw - 1 - y, x
	}
	return x, y
}
