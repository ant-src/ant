package lib

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"ant-lang.org/internal/interp"
	"ant-lang.org/value"
)

// The reader of Json.decode and Json.parse (stdlib.md, Json): one pass over the text by
// recursive descent, directed by a form, which stops at the first fault in the order of the text,
// whether the text is malformed there or does not fit the type. A nil form reads a value that no
// slot takes, checking that it is JSON.

// decoder reads one JSON text (RFC 8259).
type decoder struct {
	g             *interp.Goroutine // runs the defaults of the records it builds; nil for Json.Value
	src           string
	pos           int
	depth         int
	rejectUnknown bool
	path          []pathPart // where the value being read is
}

// pathPart is one step of a path: a member name, or an array index when name is unset.
type pathPart struct {
	name  string
	index int
	isKey bool
}

// jsonError is why a text is not JSON or does not fit the type, as the Err says it.
type jsonError struct{ msg string }

func (e *jsonError) Error() string { return e.msg }

// errEndOfJSON is the error of a text that ends before its value does.
var errEndOfJSON = &jsonError{"unexpected end of JSON input"}

// decodeJSON reads src, one JSON value and white space around it, at the form f.
func decodeJSON(g *interp.Goroutine, src string, f *form, rejectUnknown bool) (value.Value, error) {
	d := &decoder{g: g, src: src, rejectUnknown: rejectUnknown}
	v, err := d.value(f)
	if err != nil {
		return nil, err
	}
	d.space()
	if d.pos < len(d.src) {
		return nil, &jsonError{"unexpected text after the JSON value"}
	}
	return v, nil
}

// parseJSON reads src as a Json.Value, as Json.parse does.
func parseJSON(src string) (value.Value, error) { return decodeJSON(nil, src, valueForm, false) }

// checkJSON reports why src is not one JSON value with white space around it, or nil.
func checkJSON(src string) error {
	_, err := decodeJSON(nil, src, nil, false)
	return err
}

// fail is the error for what stands at the current position, which is not what was wanted.
func (d *decoder) fail(wanted string) error {
	if d.pos >= len(d.src) {
		return errEndOfJSON
	}
	r, _ := utf8.DecodeRuneInString(d.src[d.pos:])
	found := fmt.Sprintf("%q", r)
	if r < ' ' || r == utf8.RuneError {
		found = fmt.Sprintf("U+%04X", r)
	}
	return &jsonError{fmt.Sprintf("expected %s, found %s at %s", wanted, found, d.at(d.pos))}
}

// misfit is the error for a value at pos that does not fit the type: its path, then what.
func (d *decoder) misfit(pos int, what string) error {
	return &jsonError{fmt.Sprintf("%s: %s at %s", d.pathString(), what, d.at(pos))}
}

// at names the line and column of the byte at pos, as an error message ends.
func (d *decoder) at(pos int) string {
	line := 1 + strings.Count(d.src[:pos], "\n")
	col := 1 + utf8.RuneCountInString(d.src[strings.LastIndexByte(d.src[:pos], '\n')+1:pos])
	return fmt.Sprintf("line %d, column %d", line, col)
}

// pathString renders the path of the value being read: $, a name that is an identifier after a
// dot, any other name in brackets as a JSON string, and an index in brackets.
func (d *decoder) pathString() string {
	var sb strings.Builder
	sb.WriteByte('$')
	for _, p := range d.path {
		switch {
		case !p.isKey:
			fmt.Fprintf(&sb, "[%d]", p.index)
		case isIdentifier(p.name):
			sb.WriteByte('.')
			sb.WriteString(p.name)
		default:
			sb.WriteByte('[')
			writeJSONString(&sb, p.name)
			sb.WriteByte(']')
		}
	}
	return sb.String()
}

// isIdentifier reports whether s is an Ant identifier: an ASCII letter or _, then ASCII letters,
// digits, or _ (section 2, Identifiers and keywords).
func isIdentifier(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c == '_' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || i > 0 && '0' <= c && c <= '9') {
			return false
		}
	}
	return s != ""
}

func (d *decoder) space() {
	for d.pos < len(d.src) {
		switch d.src[d.pos] {
		case ' ', '\t', '\n', '\r':
			d.pos++
		default:
			return
		}
	}
}

// next skips white space and reports the byte that follows, or 0 at the end.
func (d *decoder) next() byte {
	d.space()
	if d.pos < len(d.src) {
		return d.src[d.pos]
	}
	return 0
}

// kindAt is the kind of JSON value the byte c starts, or false.
func kindAt(c byte) (jsonKind, bool) {
	switch {
	case c == '{':
		return jsonObject, true
	case c == '[':
		return jsonArray, true
	case c == '"':
		return jsonString, true
	case c == '-' || '0' <= c && c <= '9':
		return jsonNumber, true
	case c == 't', c == 'f':
		return jsonBool, true
	case c == 'n':
		return jsonNull, true
	}
	return 0, false
}

// value reads one value at f.
func (d *decoder) value(f *form) (value.Value, error) {
	k, ok := kindAt(d.next())
	if !ok {
		return nil, d.fail("a value")
	}
	if f == nil {
		return nil, d.skip(k)
	}
	switch f.op {
	case formRaw:
		start := d.pos
		if err := d.skip(k); err != nil {
			return nil, err
		}
		return &value.Tagged{Tag: f.tag, Payload: strings.Clone(d.src[start:d.pos])}, nil
	case formUnion:
		if f.named != nil && (k == jsonObject || k == jsonString) {
			return d.namedMember(f, k)
		}
		m := f.members[k]
		if m == nil {
			return nil, d.mismatch(f, k)
		}
		f = m
	}
	if f.op == formPrim {
		if f.elem.jsonKind() != k {
			return nil, d.mismatch(f, k)
		}
		v, err := d.value(f.elem)
		if err != nil {
			return nil, err
		}
		return &value.Tagged{Tag: f.tag, Payload: v}, nil
	}
	if f.jsonKind() != k {
		return nil, d.mismatch(f, k)
	}
	switch k {
	case jsonNull:
		return value.Null, d.literal("null")
	case jsonBool:
		if d.src[d.pos] == 't' {
			return true, d.literal("true")
		}
		return false, d.literal("false")
	case jsonNumber:
		return d.number(f)
	case jsonString:
		start := d.pos
		s, err := d.keep()
		if err != nil {
			return nil, err
		}
		switch f.op {
		case formTime:
			v, err := f.parse(s)
			if err != nil {
				return nil, d.misfit(start, "want "+f.name+", got "+d.src[start:d.pos])
			}
			return v, nil
		case formRegex:
			v, err := regexFromRendering(s)
			if err != nil {
				return nil, d.misfit(start, "want "+f.name+", got "+d.src[start:d.pos])
			}
			return v, nil
		}
		return s, nil
	case jsonArray:
		return d.array(f)
	}
	if f.op == formRecord {
		return d.record(f, d.pos)
	}
	return d.object(f)
}

// mismatch is the error for a value of kind k where f reads none: a scalar shown as its text,
// read first, so that a malformed one is reported as malformed.
func (d *decoder) mismatch(f *form, k jsonKind) error {
	start := d.pos
	var got string
	switch k {
	case jsonArray:
		got = "an array"
	case jsonObject:
		got = "an object"
	default:
		if err := d.skip(k); err != nil {
			return err
		}
		got = d.src[start:d.pos]
	}
	return d.misfit(start, "want "+f.name+", got "+got)
}

func (d *decoder) literal(word string) error {
	for i := 0; i < len(word); i, d.pos = i+1, d.pos+1 {
		if d.pos == len(d.src) || d.src[d.pos] != word[i] {
			return d.fail(fmt.Sprintf("%q", word))
		}
	}
	return nil
}

// open steps past the [ or { at the current position, within the nesting limit.
func (d *decoder) open() error {
	if d.depth == maxJSONDepth {
		return &jsonError{fmt.Sprintf("arrays and objects nested deeper than %d levels", maxJSONDepth)}
	}
	d.depth++
	d.pos++
	return nil
}

// array reads an array at f, an array or set form.
func (d *decoder) array(f *form) (value.Value, error) {
	if err := d.open(); err != nil {
		return nil, err
	}
	defer func() { d.depth-- }()
	var elems []value.Value
	var set *value.Set
	if f.op == formSet {
		set = value.NewSet()
	}
	done := func() value.Value {
		if set != nil {
			return set
		}
		return value.NewArray(elems)
	}
	if d.next() == ']' {
		d.pos++
		return done(), nil
	}
	d.path = append(d.path, pathPart{})
	defer func() { d.path = d.path[:len(d.path)-1] }()
	for i := 0; ; i++ {
		d.path[len(d.path)-1].index = i
		v, err := d.value(f.elem)
		if err != nil {
			return nil, err
		}
		if set != nil {
			set.Add(v)
		} else {
			elems = append(elems, v)
		}
		switch d.next() {
		case ',':
			d.pos++
		case ']':
			d.pos++
			return done(), nil
		default:
			return nil, d.fail("',' or ']' after an array element")
		}
	}
}

// name reads a member's name and the colon after it, from the quote; it returns the name and
// where it starts.
func (d *decoder) name() (string, int, error) {
	if d.next() != '"' {
		return "", 0, d.fail("a string key")
	}
	start := d.pos
	key, err := d.string()
	return key, start, err
}

func (d *decoder) colon() error {
	if d.next() != ':' {
		return d.fail("':' after an object key")
	}
	d.pos++
	return nil
}

// endMember reads what follows a member: a comma, true, or the closing brace, false.
func (d *decoder) endMember() (more bool, err error) {
	switch d.next() {
	case ',':
		d.pos++
		return true, nil
	case '}':
		d.pos++
		return false, nil
	}
	return false, d.fail("',' or '}' after an object member")
}

// duplicate is the error of a name an object repeats: readers that disagree on which of its
// values counts can be told different things by one text, as Go's encoding/json/v2 has it.
func (d *decoder) duplicate(name string, at int) error {
	return &jsonError{fmt.Sprintf("duplicate name %q at %s", name, d.at(at))}
}

// object reads an object into a map at f.
func (d *decoder) object(f *form) (value.Value, error) {
	if err := d.open(); err != nil {
		return nil, err
	}
	defer func() { d.depth-- }()
	m := value.NewMap()
	if d.next() == '}' {
		d.pos++
		return m, nil
	}
	d.path = append(d.path, pathPart{isKey: true})
	defer func() { d.path = d.path[:len(d.path)-1] }()
	for {
		name, at, err := d.name()
		if err != nil {
			return nil, err
		}
		if d.pos-at == len(name)+2 {
			name = strings.Clone(name) // a key goes into the result, as keep has it
		}
		var key value.Value = name
		if f.tag != nil {
			key = &value.Tagged{Tag: f.tag, Payload: name}
		}
		if m.Has(key) {
			return nil, d.duplicate(name, at)
		}
		if err := d.colon(); err != nil {
			return nil, err
		}
		d.path[len(d.path)-1].name = name
		v, err := d.value(f.elem)
		if err != nil {
			return nil, err
		}
		m.Set(key, v)
		if more, err := d.endMember(); err != nil || !more {
			return m, err
		}
	}
}

// record reads an object into a record at f, as a literal with its members is built; start is
// where the object starts, for a missing field.
func (d *decoder) record(f *form, start int) (value.Value, error) {
	if err := d.open(); err != nil {
		return nil, err
	}
	defer func() { d.depth-- }()
	vals := make([]value.Value, len(f.fields))
	var skipped map[string]bool
	if d.next() == '}' {
		d.pos++
		return d.build(f, vals, start)
	}
	d.path = append(d.path, pathPart{isKey: true})
	for {
		name, at, err := d.name()
		if err != nil {
			return nil, err
		}
		i, known := f.tag.FieldIndex(name)
		if known && vals[i] != nil || !known && skipped[name] {
			return nil, d.duplicate(name, at)
		}
		d.path[len(d.path)-1].name = name
		if !known && d.rejectUnknown {
			return nil, d.misfit(at, "unknown field of "+f.name)
		}
		if err := d.colon(); err != nil {
			return nil, err
		}
		if known {
			if vals[i], err = d.value(f.fields[i]); err != nil {
				return nil, err
			}
		} else {
			if skipped == nil {
				skipped = map[string]bool{}
			}
			skipped[name] = true
			if _, err := d.value(nil); err != nil {
				return nil, err
			}
		}
		more, err := d.endMember()
		if err != nil {
			return nil, err
		}
		if !more {
			break
		}
	}
	d.path = d.path[:len(d.path)-1]
	return d.build(f, vals, start)
}

// build makes the record of f from vals, a field left out nil: a field with no default left out
// is Err, the first in declaration order, before any default runs; then the defaults run.
func (d *decoder) build(f *form, vals []value.Value, start int) (value.Value, error) {
	missing := false
	for i, v := range vals {
		if v == nil {
			if f.required[i] {
				return nil, d.misfit(start, "missing field "+f.tag.Fields[i])
			}
			missing = true
		}
	}
	if missing {
		d.g.FillDefaults(f.tag, vals)
	}
	return value.NewRecord(f.tag, vals), nil
}

// namedMember reads a member of a union of two or more records: its name alone, as a string, or
// an object of one member whose name is the record's and whose value is the record.
func (d *decoder) namedMember(f *form, k jsonKind) (value.Value, error) {
	start := d.pos
	if k == jsonString {
		name, err := d.string()
		if err != nil {
			return nil, err
		}
		m := f.named[name]
		if m == nil {
			return nil, d.misfit(start, fmt.Sprintf("%s has no member named %s", f.name, d.src[start:d.pos]))
		}
		return d.build(m, make([]value.Value, len(m.fields)), start)
	}
	if err := d.open(); err != nil {
		return nil, err
	}
	defer func() { d.depth-- }()
	if d.next() == '}' {
		return nil, d.misfit(start, "want "+f.name+", got an empty object")
	}
	name, at, err := d.name()
	if err != nil {
		return nil, err
	}
	m := f.named[name]
	if m == nil {
		return nil, d.misfit(at, fmt.Sprintf("%s has no member named %s", f.name, d.src[at:d.pos]))
	}
	if err := d.colon(); err != nil {
		return nil, err
	}
	d.path = append(d.path, pathPart{name: name, isKey: true})
	v, err := d.value(m)
	d.path = d.path[:len(d.path)-1]
	if err != nil {
		return nil, err
	}
	switch d.next() {
	case '}':
		d.pos++
		return v, nil
	case ',':
		return nil, d.misfit(start, "want "+f.name+", got an object of more than one member")
	}
	return nil, d.fail("',' or '}' after an object member")
}

// skip reads a value of kind k that no slot takes, checking that it is JSON: a number for its
// form only.
func (d *decoder) skip(k jsonKind) error {
	switch k {
	case jsonNull:
		return d.literal("null")
	case jsonBool:
		if d.src[d.pos] == 't' {
			return d.literal("true")
		}
		return d.literal("false")
	case jsonNumber:
		_, err := d.numberText()
		return err
	case jsonString:
		_, err := d.string()
		return err
	case jsonArray:
		if err := d.open(); err != nil {
			return err
		}
		defer func() { d.depth-- }()
		if d.next() == ']' {
			d.pos++
			return nil
		}
		for {
			if _, err := d.value(nil); err != nil {
				return err
			}
			switch d.next() {
			case ',':
				d.pos++
			case ']':
				d.pos++
				return nil
			default:
				return d.fail("',' or ']' after an array element")
			}
		}
	}
	if err := d.open(); err != nil {
		return err
	}
	defer func() { d.depth-- }()
	if d.next() == '}' {
		d.pos++
		return nil
	}
	var names map[string]bool
	for {
		name, at, err := d.name()
		if err != nil {
			return err
		}
		if names[name] {
			return d.duplicate(name, at)
		}
		if names == nil {
			names = map[string]bool{}
		}
		names[name] = true
		if err := d.colon(); err != nil {
			return err
		}
		if _, err := d.value(nil); err != nil {
			return err
		}
		if more, err := d.endMember(); err != nil || !more {
			return err
		}
	}
}

// numberText reads -?(0|[1-9][0-9]*)(.[0-9]+)?([eE][+-]?[0-9]+)? and returns its text.
func (d *decoder) numberText() (string, error) {
	start := d.pos
	if d.src[d.pos] == '-' {
		d.pos++
	}
	if d.pos < len(d.src) && d.src[d.pos] == '0' {
		d.pos++
	} else if err := d.digits(); err != nil {
		return "", err
	}
	if d.pos < len(d.src) && d.src[d.pos] == '.' {
		d.pos++
		if err := d.digits(); err != nil {
			return "", err
		}
	}
	if d.pos < len(d.src) && (d.src[d.pos] == 'e' || d.src[d.pos] == 'E') {
		d.pos++
		if d.pos < len(d.src) && (d.src[d.pos] == '+' || d.src[d.pos] == '-') {
			d.pos++
		}
		if err := d.digits(); err != nil {
			return "", err
		}
	}
	return d.src[start:d.pos], nil
}

// number reads a number at f, a float or integer form (stdlib.md, Json, Numbers): a float
// rounded once from the text, an integer from its digits alone.
func (d *decoder) number(f *form) (value.Value, error) {
	start := d.pos
	text, err := d.numberText()
	if err != nil {
		return nil, err
	}
	refuse := func() (value.Value, error) { return nil, d.misfit(start, "want "+f.name+", got "+text) }
	if f.op == formFloat {
		bits := 64
		if f.kind == value.KindFloat32 {
			bits = 32
		}
		x, err := strconv.ParseFloat(text, bits)
		if err != nil && math.IsInf(x, 0) {
			return refuse()
		}
		if bits == 32 {
			return float32(x), nil
		}
		return x, nil
	}
	if strings.ContainsAny(text, ".eE") {
		return refuse()
	}
	bits := f.kind.Bits()
	if !f.kind.IsSigned() {
		if text[0] == '-' {
			return refuse()
		}
		n, err := strconv.ParseUint(text, 10, bits)
		if err != nil {
			return refuse()
		}
		switch f.kind {
		case value.KindUint8:
			return uint8(n), nil
		case value.KindUint16:
			return uint16(n), nil
		case value.KindUint32:
			return uint32(n), nil
		}
		return n, nil
	}
	n, err := strconv.ParseInt(text, 10, bits)
	if err != nil {
		return refuse()
	}
	switch f.kind {
	case value.KindInt8:
		return int8(n), nil
	case value.KindInt16:
		return int16(n), nil
	case value.KindInt32:
		return int32(n), nil
	}
	return n, nil
}

// digits reads one or more decimal digits.
func (d *decoder) digits() error {
	start := d.pos
	for d.pos < len(d.src) && '0' <= d.src[d.pos] && d.src[d.pos] <= '9' {
		d.pos++
	}
	if d.pos == start {
		return d.fail("a digit")
	}
	return nil
}

// keep reads a string that goes into the result: copied when it shares the text's memory, so that
// a value kept from a large text does not keep the whole text.
func (d *decoder) keep() (string, error) {
	start := d.pos
	s, err := d.string()
	if err == nil && d.pos-start == len(s)+2 {
		s = strings.Clone(s) // no escape: a slice of the text
	}
	return s, err
}

// string reads a string from its opening quote. A \u escape of a surrogate pair is the code point
// the pair encodes, and a surrogate escape outside a pair, which encodes no text, is an error. A
// byte that is not UTF-8 is U+FFFD, as it is wherever a string is read.
func (d *decoder) string() (string, error) {
	d.pos++
	start := d.pos
	// The common string has no escape and is UTF-8: it is the text between the quotes, which shares
	// the text's memory; keep copies one that goes into the result.
	ascii := true
	for d.pos < len(d.src) {
		c := d.src[d.pos]
		if c == '"' {
			s := d.src[start:d.pos]
			if !ascii && !utf8.ValidString(s) {
				break
			}
			d.pos++
			return s, nil
		}
		if c < ' ' || c == '\\' {
			break
		}
		ascii = ascii && c < utf8.RuneSelf
		d.pos++
	}
	d.pos = start
	var sb strings.Builder
	for {
		if d.pos >= len(d.src) {
			return "", errEndOfJSON
		}
		c := d.src[d.pos]
		switch {
		case c == '"':
			d.pos++
			return sb.String(), nil
		case c < ' ':
			return "", d.fail("a character of a string")
		case c == '\\':
			if err := d.escape(&sb); err != nil {
				return "", err
			}
		case c < utf8.RuneSelf:
			sb.WriteByte(c)
			d.pos++
		default:
			r, size := utf8.DecodeRuneInString(d.src[d.pos:])
			sb.WriteRune(r)
			d.pos += size
		}
	}
}

// escape reads one escape sequence of a string, from its backslash.
func (d *decoder) escape(sb *strings.Builder) error {
	d.pos++
	if d.pos >= len(d.src) {
		return errEndOfJSON
	}
	c := d.src[d.pos]
	d.pos++
	switch c {
	case '"', '\\', '/':
		sb.WriteByte(c)
	case 'b':
		sb.WriteByte('\b')
	case 'f':
		sb.WriteByte('\f')
	case 'n':
		sb.WriteByte('\n')
	case 'r':
		sb.WriteByte('\r')
	case 't':
		sb.WriteByte('\t')
	case 'u':
		start := d.pos - 2
		r, err := d.hex4()
		if err != nil {
			return err
		}
		if utf16.IsSurrogate(r) {
			// A high half pairs with the low half that follows as another \u escape. A text that
			// ends where the low half could still come is cut short, not wrong.
			if rest := d.src[d.pos:]; r < 0xDC00 && strings.HasPrefix(rest, `\u`) {
				d.pos += 2
				r2, err := d.hex4()
				if err == errEndOfJSON {
					return err
				}
				if pair := utf16.DecodeRune(r, r2); err == nil && pair != utf8.RuneError {
					sb.WriteRune(pair)
					return nil
				}
			} else if r < 0xDC00 && len(rest) < 2 && strings.HasPrefix(`\u`, rest) {
				return errEndOfJSON
			}
			return &jsonError{fmt.Sprintf(`unpaired surrogate \u%04x at %s`, r, d.at(start))}
		}
		sb.WriteRune(r)
	default:
		d.pos--
		return d.fail(`an escape: one of \" \\ \/ \b \f \n \r \t \u`)
	}
	return nil
}

// hex4 reads the four hex digits of a \u escape.
func (d *decoder) hex4() (rune, error) {
	var r rune
	for i := 0; i < 4; i++ {
		if d.pos >= len(d.src) {
			return 0, errEndOfJSON
		}
		c := d.src[d.pos]
		switch {
		case '0' <= c && c <= '9':
			c -= '0'
		case 'a' <= c && c <= 'f':
			c -= 'a' - 10
		case 'A' <= c && c <= 'F':
			c -= 'A' - 10
		default:
			return 0, d.fail("a hex digit")
		}
		r = r<<4 | rune(c)
		d.pos++
	}
	return r, nil
}
