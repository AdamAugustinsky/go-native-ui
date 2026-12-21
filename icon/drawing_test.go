package icon

import "testing"

// A drawing strokes its outlines and fills its discs without a stroke round
// them; one with a mistake in its path data draws nothing.
func TestDrawing(t *testing.T) {
	face := Drawing{Name: "face", Stroke: 1, Shapes: []Shape{{D: "M4 4h16v16H4z"}, {D: Disc(12, 12, 2), Fill: true, NoStroke: true}}}
	bad := Drawing{Name: "bad", Shapes: []Shape{{D: "M4 4h"}}}
	a := New(newText(t), Draw(&face, 12), Draw(&bad, 12))
	a.Raster(2) // a pixel is a unit of the grid
	if got := a.Source(NumStandard); got != SourceDrawing {
		t.Fatalf("source %v, want %v", got, SourceDrawing)
	}
	e := a.ents[NumStandard]
	at := func(x, y int) byte { return a.pix[(e.y+y)*a.w+e.x+x] }
	for _, p := range [][2]int{{12, 12}, {11, 11}} {
		if at(p[0], p[1]) < 200 {
			t.Errorf("the disc's pixel at %v has %d coverage, want solid", p, at(p[0], p[1]))
		}
	}
	for _, p := range [][2]int{{7, 7}, {12, 9}, {15, 12}} { // the box's inside, and past the disc's edge
		if at(p[0], p[1]) > 40 {
			t.Errorf("pixel at %v has %d coverage, want open", p, at(p[0], p[1]))
		}
	}
	if at(12, 4) < 100 {
		t.Errorf("the box's edge has %d coverage", at(12, 4))
	}
	if got := a.Source(NumStandard + 1); got != SourceNone {
		t.Errorf("a malformed drawing has source %v", got)
	}
}
