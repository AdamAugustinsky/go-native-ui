package markdown

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
)

// message is a reply such as a coding assistant writes: prose, lists, a table
// and code.
func message(i int) string {
	return fmt.Sprintf("## Step %d\n\nI changed `ui/richtext.go` and **two** tests; see [the PR](https://example.com/pr/%d). "+
		"The cache keeps the layouts it was asked for last, so message %d is not shaped again when it scrolls back.\n\n"+
		"1. Read the failing test\n2. Patch `layout()`\n   - keep the cache\n\n- [x] parse\n- [ ] render 🎉\n\n"+
		"> The cache is per window.\n\n| File | Lines |\n|:--|--:|\n| a.go | 12 |\n| b.go | 7 |\n\n"+
		"```go\nfunc step%d() error {\n\tfor i, v := range in {\n\t\tif i > %d { return errLimit }\n\t}\n\treturn nil // done\n}\n```\n", i, i, i, i, i)
}

// BenchmarkParser is the first parse of a new Parser, one per message as a
// transcript has.
func BenchmarkParser(b *testing.B) {
	src := []byte(message(1))
	b.Run("new", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			var p Parser
			p.Parse(src)
		}
	})
	b.Run("reused", func(b *testing.B) {
		b.ReportAllocs()
		var p Parser
		for b.Loop() {
			p.Parse(src)
		}
	})
	b.Run("kept", func(b *testing.B) {
		const n = 200
		ps := make([]Parser, n)
		var m0, m1 runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&m0)
		for i := range ps {
			ps[i].Parse(src)
		}
		runtime.GC()
		runtime.ReadMemStats(&m1)
		for b.Loop() {
		}
		b.ReportMetric(float64(m1.HeapAlloc-m0.HeapAlloc)/n, "B/parser")
		b.ReportMetric(float64(len(src)), "B/src")
		runtime.KeepAlive(ps)
	})
}

// BenchmarkAppend streams a block of 8 KB in, 13 bytes at a time: what one
// piece costs on average.
func BenchmarkAppend(b *testing.B) {
	var list, code, prose strings.Builder
	for i := 0; list.Len() < 8<<10; i++ {
		fmt.Fprintf(&list, "- item %d keeps `code` and **bold** text\n", i)
	}
	code.WriteString("```go\n")
	for i := 0; code.Len() < 8<<10; i++ {
		fmt.Fprintf(&code, "\tif x[%d] > limit { return errLimit }\n", i)
	}
	for i := 0; prose.Len() < 8<<10; i++ {
		fmt.Fprintf(&prose, "Paragraph %d says a little about the cache, in one or two lines of text that wrap.\n\n", i)
	}
	for _, c := range []struct{ name, src string }{{"list", list.String()}, {"code", code.String()}, {"prose", prose.String()}} {
		b.Run(c.name, func(b *testing.B) {
			b.ReportAllocs()
			var p Parser
			at := 0
			for b.Loop() {
				if at+13 > len(c.src) {
					p.Reset()
					at = 0
				}
				p.Append([]byte(c.src[at : at+13]))
				at += 13
			}
		})
	}
}
