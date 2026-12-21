//go:build gnui_chroma_full

package highlight

import (
	"github.com/alecthomas/chroma/v2"
	full "github.com/alecthomas/chroma/v2/lexers"

	"gonativeui/highlight/internal/lexers"
)

// Lexers says which lexers the binary carries (see registry.go).
const Lexers = "full"

// lexerOf is the lexer of lang, nil for none.
func lexerOf(lang Lang) chroma.Lexer { return full.Get(lexers.Names[lang]) }

func hasLexer(lang Lang) bool { return lexerOf(lang) != nil }

func lexTokens(lang Lang, src []byte, dst []Token) ([]Token, bool) {
	start := len(dst)
	ok := lexers.Tokens(lexerOf(lang), src, func(off, n int, role uint8) {
		dst = appendToken(dst, start, off, n, Role(role))
	})
	return dst[:max(start, len(dst))], ok
}
