package icon

import "github.com/srwiley/rasterx"

type brandMark struct {
	name    string
	outline rasterx.Path
}

var (
	claudeCodeMark = brandMark{"Claude Code", claudeCodeOutline}
	codexMark      = brandMark{"Codex", codexOutline}
)

// ClaudeCode returns the Claude Code mark with a square of pt points.
// The mark takes the tint passed to Atlas.Prepare.
func ClaudeCode(pt float32) Spec { return Spec{brand: &claudeCodeMark, Pt: pt} }

// Codex returns the Codex mark with a square of pt points.
// The mark takes the tint passed to Atlas.Prepare.
func Codex(pt float32) Spec { return Spec{brand: &codexMark, Pt: pt} }

func (r *lucideRaster) drawBrand(dst []byte, outline rasterx.Path, side int) []byte {
	pix := r.surface(dst, side)
	scale := float64(side) / 24
	r.filler.Clear()
	outline.AddTo(&rasterx.MatrixAdder{
		M:     rasterx.Identity.Scale(scale, scale),
		Adder: r.filler,
	})
	r.filler.Draw()
	return pix
}
