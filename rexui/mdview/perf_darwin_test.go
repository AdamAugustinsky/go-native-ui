//go:build darwin

package mdview_test

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	"gonativeui/gpu"
	"gonativeui/highlight"
	"gonativeui/internal/fakeui"
	"gonativeui/markdown"
	"gonativeui/rexui/mdview"
	"gonativeui/text"
	"gonativeui/theme"
	"gonativeui/theme/rex"
	"gonativeui/ui"
	"gonativeui/widget/base"
)

// perfRig is a transcript on the real text system.
type perfRig struct {
	mdRig
	ts *text.System
}

func newPerfRig(b *testing.B, docs []markdown.Doc) *perfRig {
	runtime.LockOSThread()
	b.Cleanup(runtime.UnlockOSThread)
	ts, err := text.New()
	if err != nil {
		b.Skip(err)
	}
	b.Cleanup(ts.Close)
	ts.ReserveRuns(text.WorkingSetRuns, text.WorkingSetGlyphs, text.WorkingSetTextBytes)
	g := &perfRig{ts: ts}
	g.c, g.sigs, g.w, g.h = ui.New(ts), map[uint64]mdview.MarkdownSignal{}, 1600, 1560
	b.Cleanup(g.view.Close)
	g.c.Reserve(1 << 14)
	g.c.AtlasSync(&fakeui.Uploader{})
	g.k = base.NewKit(g.c, ts, rex.Theme())
	g.k.SetMode(theme.Light)
	g.k.ReduceMotion = true
	g.in.Inside, g.in.Focused = true, true
	g.in.MouseX, g.in.MouseY = 800, 700
	g.dl.Quads = make([]gpu.Quad, 0, 1<<15)
	g.docs = docs
	g.ids = make([]uint64, len(docs))
	for i := range g.ids {
		g.ids[i] = uint64(i)
	}
	g.st.Reserve(len(docs) + 10)
	g.st.Append(g.ids)
	g.idle()
	return g
}

func (g *perfRig) idle() {
	for range 6 {
		g.frame()
	}
	for g.view.Pending() > 0 {
		time.Sleep(time.Millisecond)
		g.frame()
	}
	g.frames(3)
}

func perfDocs(n int) []markdown.Doc {
	docs := make([]markdown.Doc, n)
	var p markdown.Parser
	for i := range docs {
		p.Parse([]byte(strings.Repeat(agentReply(i), 1+i%3))).CopyTo(&docs[i])
	}
	return docs
}

// A steady frame of a transcript in view, and one that scrolls through
// messages never seen.
func BenchmarkPerfTranscript(b *testing.B) {
	b.Run("steady", func(b *testing.B) {
		g := newPerfRig(b, perfDocs(300))
		b.ReportAllocs()
		for b.Loop() {
			g.frame()
		}
	})
	b.Run("scroll", func(b *testing.B) {
		g := newPerfRig(b, perfDocs(3000))
		b.ReportAllocs()
		dir := float32(-120)
		for b.Loop() {
			if g.v.Last >= len(g.docs)-2 {
				dir = 120
			} else if g.v.First == 0 {
				dir = -120
			}
			g.in.ScrollY = dir
			g.frame()
		}
	})
}

func goSource(n int) string {
	var s strings.Builder
	s.WriteString("package sample\n\nimport \"fmt\"\n\n")
	for i := 0; s.Len() < n; i++ {
		fmt.Fprintf(&s, "// step%d walks the tree and adds what it finds.\nfunc step%d(in []string, limit int) (int, error) {\n\tsum := 0\n\tfor i, v := range in {\n\t\tif i > limit*%d || v == \"stop\\n\" {\n\t\t\treturn sum, fmt.Errorf(\"at %%d: %%w\", i, errLimit)\n\t\t}\n\t\tsum += len(v) /* bytes */\n\t}\n\treturn sum, nil\n}\n\n", i, i, i)
	}
	return s.String()[:n]
}

// A reply that streams in: per release of 13 bytes (200 tokens a second,
// one release a frame at 60 Hz), the parse, the copy the app keeps and the
// frame. The total worker and frame CPU per release.
func BenchmarkPerfStream(b *testing.B) {
	prose := strings.Repeat("The layout is kept, so *only* the last paragraph is `parsed` again when the reply goes on. ", 100)
	list := strings.Repeat("- one more thing the reply **lists**, with a `name` in it\n", 200)
	for _, w := range []struct{ name, head, body string }{
		{"paragraphs", "", strings.Repeat(prose[:900]+"\n\n", 12)},
		{"list", "", list},
		{"code", "```go\n", goSource(12000)},
	} {
		b.Run(w.name, func(b *testing.B) {
			docs := perfDocs(4)
			docs = append(docs, markdown.Doc{})
			g := newPerfRig(b, docs)
			var p markdown.Parser
			src := []byte(w.head + w.body)
			b.ReportAllocs()
			at := 0
			start := cpuNs()
			n := 0
			for b.Loop() {
				var d *markdown.Doc
				if at == 0 || at+13 > len(src) {
					at = 13
					d = p.Parse(src[:at])
				} else {
					d = p.Append(src[at : at+13])
					at += 13
				}
				var nd markdown.Doc
				d.CopyTo(&nd)
				g.docs[len(g.docs)-1] = nd
				g.st.Invalidate(len(g.docs) - 1)
				g.st.ScrollTo(len(g.docs)-1, base.AlignEnd)
				g.frame()
				n++
			}
			for g.view.Pending() > 0 {
				time.Sleep(100 * time.Microsecond)
			}
			b.ReportMetric(float64(cpuNs()-start)/float64(n), "cpu-ns/op")
		})
	}
}

// Lexing on the worker.
func BenchmarkPerfHighlight(b *testing.B) {
	for _, l := range []struct {
		name string
		src  string
	}{{"go", goSource(8000)}, {"diff", strings.Repeat("@@ -1,2 +1,2 @@\n-old line of code\n+new line of code\n same\n", 140)}} {
		b.Run(l.name, func(b *testing.B) {
			src := []byte(l.src)
			lang := highlight.LangOf(l.name)
			b.SetBytes(int64(len(src)))
			b.ReportAllocs()
			var dst []highlight.Token
			for b.Loop() {
				dst = highlight.Tokens(lang, src, dst[:0])
			}
		})
	}
}
