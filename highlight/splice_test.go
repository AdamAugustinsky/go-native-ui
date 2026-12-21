package highlight

import (
	"math/rand/v2"
	"testing"
	"time"
)

// Sources spliced from pieces of real ones, in every language: the tokens are
// chroma's.
func TestSplicedSourcesMatchChroma(t *testing.T) {
	src := corpus(t)
	for lang := Plain + 1; lang < NumLangs; lang++ {
		t.Run(lang.String(), func(t *testing.T) {
			t.Parallel()
			r := rand.New(rand.NewPCG(uint64(lang), 7))
			var ours, theirs, worst time.Duration
			var slow []byte
			n := 0
			for begin := time.Now(); time.Since(begin) < 300*time.Millisecond; n++ {
				var b []byte
				for range 1 + r.IntN(12) {
					s := src[r.IntN(len(src))]
					if r.IntN(3) == 0 { // often its own language's
						s = src[int(lang)%len(src)]
					}
					at := r.IntN(len(s))
					b = append(b, s[at:min(at+1+r.IntN(40), len(s))]...)
				}
				if r.IntN(4) != 0 {
					b = []byte(string([]rune(string(b)))) // whole characters
				}
				t0 := time.Now()
				Tokens(lang, b, nil)
				t1 := time.Now()
				compare(t, lang, b)
				d := t1.Sub(t0)
				ours, theirs = ours+d, theirs+time.Since(t1)-d
				if d > worst {
					worst, slow = d, b
				}
			}
			t.Logf("%d sources: %v, chroma %v; slowest %v for %.60q", n, ours, theirs, worst, slow)
		})
	}
}
