package app

import (
	"testing"

	"gonativeui/platform"
	"gonativeui/ui"
)

type emptyBuild struct{}

func (emptyBuild) Build(*ui.Context) {}

// TestOffscreenKeepsTheClipboard: what an app copies in a render in memory
// stays there; the user's clipboard is not touched.
func TestOffscreenKeepsTheClipboard(t *testing.T) {
	o, err := NewOffscreen(Config{}, 100, 100, 1, emptyBuild{})
	if err != nil {
		t.Skip(err)
	}
	defer o.Close()
	before := platform.Clipboard()
	o.UI.ClipboardSet([]byte("in memory"))
	if got := string(o.Clipboard()); got != "in memory" {
		t.Errorf("the render's clipboard holds %q", got)
	}
	if platform.Clipboard() != before {
		t.Error("the user's clipboard changed")
	}
}
