package analytics

import (
	"fmt"
	"strings"
	"unicode"
)

type tokenKind int

const (
	tEOF tokenKind = iota
	tWord
	tString
	tNumber
	tSymbol
)

type token struct {
	kind tokenKind
	text string
	pos  int
}

// maxQuery bounds a query's length: a question, not a program.
const maxQuery = 4096

// lex splits a query into words, quoted text, numbers and symbols. A quote
// inside quoted text is written twice, as in SQL: 'O”Brien'.
func lex(text string) ([]token, error) {
	if len(text) > maxQuery {
		return nil, &Error{Pos: maxQuery, Message: fmt.Sprintf("a query is at most %d characters", maxQuery)}
	}
	var out []token
	for i := 0; i < len(text); {
		c := rune(text[i])
		switch {
		case unicode.IsSpace(c):
			i++
		case c == '\'':
			var b strings.Builder
			j := i + 1
			for {
				if j >= len(text) {
					return nil, &Error{Pos: i, Message: "unterminated text: a quote is missing"}
				}
				if text[j] == '\'' {
					if j+1 < len(text) && text[j+1] == '\'' {
						b.WriteByte('\'')
						j += 2
						continue
					}
					break
				}
				b.WriteByte(text[j])
				j++
			}
			out = append(out, token{kind: tString, text: b.String(), pos: i})
			i = j + 1
		case c >= '0' && c <= '9', c == '.' && i+1 < len(text) && text[i+1] >= '0' && text[i+1] <= '9':
			j := i
			for j < len(text) && (text[j] >= '0' && text[j] <= '9' || text[j] == '.') {
				j++
			}
			out = append(out, token{kind: tNumber, text: text[i:j], pos: i})
			i = j
		case c == '_' || unicode.IsLetter(c):
			j := i
			for j < len(text) && (text[j] == '_' || text[j] == '.' || unicode.IsLetter(rune(text[j])) || unicode.IsDigit(rune(text[j]))) {
				j++
			}
			out = append(out, token{kind: tWord, text: text[i:j], pos: i})
			i = j
		default:
			for _, s := range []string{"<=", ">=", "!=", "<>"} {
				if strings.HasPrefix(text[i:], s) {
					out = append(out, token{kind: tSymbol, text: s, pos: i})
					i += 2
					goto next
				}
			}
			if strings.ContainsRune("*,()[]=<>;", c) {
				out = append(out, token{kind: tSymbol, text: string(c), pos: i})
				i++
				continue
			}
			return nil, &Error{Pos: i, Message: fmt.Sprintf("unexpected character %q", c)}
		next:
		}
	}
	return out, nil
}
