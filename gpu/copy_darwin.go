//go:build darwin

package gpu

import (
	"unsafe"

	"gonativeui/internal/objc"
)

// Copies on the frame path are render passes, not blits. The driver keeps a
// context for each kind of work a process gives the GPU, and charges it to
// the process while the GPU has worked in the last second or so: 56 MB of
// phys_footprint for render passes and 42.5 MB more from the first blit
// encoder on (M4, macOS 27.3), whatever the size of the copy. Every frame
// renders; none needs a blit.
//
// The pass is the backdrop's bd_down at a scale of 1 (backdrop_darwin.go):
// it does not blend and reads each source texel at its centre, so an 8-bit
// texel is written back with the same bits. Its pipelines come from the
// same precompiled library, one for each format written.

var (
	rsBufTexture  = objc.Sel("newTextureWithDescriptor:offset:bytesPerRow:")
	rsLinearAlign = objc.Sel("minimumLinearTextureAlignmentForPixelFormat:")
)

// copyKit is the renderer's copy pipelines into the formats Stage writes;
// into BGRA8 (targets) it is the backdrop's.
type copyKit struct {
	tried, ok    bool
	r8, rg8, rgb objc.ID // pipelines into R8, RG8 and RGBA8
	align        int     // the row alignment of a texture over a buffer
	desc         objc.ID // the source's MTLTextureDescriptor
	rpd, color0  objc.ID // load, store
}

// initCopies builds what Stage's copies need, once: false if it cannot (then
// they are blits).
func (r *Renderer) initCopies() bool {
	k := &r.cp
	if k.tried {
		return k.ok
	}
	k.tried = true
	pipes, ok := copyPipelines(objc.F, r.device, &nsErrorOut)
	if !ok {
		return false
	}
	k.r8, k.rg8, k.rgb = pipes[0], pipes[1], pipes[2]
	k.align = stageAlign
	for _, f := range [...]uintptr{mtlR8Unorm, mtlRG8Unorm, mtlRGBA8Unorm} {
		k.align = max(k.align, int(objc.Send1(r.device, rsLinearAlign, f)))
	}
	k.desc = objc.Send(objc.Send(clsTexDesc, rsAlloc), rsInit)
	objc.Send1(k.desc, rsSetUsage, 1)   // ShaderRead
	objc.Send1(k.desc, rsSetStorage, 0) // Shared, as the staging buffer is
	k.rpd = objc.Retain(objc.Send(clsRPD, rsRPD))
	k.color0 = objc.Send1(objc.Send(k.rpd, rsColorAttach), rsObjectAt, 0)
	objc.Send1(k.color0, rsSetLoad, 1)  // Load
	objc.Send1(k.color0, rsSetStore, 1) // Store
	k.ok = true
	return true
}

func (r *Renderer) destroyCopies() {
	k := &r.cp
	for _, o := range []objc.ID{k.r8, k.rg8, k.rgb, k.desc, k.rpd} {
		if o != 0 {
			objc.Release(o)
		}
	}
	*k = copyKit{}
}

// drawCopy draws, into encoder enc of a pass whose attachment is vw×vh, the
// w×h texels of src (a texture of sw×sh) from its top left at (x, y),
// unblended: exactly those texels, or for a 1×1 region repeated over
// everything the pass's scissor lets through. The scissor bounds what is
// written.
func (r *Renderer) drawCopy(enc, pipe, src objc.ID, sw, sh, x, y, w, h, vw, vh int) {
	u := &bdUniform
	*u = bdUniforms{
		src:     [4]float32{float32(-x), float32(-y), float32(w), float32(h)}, // attachment pixel (x, y) reads texel (0, 0)
		srcSize: [2]float32{float32(sw), float32(sh)},
		n:       [2]float32{float32(vw), float32(vh)},
		vp:      [2]float32{float32(vw), float32(vh)},
		down:    1,
	}
	objc.Send1(enc, rsSetPipeline, uintptr(pipe))
	objc.Send3(enc, rsSetVBytes, uintptr(unsafe.Pointer(u)), unsafe.Sizeof(*u), 0)
	objc.Send3(enc, rsSetFBytes, uintptr(unsafe.Pointer(u)), unsafe.Sizeof(*u), 0)
	objc.Send2(enc, rsSetFTexture, uintptr(src), 0)
	objc.Send2(enc, rsSetFSampler, uintptr(r.sampler), 0)
	objc.Send3(enc, rsDrawSimple, 4, 0, 4) // MTLPrimitiveTypeTriangleStrip
}

// copyTarget copies the w×h BGRA8 texture src over dst, one of the same
// size, in cmdBuf. The backdrop pipelines are built (NewBackBuffer).
func (r *Renderer) copyTarget(cmdBuf objc.ID, src, dst uintptr, w, h int) {
	bd := &r.bd
	objc.Send1(bd.color0, rsSetTexture, dst)
	enc := objc.Send1(cmdBuf, rsEncoder, uintptr(bd.rpd))
	r.drawCopy(enc, bd.down, objc.ID(src), w, h, 0, 0, w, h, w, h)
	objc.Send(enc, rsEndEncoding)
	objc.Send1(bd.color0, rsSetTexture, 0)
}

// drawStaged writes staged copy c into dst, a texture of dw×dh, in ucb. enc
// is the open pass into into (0 for none): copies into one texture share a
// pass. It returns the pass it leaves open.
func (r *Renderer) drawStaged(ucb, enc, into objc.ID, s *ringSlot, c *stagedCopy, dst objc.ID, dw, dh int) objc.ID {
	k := &r.cp
	pipe, format := k.r8, uintptr(mtlR8Unorm)
	switch c.bpp {
	case 2:
		pipe, format = k.rg8, mtlRG8Unorm
	case 4:
		pipe, format = k.rgb, mtlRGBA8Unorm
	}
	objc.Send1(k.desc, rsSetPixelFmt, format)
	objc.Send1(k.desc, rsSetWidth, uintptr(c.w))
	objc.Send1(k.desc, rsSetHeight, uintptr(c.h))
	src := objc.Send3(s.stage, rsBufTexture, uintptr(k.desc), uintptr(c.off), uintptr(c.bpr))
	if src == 0 {
		panic("gpu: staging texture creation failed")
	}
	if enc == 0 || into != dst {
		if enc != 0 {
			objc.Send(enc, rsEndEncoding)
		}
		objc.Send1(k.color0, rsSetTexture, uintptr(dst))
		enc = objc.Send1(ucb, rsEncoder, uintptr(k.rpd))
	}
	scissorWords = [4]uintptr{uintptr(c.x), uintptr(c.y), uintptr(c.w), uintptr(c.h)}
	objc.Send1(enc, rsSetScissor, uintptr(unsafe.Pointer(&scissorWords)))
	r.drawCopy(enc, pipe, src, c.w, c.h, c.x, c.y, c.w, c.h, dw, dh)
	objc.Release(src) // the command buffer keeps it until it has run
	return enc
}
