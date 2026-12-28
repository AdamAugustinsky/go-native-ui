package rexui_test

import (
	"strings"
	"testing"

	"gonativeui/rexui"
	"gonativeui/theme"
	"gonativeui/ui"
)

// A placeholder longer than its field ends inside it, in every kind of field
// and from the first frame, at widths from a cramped pane's to one with room
// to spare. It ran on past a search field over what was beside it, since its
// box was as wide as its text.
func TestPlaceholderStaysInItsField(t *testing.T) {
	const long = "Filter, or ? to search inside the files of this project"
	var buf ui.TextBuffer
	var combo rexui.ComboState
	var tokens rexui.TokenFieldState
	var toks []string
	area := rexui.NewTextAreaLook(rexui.TextAreaSetup{Placeholder: long, MinLines: 2, MaxLines: 2})
	comp, err := rexui.NewComposer(nil, rexui.ComposerSetup{Placeholder: long})
	if err != nil {
		t.Fatal(err)
	}
	fields := []struct {
		name  string
		build func(g *rig)
	}{
		{"text", func(g *rig) { rexui.TextField(g.k, "Field", &buf, long, rexui.FieldOpts{}) }},
		{"borderless", func(g *rig) {
			rexui.TextField(g.k, "Field", &buf, long, rexui.FieldOpts{Variant: rexui.FieldBorderless})
		}},
		{"search", func(g *rig) { rexui.SearchField(g.k, "Field", &buf, long, rexui.FieldOpts{}) }},
		{"sidebar search", func(g *rig) { rexui.SidebarSearch(g.k, "Field", &buf, long) }},
		{"combobox", func(g *rig) {
			rexui.Combobox(g.k, "Field", &combo, &buf, []string{"One"}, rexui.ComboOpts{Placeholder: long})
		}},
		{"tokens", func(g *rig) {
			rexui.TokenField(g.k, "Field", &tokens, &toks, rexui.TokenFieldOpts{Placeholder: long})
		}},
		{"area", func(g *rig) { rexui.TextArea(g.k, "Field", area, rexui.TextAreaOpts{}) }},
		{"composer", func(g *rig) { rexui.Composer(g.k, "Field", comp, rexui.ComposerOpts{}) }},
	}
	for _, f := range fields {
		t.Run(f.name, func(t *testing.T) {
			for _, w := range []float32{90, 160, 240, 480} {
				g := openRig(t, theme.Light, nil, func(g *rig) {
					g.k.NextWidth(g.k.Fixed(w))
					g.k.Column("holder")
					g.k.NextWidth(ui.Pct(1))
					f.build(g)
					g.k.EndColumn()
				})
				for frame := range 3 {
					g.frame()
					for _, found := range g.c.Audit(nil) {
						if strings.Contains(found.Where, "Filter, or ?") {
							t.Fatalf("%g points wide, frame %d: %s", w, frame+1, found)
						}
					}
				}
			}
		})
	}
}
