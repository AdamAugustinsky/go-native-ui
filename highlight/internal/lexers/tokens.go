package lexers

import (
	"strings"

	. "github.com/alecthomas/chroma/v2" //nolint:revive // as lexers.go
)

// Names are the lexers of highlight's languages, by highlight.Lang.
var Names = [...]string{"", "go", "typescript", "javascript", "python", "rust", "swift", "c#", "bash", "json", "yaml", "toml", "sql", "html", "css", "diff", "markdown"}

// Tokens lexes src with chroma's engine and calls emit with the bytes and the
// role (RoleOf) of each stretch without a line break. It reports false when
// the lexer fails or does not give the text back.
func Tokens(lx Lexer, src []byte, emit func(off, n int, role uint8)) bool {
	it, err := lx.Tokenise(nil, string(src))
	if err != nil {
		return false
	}
	off := 0
	put := func(v string, role uint8) {
		for at := off; len(v) > 0; {
			n := strings.IndexByte(v, '\n')
			if n < 0 {
				emit(at, len(v), role)
				return
			}
			if n > 0 {
				emit(at, n, role)
			}
			at, v = at+n+1, v[n+1:]
		}
	}
	for t := it(); t != EOF; t = it() {
		v := t.Value
		if off+len(v) > len(src) { // the newline a lexer adds at the end
			v = v[:len(src)-off]
		}
		if string(src[off:off+len(v)]) != v {
			return false
		}
		put(v, RoleOf(t.Type))
		off += len(v)
		if off == len(src) {
			break
		}
	}
	put(string(src[off:]), roleText) // the lexer stopped early: the rest is text
	return true
}

// The roles, numbered as highlight.Role.
const (
	roleText uint8 = iota
	roleKeyword
	roleType
	roleFunction
	roleString
	roleNumber
	roleComment
	roleOperator
	rolePunctuation
	roleConstant
	roleBuiltin
	roleTag
	roleAttribute
	roleProperty
	roleInserted
	roleDeleted
	roleMeta
)

// RoleOf maps a chroma token type to a highlight.Role.
func RoleOf(t TokenType) uint8 {
	switch t {
	case KeywordType, NameClass, NameException:
		return roleType
	case KeywordConstant, NameConstant, NameEntity, LiteralStringBoolean:
		return roleConstant
	case NameBuiltin, NameBuiltinPseudo:
		return roleBuiltin
	case NameFunction, NameFunctionMagic:
		return roleFunction
	case NameTag:
		return roleTag
	case NameAttribute:
		return roleAttribute
	case NameProperty:
		return roleProperty
	case NameDecorator, GenericHeading, GenericSubheading, GenericPrompt:
		return roleMeta
	case GenericInserted:
		return roleInserted
	case GenericDeleted, GenericError, GenericTraceback:
		return roleDeleted
	case OperatorWord:
		return roleKeyword
	}
	switch {
	case t.InCategory(Keyword):
		return roleKeyword
	case t.InSubCategory(LiteralString):
		return roleString
	case t.InSubCategory(LiteralNumber), t == LiteralDate:
		return roleNumber
	case t.InCategory(Operator):
		return roleOperator
	case t.InCategory(Punctuation):
		return rolePunctuation
	case t.InCategory(Comment):
		return roleComment
	}
	return roleText
}
