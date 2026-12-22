package markdown

import (
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"testing"
)

// sameDoc reports whether a streamed document equals a fresh parse of the same
// source. A block goldmark records no position for (an empty heading after a
// tab) says it starts where its parse did, which is not compared.
func sameDoc(stream, whole *Doc) bool {
	return slices.EqualFunc(stream.Blocks, whole.Blocks, func(a, b Block) bool {
		if b.Src[0] == 0 {
			a.Src[0] = 0
		}
		return a == b
	}) && string(stream.Text) == string(whole.Text) && slices.Equal(stream.Spans, whole.Spans) &&
		slices.Equal(stream.Links, whole.Links) && slices.Equal(stream.Align, whole.Align)
}

// TestStreamingMatchesWhole streams documents made of fragments of Markdown,
// cut anywhere, and compares each step with a parse of the source so far. The
// cuts that matter are inside a line that decides what a block is: "#" after a
// paragraph is a heading until "#1" is its next line, and a "-" after a blank
// line loosens a list until "-1" ends it.
func TestStreamingMatchesWhole(t *testing.T) {
	general := []string{"- ", "* ", "1. ", "7) ", "  ", "    ", "\n", "\n\n", "a", "b c", "#", "# ", "---", "-", "`", "```", "```go\n", "> ", "| a | b |\n", "|--|--|\n", "**x**", "[l](u)", "[x] ", "\t", "<b>", "=", "&amp;", "+ ", "2. ", "\\", "[r]: /u\n", "[r]", "![i](s)"}
	lists := []string{"- a\n", "- b", "\n", "\n", "\n\n", "- ", "-", "  c", "  - d\n", "3. e\n", "4. f", "  ", "    g\n", "  > q\n", "  ```\n", "- [x] h\n", "- [l](u)\n", "* * *", "x", "#", "  | a |\n  |--|\n", "- <b>\n", "1) z\n"}
	docs := 6000
	if n, err := strconv.Atoi(os.Getenv("GNUI_STREAM_DOCS")); err == nil {
		docs = n
	}
	rng := rand.New(rand.NewPCG(uint64(docs), 1))
	for i := range docs {
		atoms := general
		if i%2 == 1 {
			atoms = lists
		}
		var s, w Parser
		var src []byte
		for range 2 + rng.IntN(14) {
			x := atoms[rng.IntN(len(atoms))]
			for len(x) > 0 {
				n := 1 + rng.IntN(len(x))
				src = append(src, x[:n]...)
				if d, want := s.Append([]byte(x[:n])), w.Parse(src); !sameDoc(d, want) {
					t.Fatalf("%q, the last %d bytes just added:\nstreamed %q %+v\nwhole    %q %+v", src, n, d.Text, d.Blocks, want.Text, want.Blocks)
				}
				x = x[n:]
			}
		}
	}
}
