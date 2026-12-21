package icon

import "testing"

func TestBrandMarkCutouts(t *testing.T) {
	// At 2× each pixel corresponds to one unit of the source outline.
	a := New(newText(t), ClaudeCode(12), Codex(12), AccountStack(12), VideoStack(12))
	a.Raster(2)
	for _, tc := range []struct {
		id    ID
		name  string
		ink   [2]int
		holes [][2]int
	}{
		{NumStandard, "Claude Code", [2]int{12, 8}, [][2]int{{6, 9}, {17, 9}}},
		{NumStandard + 1, "Codex", [2]int{12, 12}, [][2]int{{8, 12}, {14, 15}}},
		{NumStandard + 2, "Account stack", [2]int{3, 12}, [][2]int{{8, 10}, {16, 12}}},
		{NumStandard + 3, "Video stack", [2]int{8, 14}, [][2]int{{11, 10}, {16, 9}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := a.Source(tc.id); got != SourceBrand {
				t.Fatalf("source = %v, want %v", got, SourceBrand)
			}
			if w, h := a.Size(tc.id); w != 24 || h != 24 {
				t.Fatalf("size = %v×%v, want 24×24", w, h)
			}
			e := a.ents[tc.id]
			pixel := func(p [2]int) byte { return a.pix[(e.y+p[1])*a.w+e.x+p[0]] }
			if ink := pixel(tc.ink); ink < 200 {
				t.Errorf("pixel at %v has %d coverage, want solid", tc.ink, ink)
			}
			for _, hole := range tc.holes {
				if ink := pixel(hole); ink > 60 {
					t.Errorf("pixel at %v has %d coverage, want open", hole, ink)
				}
			}
		})
	}
}
