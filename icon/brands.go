package icon

import "github.com/srwiley/rasterx"

type brandMark struct {
	name    string
	outline rasterx.Path
	strokes rasterx.Path
}

var (
	claudeCodeMark = brandMark{name: "Claude Code", outline: claudeCodeOutline}
	codexMark      = brandMark{name: "Codex", outline: codexOutline}
	accountStack   = stackMark(false)
	videoStack     = stackMark(true)
)

// ClaudeCode returns the Claude Code mark with a square of pt points.
// The mark takes the tint passed to Atlas.Prepare.
func ClaudeCode(pt float32) Spec { return Spec{brand: &claudeCodeMark, Pt: pt} }

// Codex returns the Codex mark with a square of pt points.
// The mark takes the tint passed to Atlas.Prepare.
func Codex(pt float32) Spec { return Spec{brand: &codexMark, Pt: pt} }

// AccountStack returns a portrait in front of a stack of others, in a square of
// pt points. Like Lucide's icons it is drawn on a 24-unit grid.
func AccountStack(pt float32) Spec { return Spec{brand: &accountStack, Pt: pt} }

// VideoStack returns a video in front of a stack of others, drawn as
// AccountStack is.
func VideoStack(pt float32) Spec { return Spec{brand: &videoStack, Pt: pt} }

func stackMark(video bool) brandMark {
	var m brandMark
	p := &m.strokes
	pt := rasterx.ToFixedP
	if video {
		m.name = "video-stack"
		rasterx.AddRoundRect(4, 7.5, 15, 21.5, 2.2, 2.2, 0, rasterx.RoundGap, p)
		p.Start(pt(8.5, 5))
		p.QuadBezier(pt(8.5, 2.5), pt(10.7, 2.5))
		p.Line(pt(17.3, 2.5))
		p.QuadBezier(pt(19.5, 2.5), pt(19.5, 4.7))
		p.Line(pt(19.5, 14.3))
		p.QuadBezier(pt(19.5, 16.5), pt(17, 16.5))
		p.Stop(false)
		m.outline.Start(pt(7, 10.6))
		m.outline.Line(pt(7, 18.4))
		m.outline.Line(pt(13.2, 14.5))
		m.outline.Stop(true)
	} else {
		m.name = "account-stack"
		rasterx.AddRoundRect(3.5, 4, 13.5, 20.5, 2.2, 2.2, 0, rasterx.RoundGap, p)
		rasterx.AddCircle(8.5, 10.2, 2.1, p)
		p.Start(pt(5.6, 16.4))
		p.CubeBezier(pt(6.8, 13), pt(10.2, 13), pt(11.4, 16.4))
		p.Stop(false)
		p.Start(pt(16.2, 6.2))
		p.QuadBezier(pt(19, 6.2), pt(19, 8.1))
		p.Line(pt(19, 16.4))
		p.QuadBezier(pt(19, 18.3), pt(16.2, 18.3))
		p.Stop(false)
		p.Start(pt(21, 8.6))
		p.Line(pt(21, 15.9))
		p.Stop(false)
	}
	return m
}

func (r *lucideRaster) drawBrand(dst []byte, mark *brandMark, side int) []byte {
	pix := r.surface(dst, side)
	scale := float64(side) / 24
	m := rasterx.Identity.Scale(scale, scale)
	if len(mark.outline) > 0 {
		r.filler.Clear()
		mark.outline.AddTo(&rasterx.MatrixAdder{M: m, Adder: r.filler})
		r.filler.Draw()
	}
	if len(mark.strokes) > 0 {
		r.stroker.Clear()
		r.stroker.SetStroke(rasterx.ToFixedP(2*scale, 0).X, 4<<6, rasterx.RoundCap, nil, rasterx.RoundGap, rasterx.Round)
		mark.strokes.AddTo(&rasterx.MatrixAdder{M: m, Adder: r.stroker})
		r.stroker.Draw()
	}
	return pix
}
