package lexer

import (
	"fmt"
	"strings"
	"unicode"
)

type TokenType string

const (
	TokenEOF        TokenType = "EOF"
	TokenKeyword    TokenType = "KEYWORD"
	TokenIdentifier TokenType = "IDENTIFIER"
	TokenNumber     TokenType = "NUMBER"
	TokenString     TokenType = "STRING"
	TokenSymbol     TokenType = "SYMBOL"
	TokenError      TokenType = "ERROR"
)

type Token struct {
	Type   TokenType
	Value  string
	Line   int
	Column int
}

type Lexer struct {
	input []rune
	pos   int
	line  int
	col   int
}

func NewLexer(input string) *Lexer {
	return &Lexer{
		input: []rune(input),
		pos:   0,
		line:  1,
		col:   1,
	}
}

func (l *Lexer) peek() rune {
	if l.pos >= len(l.input) {
		return 0
	}
	return l.input[l.pos]
}

func (l *Lexer) advance() rune {
	if l.pos >= len(l.input) {
		return 0
	}
	ch := l.input[l.pos]
	l.pos++
	if ch == '\n' {
		l.line++
		l.col = 1
	} else {
		l.col++
	}
	return ch
}

func (l *Lexer) Tokenize() ([]Token, error) {
	var tokens []Token
	for {
		l.skipWhitespaceAndComments()
		ch := l.peek()
		if ch == 0 {
			tokens = append(tokens, Token{Type: TokenEOF, Value: "", Line: l.line, Column: l.col})
			break
		}

		tok, err := l.nextValToken()
		if err != nil {
			return nil, err
		}
		tokens = append(tokens, tok)
	}
	return tokens, nil
}

func (l *Lexer) skipWhitespaceAndComments() {
	for {
		ch := l.peek()
		if unicode.IsSpace(ch) {
			l.advance()
			continue
		}
		// Comment '--' support
		if ch == '-' && l.pos+1 < len(l.input) && l.input[l.pos+1] == '-' {
			l.advance()
			l.advance()
			for l.peek() != '\n' && l.peek() != 0 {
				l.advance()
			}
			continue
		}
		break
	}
}

func (l *Lexer) nextValToken() (Token, error) {
	ch := l.peek()
	line := l.line
	col := l.col

	// 1. Strings: 'value' (escaped with double single quotes: 'value''s')
	if ch == '\'' {
		l.advance()
		var sb strings.Builder
		for {
			c := l.peek()
			if c == 0 {
				return Token{}, fmt.Errorf("unterminated string literal starting at line %d, col %d", line, col)
			}
			if c == '\'' {
				l.advance()
				if l.peek() == '\'' {
					l.advance()
					sb.WriteRune('\'')
					continue
				}
				break
			}
			sb.WriteRune(l.advance())
		}
		return Token{Type: TokenString, Value: sb.String(), Line: line, Column: col}, nil
	}

	// 2. Quoted Identifiers: "name" or `name`
	if ch == '"' || ch == '`' {
		quote := l.advance()
		var sb strings.Builder
		for {
			c := l.peek()
			if c == 0 {
				return Token{}, fmt.Errorf("unterminated quoted identifier starting at line %d, col %d", line, col)
			}
			if c == quote {
				l.advance()
				break
			}
			sb.WriteRune(l.advance())
		}
		return Token{Type: TokenIdentifier, Value: sb.String(), Line: line, Column: col}, nil
	}

	// 3. Numeric Literals
	if unicode.IsDigit(ch) || (ch == '.' && unicode.IsDigit(l.pos+1 < len(l.input) && l.input[l.pos+1])) {
		var sb strings.Builder
		hasDot := false
		for {
			c := l.peek()
			if c == '.' {
				if hasDot {
					break
				}
				hasDot = true
				sb.WriteRune(l.advance())
			} else if unicode.IsDigit(c) {
				sb.WriteRune(l.advance())
			} else {
				break
			}
		}
		return Token{Type: TokenNumber, Value: sb.String(), Line: line, Column: col}, nil
	}

	// 4. Identifiers & Keywords
	if unicode.IsLetter(ch) || ch == '_' {
		var sb strings.Builder
		for {
			c := l.peek()
			if unicode.IsLetter(c) || unicode.IsDigit(c) || c == '_' || c == '.' {
				sb.WriteRune(l.advance())
			} else {
				break
			}
		}
		val := sb.String()
		upper := strings.ToUpper(val)

		if isKeyword(upper) {
			return Token{Type: TokenKeyword, Value: upper, Line: line, Column: col}, nil
		}
		return Token{Type: TokenIdentifier, Value: val, Line: line, Column: col}, nil
	}

	// 5. Symbols & Operators
	symbols := []string{
		"!=", "<=", ">=", "<>", "==",
		"=", "<", ">", ",", "(", ")", ";", "*", "+", "-", "/", "%",
	}

	for _, sym := range symbols {
		if l.pos+len(sym) <= len(l.input) {
			substr := string(l.input[l.pos : l.pos+len(sym)])
			if substr == sym {
				for i := 0; i < len(sym); i++ {
					l.advance()
				}
				return Token{Type: TokenSymbol, Value: sym, Line: line, Column: col}, nil
			}
		}
	}

	invalid := l.advance()
	return Token{}, fmt.Errorf("unexpected character '%c' at line %d, col %d", invalid, line, col)
}

func isKeyword(val string) bool {
	keywords := map[string]bool{
		"SELECT": true, "INSERT": true, "INTO": true, "VALUES": true, "UPDATE": true, "SET": true,
		"DELETE": true, "FROM": true, "WHERE": true, "ORDER": true, "BY": true, "LIMIT": true,
		"OFFSET": true, "AND": true, "OR": true, "NOT": true, "NULL": true, "CREATE": true,
		"TABLE": true, "DATABASE": true, "INDEX": true, "DROP": true, "SHOW": true, "DATABASES": true,
		"TABLES": true, "INDEXES": true, "DESCRIBE": true, "USE": true, "BEGIN": true, "COMMIT": true,
		"ROLLBACK": true, "SAVEPOINT": true, "RELEASE": true, "EXPLAIN": true, "ANALYZE": true,
		"USER": true, "ROLE": true, "GRANT": true, "REVOKE": true, "TO": true, "IDENTIFIED": true,
		"PREPARE": true, "EXECUTE": true, "DEALLOCATE": true, "COPY": true, "WITH": true, "CSV": true,
		"HEADER": true, "PROCEDURE": true, "CALL": true, "AS": true, "IF": true, "EXISTS": true,
		"DISTINCT": true, "HAVING": true, "UNION": true, "ALL": true, "EXCEPT": true, "INTERSECT": true,
		"RECURSIVE": true, "VIEW": true, "MATERIALIZED": true, "REFRESH": true, "CASE": true,
		"WHEN": true, "THEN": true, "ELSE": true, "COALESCE": true, "NULLIF": true, "CAST": true,
		"JOIN": true, "ON": true, "LEFT": true, "RIGHT": true, "FULL": true, "OUTER": true,
		"CROSS": true, "INNER": true, "PRIMARY": true, "KEY": true, "ADD": true, "COLUMN": true,
		"RENAME": true, "ALTER": true, "TRUNCATE": true,
	}
	return keywords[val]
}
