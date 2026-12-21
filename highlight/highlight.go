// Package highlight splits source code into tokens with roles (keyword,
// string, comment …) for code blocks in chat and the Files and Changes
// panes (the phase 8 plan's C3 and D75). The rules are chroma v2's
// (github.com/alecthomas/chroma/v2, MIT) for the languages below; the engine
// is this package's own: one automaton per lexer state, made as text needs
// it, in place of a regular expression tried per rule (automaton.go). Its
// tokens are chroma's, which the tests compare it with. The gnui_chroma_full
// build tag uses chroma's engine and all its lexers instead (see Lexers).
//
//	lang := highlight.LangOf("ts") // a fence's info string or a file name
//	toks = highlight.Tokens(lang, src, toks[:0])
//	for _, t := range toks {
//		// src[t.Off : t.Off+t.Len] in the colour of t.Role (rexui/mdview.CodeBlock maps roles to Rex code colours)
//	}
//
// Tokens works on a whole block or file: the lexers keep a stack of states
// across lines (a block comment, a heredoc, a template string), so a line
// cannot be lexed on its own. It lexes 30 to 180 MB/s on an M4 (chroma's
// engine: 1 to 20) and allocates only while a language's tables fill (up to
// a few hundred KB each) and for dst; still, a file can be long, so run it on
// a worker, not in a frame: rexui/mdview.MarkdownView does that and hands
// tokens to the frame.
//
// Languages: Go, TypeScript, JavaScript, Python, Rust, Swift, C#, shell,
// JSON, YAML, TOML, SQL, HTML, CSS, diff and Markdown. Unknown languages are
// Plain: one Text token per line.
//
// Tokens are pointer-free and never cross a line break, so a renderer that
// draws line by line cuts them without looking at the text again.
package highlight

import (
	"bytes"
	"path"
	"strings"
)

// Lang is a language.
type Lang uint8

// The languages.
const (
	// Plain is no highlighting; the others are the languages of their names.
	Plain Lang = iota
	Go
	TypeScript
	JavaScript
	Python
	Rust
	Swift
	CSharp
	Shell
	JSON
	YAML
	TOML
	SQL
	HTML
	CSS
	Diff
	Markdown
	// NumLangs is the number of languages.
	NumLangs
)

var langNames = [NumLangs]string{"plain", "go", "typescript", "javascript", "python", "rust", "swift", "csharp", "shell", "json", "yaml", "toml", "sql", "html", "css", "diff", "markdown"}

// String is the language's name ("typescript").
func (l Lang) String() string {
	if l < NumLangs {
		return langNames[l]
	}
	return "plain"
}

// aliases maps fence names and file extensions to languages.
var aliases = map[string]Lang{
	"go": Go, "golang": Go,
	"ts": TypeScript, "typescript": TypeScript, "tsx": TypeScript, "mts": TypeScript, "cts": TypeScript,
	"js": JavaScript, "javascript": JavaScript, "jsx": JavaScript, "mjs": JavaScript, "cjs": JavaScript,
	"py": Python, "python": Python, "python3": Python, "pyi": Python,
	"rs": Rust, "rust": Rust,
	"swift": Swift,
	"cs":    CSharp, "csharp": CSharp, "c#": CSharp,
	"sh": Shell, "bash": Shell, "zsh": Shell, "shell": Shell, "console": Shell, "shellsession": Shell, "fish": Shell,
	"json": JSON, "jsonc": JSON, "json5": JSON,
	"yaml": YAML, "yml": YAML,
	"toml": TOML,
	"sql":  SQL,
	"html": HTML, "htm": HTML, "xml": HTML, "svg": HTML, "svelte": HTML, "vue": HTML,
	"css": CSS, "scss": CSS, "less": CSS,
	"diff": Diff, "patch": Diff,
	"md": Markdown, "markdown": Markdown,
	"plain": Plain, "text": Plain, "txt": Plain,
}

// LangOf names the language of a fence's info string ("ts", "golang",
// "python {linenos}": the first word) or a file name ("src/App.tsx",
// "Makefile"), case-insensitively; Plain when it is not one of ours.
func LangOf(name string) Lang {
	name = strings.TrimSpace(name)
	if i := strings.IndexAny(name, " \t{"); i >= 0 {
		name = name[:i]
	}
	// All aliases are short ASCII words. Fold only the basename: paths may
	// be arbitrarily long and do not need a temporary lowercase string.
	name = path.Base(name)
	var lower [16]byte
	if len(name) > len(lower) {
		name = path.Ext(name)
	}
	if len(name) > len(lower) {
		return Plain
	}
	for i := range len(name) {
		b := name[i]
		if b >= 'A' && b <= 'Z' {
			b += 'a' - 'A'
		}
		lower[i] = b
	}
	name = string(lower[:len(name)])
	if l, ok := aliases[name]; ok {
		return l
	}
	if ext := path.Ext(name); ext != "" {
		if l, ok := aliases[ext[1:]]; ok {
			return l
		}
	}
	switch path.Base(name) {
	case ".bashrc", ".zshrc", ".profile", ".bash_profile":
		return Shell
	}
	return Plain
}

// Role is what a token is; rexui maps roles to colours.
type Role uint8

// The roles.
const (
	// Text is anything else; the others are the roles of their names.
	Text Role = iota
	Keyword
	Type
	Function
	String
	Number
	Comment
	Operator
	Punctuation
	Constant
	Builtin
	Tag
	Attribute
	Property
	// Inserted and Deleted are a diff's added and removed lines; Meta its
	// headers and hunk lines, a shell's prompt, a decorator and a Markdown
	// heading.
	Inserted
	Deleted
	Meta
	// NumRoles is the number of roles.
	NumRoles
)

// Token is a run of a line with one role: bytes [Off, Off+Len) of the
// source Tokens was given.
type Token struct {
	// Off and Len are the token's bytes.
	Off, Len uint32
	// Role is what it is.
	Role Role
}

// MaxSource is the largest source Tokens lexes; a longer one is Plain. It
// bounds a worker's time and memory (12 bytes per token).
const MaxSource = 8 << 20

// Supported reports whether lang has a lexer (every language but Plain).
func Supported(lang Lang) bool { return lang != Plain && lang < NumLangs && hasLexer(lang) }

// Tokens appends the tokens of src in language lang to dst and returns
// dst. The tokens are in order and cover src except its line breaks ('\n'),
// which no token contains; runs of one role are merged. Plain, an unknown
// language and a source over MaxSource give one Text token per non-empty
// line. One call lexes at a time (they share the tables): call it on a worker.
func Tokens(lang Lang, src []byte, dst []Token) []Token {
	if len(src) == 0 {
		return dst
	}
	if lang != Plain && lang < NumLangs && len(src) <= MaxSource {
		if toks, ok := lexTokens(lang, src, dst); ok {
			return toks
		}
	}
	return plain(src, dst)
}

// plain appends one Text token per non-empty line of src.
func plain(src []byte, dst []Token) []Token {
	for off := 0; off < len(src); {
		n := bytes.IndexByte(src[off:], '\n')
		if n < 0 {
			n = len(src) - off
		}
		if n > 0 {
			dst = append(dst, Token{Off: uint32(off), Len: uint32(n), Role: Text})
		}
		off += n + 1
	}
	return dst
}
