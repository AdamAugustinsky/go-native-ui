package icon

import (
	"fmt"
	"os"

	"gonativeui/third_party/lucide"
)

// Drawing is an icon of the app's own, as SVG path data on Lucide's 24-unit
// grid: round caps and joins, a stroke of Stroke units, tinted like any other
// icon. Keep one in a package variable and add it with Draw.
//
//	var chats = icon.Drawing{Name: "chats", Stroke: 1.7, Shapes: []icon.Shape{
//		{D: "M4 5h16v11H9l-5 4z"},
//		{D: icon.Disc(9, 10.5, 1.2), Fill: true, NoStroke: true},
//	}}
//	id := k.AddIcon(icon.Draw(&chats, 20))
type Drawing struct {
	// Name is the drawing's name in warnings.
	Name string
	// Stroke is the stroke's width in units of the grid (0: Lucide's 2).
	Stroke float32
	// Shapes are its elements, drawn in order.
	Shapes []Shape

	ic   lucide.Icon
	done bool
}

// Shape is one element of a Drawing.
type Shape struct {
	// D is SVG path data (SVG 1.1 §8.3: every command, relative or not).
	D string
	// Fill fills the shape, as well as stroking it unless NoStroke.
	Fill, NoStroke bool
}

// Draw returns the spec of drawing d at pt points.
func Draw(d *Drawing, pt float32) Spec { return Spec{drawing: d, Pt: pt} }

// Disc is the path data of a circle of radius r round (cx, cy).
func Disc(cx, cy, r float32) string {
	return fmt.Sprintf("M%g %gA%g %g 0 1 0 %g %gA%g %g 0 1 0 %g %gZ", cx-r, cy, r, r, cx+r, cy, r, r, cx-r, cy)
}

// compiled is the drawing's elements, compiled the first time and empty after
// a mistake in its path data, which is reported once on stderr.
func (d *Drawing) compiled() lucide.Icon {
	if d.done {
		return d.ic
	}
	d.done = true
	var e lucide.Encoder
	for _, s := range d.Shapes {
		var flags byte
		if s.Fill {
			flags |= lucide.FlagFill
		}
		if s.NoStroke {
			flags |= lucide.FlagNoStroke
		}
		if err := e.Path(s.D, flags); err != nil {
			fmt.Fprintf(os.Stderr, "icon: drawing %q: %v\n", d.Name, err)
			return nil
		}
	}
	d.ic = e.Take()
	return d.ic
}
