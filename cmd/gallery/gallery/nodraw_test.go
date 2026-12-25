package gallery

import (
	"os"
	"reflect"
	"testing"

	"gonativeui/theme"
	"gonativeui/ui"
)

// The audits build their scenes without rendering them (ShotOptions.noDraw):
// what they read, the audit's findings and the semantics, must be what a drawn
// scene has. Every scene with GNUI_NODRAW_ALL=1; two of them otherwise, as
// drawing is what takes the time.
func TestScenesNotDrawnAuditTheSame(t *testing.T) {
	names := SceneNames()
	if os.Getenv("GNUI_NODRAW_ALL") == "" {
		names = []string{names[0], names[len(names)-1]}
	}
	read := func(name string, legacy, noDraw bool) ([]ui.Finding, ui.SemTree) {
		off, err := runScene(ShotOptions{Scene: name, Legacy: legacy, Preference: theme.ForceDark, noDraw: noDraw})
		if err != nil {
			if os.Getenv("CI") == "" {
				t.Skipf("offscreen rendering: %v", err)
			}
			t.Fatal(err)
		}
		defer off.Close()
		var tree ui.SemTree
		off.UI.Semantics(&tree)
		return off.UI.Audit(nil), tree
	}
	for _, name := range names {
		for _, legacy := range []bool{false, true} {
			drawn, drawnTree := read(name, legacy, false)
			built, builtTree := read(name, legacy, true)
			if len(drawnTree.Nodes) < 2 {
				t.Fatalf("%s: a drawn scene has no semantics", name)
			}
			if !reflect.DeepEqual(drawn, built) {
				t.Errorf("%s, legacy %v: findings drawn %v, not drawn %v", name, legacy, drawn, built)
			}
			if !reflect.DeepEqual(drawnTree.Nodes, builtTree.Nodes) || string(drawnTree.Bytes) != string(builtTree.Bytes) {
				t.Errorf("%s, legacy %v: the semantics of the scene not drawn differ (%d nodes, %d)", name, legacy, len(builtTree.Nodes), len(drawnTree.Nodes))
			}
		}
	}
}
