package app

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"

	"gonativeui/gpu"
	"gonativeui/theme/rex"
	"gonativeui/ui"
	"gonativeui/widget"
)

func TestDirectFramesRestoreBackBuffer(t *testing.T) {
	full := gpu.Damage{Full: true}
	small := gpu.Damage{N: 1, Rects: [gpu.MaxDamageRects][4]int32{{1, 2, 3, 4}}}
	for _, first := range []gpu.Damage{small, {}} {
		var d damage
		if d.direct(full) || !d.direct(full) || !d.direct(full) {
			t.Fatal("expected initial back buffer draw followed by direct frames")
		}
		if d.direct(first) || !d.cur.Full {
			t.Fatalf("old back buffer used after direct drawing: %+v", d.cur)
		}
		if d.direct(small) || d.cur != small {
			t.Fatalf("partial updates did not resume: %+v", d.cur)
		}
	}
}

// A real window draws partial frames (D92) through the frame loop, and each
// one, once drawn, has the pixels of the same frame drawn whole
// (GNUI_DAMAGE_CHECK). The frames change a label, a progress bar and a
// switch's animation now and then, and are otherwise unchanged: those are
// ended without a present.
func TestPartialFramesInAWindow(t *testing.T) {
	if testing.Short() {
		t.Skip("opens a window")
	}
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), nestedChild+"=damage")
	out, err := cmd.CombinedOutput()
	s := string(out)
	if i := strings.Index(s, "SKIP:"); i >= 0 {
		t.Skip(strings.TrimSpace(s[i+5:]))
	}
	var line string
	for _, l := range strings.Split(s, "\n") {
		if strings.HasPrefix(l, "damage: ") {
			line = l
		}
		if strings.HasPrefix(l, "gnui damage:") {
			t.Error(l)
		}
	}
	if err != nil || line == "" {
		if len(s) > 3000 {
			s = s[len(s)-3000:]
		}
		t.Fatalf("the child failed (%v):\n%s", err, s)
	}
	t.Log(line)
	var frames, partial, skipped, mismatches int
	if _, err := fmt.Sscanf(line, "damage: frames %d, partial %d, skipped %d, mismatches %d", &frames, &partial, &skipped, &mismatches); err != nil {
		t.Fatalf("%q: %v", line, err)
	}
	if mismatches != 0 {
		t.Errorf("%d partial frames differ from whole ones", mismatches)
	}
	if partial < frames/2 || skipped == 0 || partial == skipped {
		t.Errorf("frames %d, partial %d, skipped %d: the run tested too little", frames, partial, skipped)
	}
}

type damageBuilder struct {
	a    *App
	kit  *widget.Kit
	n    int
	on   bool
	text [8]string

	rested int // times the back buffer rested
}

func (b *damageBuilder) Init(a *App) error {
	b.a = a
	b.kit = widget.NewKit(a.UI, a.Text, rex.Theme())
	a.dmg.read, a.dmg.check = true, true
	return nil
}

func (b *damageBuilder) Build(c *ui.Context) {
	b.n++
	if b.n%25 == 0 { // a partial frame after the back buffer rested (the window was idle)
		b.a.restDamage()
		if b.a.dmg.rests {
			b.rested++
		}
	}
	k := b.kit
	k.Begin(c)
	k.BeginCard("card")
	k.Label("Partial frames")
	for i := range b.text {
		if b.text[i] == "" || b.n%13 == i {
			b.text[i] = fmt.Sprintf("row %d, frame %d", i, b.n/13)
		}
		k.Label(b.text[i])
	}
	k.ProgressBar("progress", float32(b.n/7%10)/10)
	if b.n%40 == 0 {
		b.on = !b.on
	}
	k.Switch("Switch", &b.on)
	k.Button("Button")
	k.EndCard()
	k.End()
}

func runDamageChild() {
	b := &damageBuilder{}
	_, err := RunBench(Config{Title: "damage", Width: 640, Height: 420}, b, BenchOptions{Warm: 30, Frames: 180})
	if err != nil {
		fmt.Println("SKIP: cannot run a window here:", err)
		return
	}
	d := &b.a.dmg
	if b.rested == 0 {
		fmt.Fprintln(os.Stderr, "gnui damage: the back buffer never rested")
	}
	fmt.Printf("damage: frames %d, partial %d, skipped %d, mismatches %d, rested %d\n", d.Frames, d.Partial, d.Skipped, d.Mismatches, b.rested)
}
