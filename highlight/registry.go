//go:build !gnui_chroma_full

package highlight

// Lexers says which lexers the binary carries: "curated" (the languages of
// Lang: chroma's rules on this package's automaton, lex.go) or, built with
// the gnui_chroma_full tag, "full" (chroma's engine and its lexers package,
// every lexer chroma has, still reached only through the languages of Lang).
const Lexers = "curated"

func hasLexer(lang Lang) bool { return len(languages[lang].states) > 0 }

func lexTokens(lang Lang, src []byte, dst []Token) ([]Token, bool) {
	return shared.tokens(lang, src, dst)
}
