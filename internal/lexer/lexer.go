// Package lexer turns Ant source into tokens, applying the line-ending rule of section 2.
package lexer

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"ant-lang.org/internal/temporal"
	"ant-lang.org/internal/token"
	"ant-lang.org/value"
)

// Error is a lexical error.
type Error struct {
	Pos token.Pos
	Msg string
	// AtEnd marks an error the end of the source caused, such as an element still open there,
	// so that more input may complete it.
	AtEnd bool
}

func (e *Error) Error() string { return fmt.Sprintf("%d:%d: %s", e.Pos.Line, e.Pos.Col, e.Msg) }

// bail unwinds a recovering lexer to the token it was scanning, once the error is recorded.
type bail struct{}

type lexer struct {
	src     string
	pos     int
	line    int
	col     int
	toks    []token.Token
	nesting int             // interpolations entered, bounded by maxNesting
	noRegex bool            // read / as the operator always, for the differential test of the operand rule
	lines   []int           // the byte offset at which each line starts
	layout  bool            // keep the comments, for the formatter
	shebang bool            // skip a #! first line, as in a file run as a command
	comment []token.Comment // the comments kept in layout mode, in source order
	// brackets holds the open brackets of the current token stream, innermost last, so that a <
	// at the start of a line inside ( or [ stays a comparison (section 2).
	brackets []byte
	// recover makes the lexer go on past an error, recording it in errs: a construct the error
	// leaves unfinished ends where the error is, or at the end of its line, and what cannot be
	// read at all becomes a Bad token.
	recover bool
	errs    []*Error
	// oneLine counts the strings being read again to end at their first line (see string).
	oneLine int
	// unclosed is set when an interpolation ended at the end of the source while recovering, so
	// that the string around it reports nothing more.
	unclosed bool
	// open holds the names of the markup elements being read, outermost first, so that an end
	// tag that closes an outer one can be left for it when recovering.
	open []string
}

// maxNesting bounds the nesting of interpolations, so that no input can overflow the
// Go stack in the lexer.
const maxNesting = 1000

// Lex tokenizes src. The token stream ends with a Newline (unless empty) and an EOF.
func Lex(src string) ([]token.Token, error) { return LexWith(src, true) }

// LexWith tokenizes src as Lex does. With regex false, a / never begins a regular expression
// literal, which gives the lexer as it was before the literal existed; the fuzz test compares
// the two on every input in which the literal does not occur.
func LexWith(src string, regex bool) (toks []token.Token, err error) {
	toks, _, err = lex(&lexer{src: src, noRegex: !regex})
	return toks, err
}

// LexLayout tokenizes src as Lex does, and also returns its comments in source order, for the
// formatter, which must print them where they were. With shebang true, src is a file, and a first
// line that starts with #! is skipped (section 2); it is returned as the first comment.
func LexLayout(src string, shebang bool) ([]token.Token, []token.Comment, error) {
	return lex(&lexer{src: src, layout: true, shebang: shebang})
}

// LexRecover tokenizes src as LexLayout does but goes on past every error, for an editor, and
// returns the errors found in source order. A string or raw string that no later quote or
// backtick closes ends at the end of its first line, and a comment left open at the end of the
// source; a construct that cannot be read at all becomes a Bad token; and markup that is
// malformed is read as far as it goes. Tokens come out as they would once the errors
// were fixed, as far as the lexer can tell.
func LexRecover(src string, shebang bool) ([]token.Token, []token.Comment, []*Error) {
	l := &lexer{src: src, layout: true, shebang: shebang, recover: true}
	toks, comments, err := lex(l)
	if err != nil {
		// Only a lexer that is not recovering reports an error this way.
		panic("lexer: an error escaped recovery: " + err.Error())
	}
	return toks, comments, l.errs
}

// LexImports tokenizes the import declarations that src, a file, starts with, going on past an
// error as LexRecover does. It stops at the first token of the statement after them, which is
// the last it returns, so a file is read no further than its imports.
func LexImports(src string) []token.Token {
	l := &lexer{src: src, recover: true, line: 1, col: 1, lines: []int{0}}
	if l.has("#!") {
		for !l.atEnd(0) && !l.lineBreak(0) {
			l.advance(1)
		}
	}
	depth := 0
	for l.scan(func(t token.Token) bool {
		n := len(l.toks)
		if depth == 0 && (n == 1 || l.toks[n-2].Kind == token.Newline) && !t.Is("import") {
			return true
		}
		if t.Kind == token.Op {
			switch t.Text {
			case "(", "[", "{":
				depth++
			case ")", "]", "}":
				depth = max(depth-1, 0)
			}
		}
		return false
	}) {
	}
	return l.toks
}

func lex(l *lexer) (toks []token.Token, comments []token.Comment, err error) {
	l.line, l.col, l.lines = 1, 1, []int{0}
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(*Error); ok {
				toks, comments, err = nil, nil, e
				return
			}
			panic(r)
		}
	}()
	if !utf8.ValidString(l.src) {
		l.invalidUTF8()
	}
	if l.shebang && l.has("#!") {
		for !l.atEnd(0) && !l.lineBreak(0) {
			l.advance(1)
		}
		l.keepComment(token.Pos{Line: 1, Col: 1}, 0)
	}
	for l.scan(l.toplevel) {
	}
	if len(l.toks) > 0 && l.toks[len(l.toks)-1].Kind != token.Newline {
		l.emit(token.Token{Kind: token.Newline, Pos: l.here()})
	}
	l.emit(token.Token{Kind: token.EOF, Pos: l.here()})
	return l.toks, l.comment, nil
}

// fail reports an error and stops reading the token: when recovering, the error is recorded and
// the token being scanned becomes a Bad token (see scan); otherwise it ends the lexing.
func (l *lexer) fail(pos token.Pos, format string, args ...any) {
	if l.recover {
		l.record(pos, format, args...)
		panic(bail{})
	}
	panic(&Error{Pos: pos, Msg: fmt.Sprintf(format, args...)})
}

// soft reports an error that the lexer can read past: when recovering, it records the error and
// returns true, and the caller takes the way out it names; otherwise it fails as fail does.
func (l *lexer) soft(pos token.Pos, format string, args ...any) bool {
	if !l.recover {
		l.fail(pos, format, args...)
	}
	l.record(pos, format, args...)
	return true
}

// softAtEnd is soft for an error the end of the source caused (Error.AtEnd).
func (l *lexer) softAtEnd(pos token.Pos, format string, args ...any) bool {
	if !l.recover {
		panic(&Error{Pos: pos, Msg: fmt.Sprintf(format, args...), AtEnd: true})
	}
	l.record(pos, format, args...)
	return true
}

// record keeps an error, once per position and message.
func (l *lexer) record(pos token.Pos, format string, args ...any) {
	e := &Error{Pos: pos, Msg: fmt.Sprintf(format, args...)}
	for _, have := range l.errs {
		if have.Pos == pos && have.Msg == e.Msg {
			return
		}
	}
	l.errs = append(l.errs, e)
}

// invalidUTF8 fails at the first byte of src where no UTF-8 sequence is, since a source
// file is UTF-8 text (section 2) and a string literal must not carry other bytes into a program.
func (l *lexer) invalidUTF8() {
	line, col := 1, 1
	for i := 0; i < len(l.src); {
		r, size := utf8.DecodeRuneInString(l.src[i:])
		if r == utf8.RuneError && size == 1 {
			if l.soft(token.Pos{Line: line, Col: col}, "the source is not UTF-8 text at the byte 0x%02X", l.src[i]) {
				return // the byte is reported again as an unexpected character where it is reached
			}
		}
		switch {
		case l.src[i] == '\n', l.src[i] == '\r' && (i+1 == len(l.src) || l.src[i+1] != '\n'):
			line, col = line+1, 1
		default:
			col += size
		}
		i += size
	}
}

func (l *lexer) here() token.Pos { return token.Pos{Line: l.line, Col: l.col} }

// peek returns the byte k bytes ahead. Past the end it returns 0, which only keeps a test of the
// byte from holding there: a NUL byte is a character like any other, so the end of the input is
// tested with atEnd and never by comparing with 0.
func (l *lexer) peek(k int) byte {
	if l.atEnd(k) {
		return 0
	}
	return l.src[l.pos+k]
}

// atEnd reports whether the input ends k bytes ahead.
func (l *lexer) atEnd(k int) bool { return l.pos+k >= len(l.src) }

func (l *lexer) has(s string) bool { return strings.HasPrefix(l.src[l.pos:], s) }

// noOperand reports whether nothing that starts an operand follows k bytes ahead on the line:
// only spaces and tabs, then a line break, the end, or a closing ), ], }, a comma, or a semicolon.
func (l *lexer) noOperand(k int) bool {
	for ; !l.atEnd(k); k++ {
		switch c := l.src[l.pos+k]; c {
		case ' ', '\t':
		case '\n', '\r', ')', ']', '}', ',', ';':
			return true
		default:
			return false
		}
	}
	return true
}

// lineBreak reports whether a line break starts k bytes ahead: a \n, or a \r not followed by a
// \n (section 2). The \r of a \r\n is white space before the \n.
func (l *lexer) lineBreak(k int) bool {
	if l.atEnd(k) {
		return false
	}
	switch l.src[l.pos+k] {
	case '\n':
		return true
	case '\r':
		return l.atEnd(k+1) || l.src[l.pos+k+1] != '\n'
	}
	return false
}

// NormalizeBreaks returns s with each \r that is a line break on its own replaced by \n, so that
// every line break holds a \n and its lines can be found and counted by \n. The offsets do not
// change.
func NormalizeBreaks(s string) string {
	if !strings.Contains(s, "\r") {
		return s
	}
	b := []byte(s)
	for i, c := range b {
		if c == '\r' && (i+1 == len(b) || b[i+1] != '\n') {
			b[i] = '\n'
		}
	}
	return string(b)
}

func (l *lexer) advance(n int) {
	for i := 0; i < n && !l.atEnd(0); i++ {
		if l.lineBreak(0) {
			l.line++
			l.col = 1
			l.lines = append(l.lines, l.pos+1)
		} else {
			l.col++
		}
		l.pos++
	}
}

// emit appends t, which starts at t.Pos and ends where the lexer stands.
func (l *lexer) emit(t token.Token) {
	t.Off, t.End, t.EndPos = l.offset(t.Pos), l.pos, l.here()
	if t.Kind == token.Newline {
		t.End, t.EndPos = t.Off, t.Pos
	}
	if t.Kind == token.Op {
		switch t.Text {
		case "(", "[", "{":
			l.brackets = append(l.brackets, t.Text[0])
		case ")", "]", "}":
			if len(l.brackets) > 0 {
				l.brackets = l.brackets[:len(l.brackets)-1]
			}
		}
	}
	l.toks = append(l.toks, t)
}

// offset is the byte offset of a position the lexer has passed.
func (l *lexer) offset(p token.Pos) int { return l.lines[p.Line-1] + p.Col - 1 }

// keepComment records the comment from start to where the lexer stands, in layout mode.
func (l *lexer) keepComment(pos token.Pos, start int) {
	if l.layout {
		l.comment = append(l.comment, token.Comment{Text: l.src[start:l.pos], Pos: pos, EndPos: l.here(), Off: start, End: l.pos})
	}
}

// lastContinues reports whether the previous token cannot end an expression, so that a line
// break after it is not a statement end.
func (l *lexer) lastContinues() bool {
	if len(l.toks) == 0 {
		return true
	}
	t := l.toks[len(l.toks)-1]
	switch t.Kind {
	case token.Newline:
		return true
	case token.Op:
		return t.Text != ")" && t.Text != "]" && t.Text != "}" && t.Text != ";" && t.Text != "..."
	case token.Keyword:
		// The keywords that can end an expression: the operands, and the three jumps, which
		// are not operands (section 2). Every other keyword continues the line.
		return !operandKeywords[t.Text] && t.Text != "return" && t.Text != "break" && t.Text != "continue"
	}
	return false
}

// lastIs reports whether the previous token is the keyword word. A return at the end of a line
// ends its statement even when the next line starts with ., ?., |, or else (section 2).
func (l *lexer) lastIs(word string) bool {
	return len(l.toks) > 0 && l.toks[len(l.toks)-1].Kind == token.Keyword && l.toks[len(l.toks)-1].Text == word
}

// operandKeywords are the keywords that are operands, after which a / is division.
var operandKeywords = map[string]bool{"true": true, "false": true, "null": true, "void": true}

// Operand reports whether t is an operand in the sense of section 2: an identifier, a literal of
// any kind, true, false, null, void, or a closing bracket. After an operand a / is division.
func Operand(t token.Token) bool {
	switch t.Kind {
	case token.Ident, token.Int, token.Float, token.Duration, token.String, token.Template, token.Regex, token.Html:
		return true
	case token.Keyword:
		return operandKeywords[t.Text]
	case token.Op:
		return t.Text == ")" || t.Text == "]" || t.Text == "}"
	}
	return false
}

// regexAllowed reports whether a / here begins a regular expression literal: when the last
// token, skipping line breaks, is not an Operand (section 2). With no previous token, at the
// start of a file or of an interpolation, a / begins a literal.
func (l *lexer) regexAllowed() bool {
	for i := len(l.toks) - 1; i >= 0; i-- {
		if t := l.toks[i]; t.Kind != token.Newline {
			return !Operand(t)
		}
	}
	return true
}

// nextLineContinues reports whether the next non-blank, non-comment text starts with ".",
// "?.", "|", or "else", which continues the expression (section 2).
func (l *lexer) nextLineContinues() bool {
	i := l.pos
	src := l.src
	for i < len(src) {
		switch {
		case src[i] == ' ' || src[i] == '\t' || src[i] == '\r' || src[i] == '\n':
			i++
		case strings.HasPrefix(src[i:], "//"):
			j := strings.IndexAny(src[i:], "\r\n")
			if j < 0 {
				return false
			}
			i += j
		case strings.HasPrefix(src[i:], "/*"):
			j := strings.Index(src[i+2:], "*/")
			if j < 0 {
				return false
			}
			i += 2 + j + 2
		default:
			rest := src[i:]
			if strings.HasPrefix(rest, "...") || strings.HasPrefix(rest, "||") {
				return false
			}
			if strings.HasPrefix(rest, ".") || strings.HasPrefix(rest, "?.") || strings.HasPrefix(rest, "|") {
				return true
			}
			if strings.HasPrefix(rest, "else") && (len(rest) == 4 || !isIdentChar(rest[4])) {
				return true
			}
			return false
		}
	}
	return false
}

// toplevel is the default mode: it never stops before the end of the source.
func (l *lexer) toplevel(t token.Token) bool { return false }

// scan lexes one token, or whitespace and comments. It returns false at the end of the source
// or when stop reports that the token just scanned ends the current stream. When recovering, an
// error that fail reports inside a token ends the token where the error is: what was read becomes
// a Bad token, at least one character long so that the lexer makes progress.
func (l *lexer) scan(stop func(token.Token) bool) (more bool) {
	if l.atEnd(0) {
		return false
	}
	if l.recover {
		start, pos, n := l.pos, l.here(), len(l.toks)
		defer func() {
			if r := recover(); r != nil {
				if _, ok := r.(bail); !ok {
					panic(r)
				}
				l.toks = l.toks[:n]
				if l.pos == start {
					_, size := utf8.DecodeRuneInString(l.src[l.pos:])
					l.advance(size)
				}
				l.emit(token.Token{Kind: token.Bad, Text: l.src[start:l.pos], Pos: pos})
				more = !stop(l.toks[len(l.toks)-1])
			}
		}()
	}
	c := l.src[l.pos]
	pos := l.here()
	switch {
	case l.lineBreak(0):
		if !l.lastContinues() && (l.lastIs("return") || !l.nextLineContinues()) {
			l.emit(token.Token{Kind: token.Newline, Pos: pos})
		}
		l.advance(1)
		return true
	case c == ' ' || c == '\t' || c == '\r':
		l.advance(1)
		return true
	case l.has("//"):
		start := l.pos
		for !l.atEnd(0) && !l.lineBreak(0) {
			l.advance(1)
		}
		l.keepComment(pos, start)
		return true
	case l.has("/*"):
		end := strings.Index(l.src[l.pos+2:], "*/")
		start := l.pos
		if end < 0 && l.soft(pos, "unterminated block comment") {
			l.advance(len(l.src) - l.pos) // the comment runs to the end
		} else {
			l.advance(2 + end + 2)
		}
		l.keepComment(pos, start)
		return true
	case isDigit(c):
		l.number()
	case isLetter(c) || c == '_':
		l.identifier()
	case c == '"':
		l.string()
	case c == '`':
		l.raw()
	case c == '.' && isDigit(l.peek(1)):
		l.fail(pos, "a float literal needs a digit before the point")
	case c == '/' && !l.noRegex && l.regexAllowed():
		l.regex()
	case c == '<' && l.markupAllowed():
		l.markup()
	default:
		l.operator()
	}
	return !stop(l.toks[len(l.toks)-1])
}

// regex scans a regular expression literal at its opening /: the source up to the closing /,
// and the flags after it. A \ escapes the next character, so \/ does not end the literal, and
// neither does a / inside a character class; the literal stays on one line. Inside a \Q...\E
// span, which RE2 ends at the first \E, a / still ends the literal unless a \ precedes it, and
// nothing else is special. The source is kept as written, and value.NewRegex normalizes it when
// the parser builds the pattern.
func (l *lexer) regex() {
	pos := l.here()
	// A / right after a * that does not end a regular expression is most likely the */ of a
	// block comment that a nested /* ended early: block comments do not nest (section 2).
	unterminated := "unterminated regular expression"
	if l.pos > 0 && l.src[l.pos-1] == '*' {
		unterminated = "*/ outside a comment: block comments do not nest, so an earlier */ ended the comment"
	}
	l.advance(1)
	start := l.pos
	inClass, inSpan := false, false
	for {
		c := l.peek(0)
		switch {
		case l.atEnd(0) || c == '\n' || c == '\r':
			l.fail(pos, "%s", unterminated)
		case inSpan && l.has(`\E`):
			inSpan = false
			l.advance(2)
			continue
		case inSpan && l.has(`\/`):
			l.advance(2)
			continue
		case inSpan && c != '/':
			l.advance(1)
			continue
		case c == '\\':
			if l.atEnd(1) || l.peek(1) == '\n' || l.peek(1) == '\r' {
				l.fail(pos, "%s", unterminated)
			}
			inSpan = !inClass && l.peek(1) == 'Q'
			l.advance(2)
			continue
		case c == '[':
			if inClass && l.peek(1) == ':' {
				// A POSIX name such as [:alpha:], whose ] does not end the class.
				l.advance(2)
				for !l.atEnd(0) && l.peek(0) != '\n' && l.peek(0) != '\r' && !(l.peek(0) == ':' && l.peek(1) == ']') {
					l.advance(1)
				}
				if l.peek(0) == ':' {
					l.advance(2)
				}
				continue
			}
			inClass = true
		case c == ']':
			inClass = false
		case c == '/' && !inClass:
			source := l.src[start:l.pos]
			l.advance(1)
			flagPos := l.here()
			flagStart := l.pos
			for isIdentChar(l.peek(0)) {
				l.advance(1)
			}
			flags, err := value.RegexFlags(l.src[flagStart:l.pos])
			if err != nil && l.soft(flagPos, "%s", err) {
				flags = ""
			}
			l.emit(token.Token{Kind: token.Regex, Text: source, Flags: flags, Pos: pos})
			return
		}
		l.advance(1)
	}
}

func (l *lexer) operator() {
	pos := l.here()
	// Spellings from other languages that are never Ant (section 3, Variables; section 5,
	// Operators) name the Ant form. A -- is one only where no operand follows, since a--b is
	// a - -b.
	for _, op := range [][2]string{{"===", "=="}, {"!==", "!="}} {
		if l.has(op[0]) {
			l.soft(pos, "there is no %s: write %s, which never converts", op[0], op[1])
			l.advance(3)
			l.emit(token.Token{Kind: token.Op, Text: op[1], Pos: pos})
			return
		}
	}
	if l.has("++") || l.has("--") && l.noOperand(2) {
		op := l.src[l.pos : l.pos+2]
		l.soft(pos, "there is no %s: write %c= 1", op, op[0])
		l.advance(2)
		return
	}
	for _, op := range []string{"...", "?.", "??", "==", "!=", "<=", ">=", "&&", "||", "+=", "-=", "*=", "/=", "%="} {
		if l.has(op) {
			l.advance(len(op))
			l.emit(token.Token{Kind: token.Op, Text: op, Pos: pos})
			return
		}
	}
	c := l.src[l.pos]
	if strings.IndexByte("+-*/%<>=!|.,:;()[]{}", c) >= 0 {
		l.advance(1)
		l.emit(token.Token{Kind: token.Op, Text: string(c), Pos: pos})
		return
	}
	r, _ := utf8.DecodeRuneInString(l.src[l.pos:])
	l.fail(pos, "unexpected character %q", r)
}

func isDigit(c byte) bool     { return c >= '0' && c <= '9' }
func isLetter(c byte) bool    { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }
func isHex(c byte) bool       { return isDigit(c) || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' }
func isOctal(c byte) bool     { return c >= '0' && c <= '7' }
func isBinary(c byte) bool    { return c == '0' || c == '1' }
func isIdentChar(c byte) bool { return token.IsIdentByte(c) }

// digits scans digit { ["_"] digit }: at least one digit, underscores only between digits.
func (l *lexer) digits(allowed func(byte) bool, what string) {
	if !allowed(l.peek(0)) {
		l.fail(l.here(), "malformed %s literal", what)
	}
	l.advance(1)
	for {
		switch {
		case allowed(l.peek(0)):
			l.advance(1)
		case l.peek(0) == '_' && allowed(l.peek(1)):
			l.advance(2)
		default:
			return
		}
	}
}

func (l *lexer) number() {
	pos := l.here()
	start := l.pos
	kind := token.Int
	base := 10
	switch {
	case l.has("0x"):
		l.advance(2)
		base = 16
		l.digits(isHex, "hexadecimal")
	case l.has("0o"):
		l.advance(2)
		base = 8
		l.digits(isOctal, "octal")
	case l.has("0b"):
		l.advance(2)
		base = 2
		l.digits(isBinary, "binary")
	default:
		l.digits(isDigit, "number")
		if l.src[start] == '0' && l.pos-start > 1 {
			l.fail(pos, "a decimal literal other than 0 cannot start with 0: write 0o for octal, as in 0o7")
		}
		if l.peek(0) == '.' {
			if !isDigit(l.peek(1)) {
				l.fail(l.here(), "a float literal needs a digit after the point")
			}
			kind = token.Float
			l.advance(1)
			l.digits(isDigit, "number")
		}
		if l.peek(0) == 'e' {
			kind = token.Float
			l.advance(1)
			if l.peek(0) == '+' || l.peek(0) == '-' {
				l.advance(1)
			}
			l.digits(isDigit, "exponent")
		}
	}
	switch c := l.peek(0); {
	case (c == 'X' || c == 'O' || c == 'B') && l.src[start:l.pos] == "0":
		l.fail(l.here(), "malformed number literal: write the prefix 0%c in lowercase", c+'a'-'A')
	case c == 'E' && base == 10 && !strings.Contains(l.src[start:l.pos], "e"):
		l.fail(l.here(), "malformed number literal: write the exponent with a lowercase e")
	case isLetter(c) && base == 10:
		l.duration(pos, start)
		return
	case strings.IndexByte("hmsun", c) >= 0 && !(base == 16 && isHex(c)):
		l.fail(pos, "malformed duration literal: a duration is decimal, as 1s")
	case c == '_':
		l.fail(l.here(), "malformed number literal: _ goes between digits")
	case isIdentChar(c):
		l.fail(l.here(), "malformed number literal")
	case base == 10 && (l.has("µ") || l.has("μ")):
		l.fail(l.here(), "malformed duration literal: write microseconds as us")
	}
	text := l.src[start:l.pos]
	clean := strings.ReplaceAll(text, "_", "")
	t := token.Token{Kind: kind, Text: text, Pos: pos}
	if kind == token.Int {
		if base != 10 {
			clean = clean[2:]
		}
		v, err := strconv.ParseInt(clean, base, 64)
		if err != nil {
			l.fail(pos, "integer literal %s does not fit an int", text)
		}
		t.Value = v
	} else {
		v, err := strconv.ParseFloat(clean, 64)
		// A nonzero literal that rounds to 0.0 is as far out of range as one that rounds to
		// infinity.
		mantissa, _, _ := strings.Cut(clean, "e")
		if err != nil || v == 0 && strings.Trim(mantissa, "0.") != "" {
			l.fail(pos, "float literal %s is out of range", text)
		}
		t.Float = v
	}
	l.emit(t)
}

// duration reads the rest of a duration literal whose first number has been read: the whole
// adjacent run of letters, digits, underscores, and points followed by a digit, checked by the
// literal's grammar (section 2).
func (l *lexer) duration(pos token.Pos, start int) {
	if strings.ContainsAny(l.src[start:l.pos], "eE") {
		l.fail(pos, "malformed duration literal: a duration has no exponent")
	}
	for isIdentChar(l.peek(0)) || l.peek(0) == '.' && isDigit(l.peek(1)) {
		l.advance(1)
	}
	if l.has("µ") || l.has("μ") {
		l.fail(l.here(), "malformed duration literal: write microseconds as us")
	}
	text := l.src[start:l.pos]
	if _, err := temporal.DurationLiteral(text); err != nil {
		l.fail(pos, "%s", err)
	}
	l.emit(token.Token{Kind: token.Duration, Text: text, Pos: pos})
}

func (l *lexer) identifier() {
	pos := l.here()
	start := l.pos
	for isIdentChar(l.peek(0)) {
		l.advance(1)
	}
	word := l.src[start:l.pos]
	kind := token.Ident
	afterDot := len(l.toks) > 0 && l.toks[len(l.toks)-1].Kind == token.Op &&
		(l.toks[len(l.toks)-1].Text == "." || l.toks[len(l.toks)-1].Text == "?.")
	switch {
	case afterDot:
		// A field name: any word is a name after a dot (section 2).
	case token.IsReserved(word):
		kind = token.Reserved
	case token.IsKeyword(word):
		kind = token.Keyword
	}
	l.emit(token.Token{Kind: kind, Text: word, Pos: pos})
}

// escape is called at a backslash; it validates the escape, steps over it, and returns the
// character it denotes. When recovering, a bad escape is kept as written.
func (l *lexer) escape() string {
	pos := l.here()
	start := l.pos
	l.advance(1)
	c := l.peek(0)
	switch c {
	case 'n':
		l.advance(1)
		return "\n"
	case 't':
		l.advance(1)
		return "\t"
	case 'r':
		l.advance(1)
		return "\r"
	case '\\', '"', '$':
		l.advance(1)
		return string(c)
	case '`':
		if l.soft(pos, "bad escape '\\`': a backtick needs no escape in a string") {
			l.advance(1)
			return "`"
		}
	case 'u':
		if l.peek(1) != '{' {
			if l.soft(pos, "bad escape: \\u needs a {...} code") {
				l.advance(1)
				return l.src[start:l.pos]
			}
		}
		l.advance(2)
		digits := l.pos
		for isHex(l.peek(0)) {
			l.advance(1)
		}
		if l.pos == digits || l.peek(0) != '}' {
			if l.soft(pos, "bad escape: \\u{...} needs hexadecimal digits") {
				return l.src[start:l.pos]
			}
		}
		v, err := strconv.ParseUint(l.src[digits:l.pos], 16, 21)
		if err != nil || v > 0x10FFFF || (v >= 0xD800 && v <= 0xDFFF) {
			if l.soft(pos, "bad escape: \\u{%s} is not a Unicode scalar value", l.src[digits:l.pos]) {
				l.advance(1)
				return l.src[start:l.pos]
			}
		}
		l.advance(1)
		return string(rune(v))
	}
	if l.atEnd(0) {
		l.fail(pos, "unterminated string")
	}
	if l.lineBreak(0) || c == '\r' {
		if l.soft(pos, "bad escape: a \\ before a line break; a string spans lines without one") {
			l.advance(1)
			return l.src[start:l.pos]
		}
	}
	if l.soft(pos, "bad escape '\\%c'", c) {
		_, size := utf8.DecodeRuneInString(l.src[l.pos:])
		l.advance(size)
		return l.src[start:l.pos]
	}
	return ""
}

// string scans a string at its opening quote (section 2): text with escapes and ${...}
// interpolations, which may span lines, each line break one \n in the value. A string without an
// interpolation is a String token, and one with them a Template token. When recovering, a string
// left open to the end of the source ends at the end of its first line instead, so that an editor
// reads the code after a stray quote as code. The strings nested in a string read again that way
// end at their first line too, so that each level is read again at most once.
func (l *lexer) string() {
	if !l.recover {
		l.stringUntil(false)
		return
	}
	if l.oneLine > 0 {
		l.stringUntil(true)
		return
	}
	saved := l.save()
	if !l.stringUntil(false) {
		l.restore(saved)
		l.oneLine++
		l.stringUntil(true)
		l.oneLine--
	}
}

// stringUntil scans a string, ending it at its first line break when oneLine is set. It returns
// false, having emitted nothing, when a recovering lexer reaches the end of the source with the
// string still open and oneLine is not set.
func (l *lexer) stringUntil(oneLine bool) bool {
	pos := l.here()
	l.advance(1)
	var parts []token.Part
	var sb strings.Builder
	textPos := l.here()
	flush := func() {
		if sb.Len() > 0 {
			parts = append(parts, token.Part{Text: sb.String(), Pos: textPos, EndPos: l.here(), Off: l.offset(textPos), End: l.pos})
			sb.Reset()
		}
	}
	finish := func() {
		flush()
		switch {
		case len(parts) == 0:
			l.emit(token.Token{Kind: token.String, Pos: pos})
		case len(parts) == 1 && parts[0].Tokens == nil:
			l.emit(token.Token{Kind: token.String, Text: parts[0].Text, Pos: pos})
		default:
			l.emit(token.Token{Kind: token.Template, Parts: parts, Pos: pos})
		}
	}
	for {
		c := l.peek(0)
		switch {
		case l.atEnd(0) || oneLine && l.lineBreak(0):
			if l.recover && !oneLine && !l.unclosed {
				return false
			}
			if l.unclosed || l.soft(pos, "unterminated string") {
				l.unclosed = false
				finish()
				return true
			}
		case c == '"':
			flush()
			l.advance(1)
			finish()
			return true
		case c == '\\' && l.recover && (l.atEnd(1) || oneLine && (l.lineBreak(1) || l.peek(1) == '\r')):
			// the string is open: at the end of the source, or of its first line read again
			if !oneLine {
				return false
			}
			l.advance(1)
			l.record(pos, "unterminated string")
			finish()
			return true
		case c == '\\':
			sb.WriteString(l.escape())
		case c == '$' && l.peek(1) == '{':
			flush()
			exprPos := l.here()
			l.advance(2)
			toks := l.interpolationOf(exprPos, "unterminated ${ in string")
			parts = append(parts, token.Part{Tokens: toks, Pos: exprPos, EndPos: l.here(), Off: l.offset(exprPos), End: l.pos})
			textPos = l.here()
		case l.lineBreak(0):
			sb.WriteByte('\n')
			l.advance(1)
		case c == '\r':
			l.advance(1) // the \r of a \r\n
		default:
			sb.WriteByte(c)
			l.advance(1)
		}
	}
}

// raw scans a raw string at its opening backtick (section 2): the text up to the next backtick
// as written, with no escapes, each line break one \n. When recovering, a raw string with no
// closing backtick ends at the end of its first line, as a string does.
func (l *lexer) raw() {
	pos := l.here()
	oneLine := l.recover && !strings.Contains(l.src[l.pos+1:], "`")
	l.advance(1)
	var sb strings.Builder
	for {
		c := l.peek(0)
		switch {
		case l.atEnd(0) || oneLine && l.lineBreak(0):
			l.soft(pos, "unterminated raw string")
			l.emit(token.Token{Kind: token.String, Text: sb.String(), Pos: pos})
			return
		case c == '`':
			l.advance(1)
			l.emit(token.Token{Kind: token.String, Text: sb.String(), Pos: pos})
			return
		case l.lineBreak(0):
			sb.WriteByte('\n')
		case c == '\r':
			// the \r of a \r\n
		default:
			sb.WriteByte(c)
		}
		l.advance(1)
	}
}

// state is where a recovering lexer stands, saved so that it can read a construct again.
type state struct {
	pos, line, col, lines, errs, comments int
	unclosed                              bool
}

func (l *lexer) save() state {
	return state{l.pos, l.line, l.col, len(l.lines), len(l.errs), len(l.comment), l.unclosed}
}

func (l *lexer) restore(s state) {
	l.pos, l.line, l.col, l.unclosed = s.pos, s.line, s.col, s.unclosed
	l.lines, l.errs, l.comment = l.lines[:s.lines], l.errs[:s.errs], l.comment[:s.comments]
}

// interpolationOf lexes the tokens of an interpolation up to its matching brace, which it
// consumes, and fails with unterminated when there is none.
func (l *lexer) interpolationOf(pos token.Pos, unterminated string) []token.Token {
	l.nesting++
	if l.nesting > maxNesting {
		l.fail(pos, "nesting deeper than %d levels", maxNesting)
	}
	defer func() { l.nesting-- }()
	outer, brackets := l.toks, l.brackets
	// Line breaks end no statement inside an interpolation, as inside parentheses.
	l.toks, l.brackets = nil, []byte{'('}
	defer func() {
		// restored on the way out of a failure too, so that recovery goes on in the outer stream
		l.toks, l.brackets = outer, brackets
	}()
	depth := 0
	closed := false
	stop := func(t token.Token) bool {
		if t.Kind != token.Op {
			return false
		}
		switch t.Text {
		case "{":
			depth++
		case "}":
			if depth == 0 {
				closed = true
				return true
			}
			depth--
		}
		return false
	}
	for l.scan(stop) {
	}
	if !closed && l.soft(pos, "%s", unterminated) {
		l.unclosed = true
	}
	toks := l.toks
	if closed {
		toks = toks[:len(toks)-1] // drop the closing brace
	}
	return append(toks, token.Token{Kind: token.EOF, Pos: l.here()})
}
