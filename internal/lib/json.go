package lib

import (
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"ant-lang.org/internal/interp"
	"ant-lang.org/value"
)

// Json (stdlib.md): decode reads text at a type and encode writes a value as its type describes
// it; parse is decode at Json.Value, and stringify writes a value with no type named, records as
// objects without their tag.

// rawTag is the tag of Json.Raw, a named primitive over string whose value is JSON text.
var rawTag = value.NewPrimitiveTag("Json.Raw", value.KindString)

func init() {
	register("Json", func() value.Value {
		return namespace("Json",
			constant("Value", value.NewTag("Json.Value", value.AliasTag, nil)),
			constant("Raw", &value.Constructor{Tag: rawTag}),
			fn("Json.parse", "text", func(g *interp.Goroutine, who string, a []value.Value) value.Value {
				return jsonResult(parseJSON(stringArg(g, who, a[0])))
			}),
			fn("Json.decode", "text, t, rejectUnknown?", func(g *interp.Goroutine, who string, a []value.Value) value.Value {
				text := stringArg(g, who, a[0])
				f := formOf(g, who, typeArg(g, who, a[1]))
				reject := given(a[2]) && boolArg(g, who, a[2])
				return jsonResult(decodeJSON(g, text, f, reject))
			}),
			fn("Json.encode", "t, value, indent?", func(g *interp.Goroutine, who string, a []value.Value) value.Value {
				f := formOf(g, who, typeArg(g, who, a[0]))
				return writeJSON(g, who, f, a[1], indentArg(g, who, a[2]))
			}),
			fn("Json.stringify", "value, indent?", func(g *interp.Goroutine, who string, a []value.Value) value.Value {
				return writeJSON(g, who, nil, a[0], indentArg(g, who, a[1]))
			}),
		)
	})
}

func jsonResult(v value.Value, err error) value.Value {
	if err != nil {
		return value.Err(value.ErrorValue(err.Error()))
	}
	return value.Ok(v)
}

// indentArg takes an indent, which must be spaces and tabs, or "" when omitted.
func indentArg(g *interp.Goroutine, who string, v value.Value) string {
	if !given(v) {
		return ""
	}
	indent := stringArg(g, who, v)
	if strings.Trim(indent, " \t") != "" {
		g.Panic("%s: the indent must be spaces and tabs, got %q", who, indent)
	}
	return indent
}

// writeJSON writes v at the form f, or from the value alone when f is nil, and panics with who
// and the reason when it has no JSON form.
func writeJSON(g *interp.Goroutine, who string, f *form, v value.Value, indent string) string {
	e := &encoder{indent: indent, stack: value.Ancestors{}}
	if msg := e.write(f, v); msg != "" {
		g.Panic("%s: %s", who, msg)
	}
	return e.sb.String()
}

// encoder writes JSON, on one line when indent is empty and otherwise with each member on a line
// of its own, indented by indent once per level; depth is the number of arrays and objects open.
type encoder struct {
	sb     strings.Builder
	indent string
	stack  value.Ancestors
	depth  int
	num    [24]byte // where an integer is formatted, so that writing one allocates nothing
}

// write writes v at f, nil for the value alone. It returns why v has no JSON form, a cycle, a part
// with none, or a value that does not belong to f, or "" when it has one.
func (e *encoder) write(f *form, v value.Value) string {
	switch v.(type) {
	case *value.Record, *value.Array, *value.Set, *value.Map:
		if value.Deep(e.depth + 1) {
			var msg string
			value.OnFreshStack(func() { msg = e.body(f, v) })
			return msg
		}
	}
	return e.body(f, v)
}

// belongs reports whether v belongs to f, a form other than a union, by its kind and tag; ant run
// trusts the rest, as Reflect.valueOf does.
func belongs(f *form, v value.Value) bool {
	switch f.op {
	case formNull:
		return v == value.Null
	case formBool:
		_, ok := v.(bool)
		return ok
	case formInt, formFloat:
		return value.KindOf(v) == f.kind
	case formString:
		_, ok := v.(string)
		return ok
	case formPrim, formRaw:
		t, ok := v.(*value.Tagged)
		return ok && t.Tag == f.tag
	case formArray:
		_, ok := v.(*value.Array)
		return ok
	case formSet:
		_, ok := v.(*value.Set)
		return ok
	case formMap:
		_, ok := v.(*value.Map)
		return ok
	case formRecord:
		r, ok := v.(*value.Record)
		return ok && r.Tag == f.tag
	case formTime:
		t, ok := v.(value.Time)
		return ok && t.TimeType() == f.tag.Name
	case formRegex:
		_, ok := v.(*value.Regex)
		return ok
	}
	return false
}

// member is the member of the union f that v belongs to, and whether it is written with its name.
func (f *form) member(v value.Value) (*form, bool) {
	if r, ok := v.(*value.Record); ok && f.byTag != nil {
		if m := f.byTag[r.Tag]; m != nil {
			return m, true
		}
	}
	for _, m := range f.members {
		if m != nil && belongs(m, v) {
			return m, false
		}
	}
	return nil, false
}

// open writes the bracket that opens an array or object.
func (e *encoder) open(c byte) {
	e.sb.WriteByte(c)
	e.depth++
}

// close writes the bracket that closes an array or object of n members.
func (e *encoder) close(c byte, n int) {
	closing(&e.sb, n, e.indent, e.depth)
	e.depth--
	e.sb.WriteByte(c)
}

func (e *encoder) body(f *form, v value.Value) string {
	sb := &e.sb
	if f != nil {
		if f.op == formUnion {
			m, named := f.member(v)
			if m == nil {
				return value.Describe(v) + " does not belong to " + f.name
			}
			if named {
				name := m.tag.Name
				if len(m.fields) == 0 {
					writeJSONString(sb, name)
					return ""
				}
				e.open('{')
				member(sb, 0, e.indent, e.depth)
				writeJSONString(sb, name)
				colon(sb, e.indent)
				if msg := e.write(m, v); msg != "" {
					return msg
				}
				e.close('}', 1)
				return ""
			}
			f = m
		}
		// Outside a union, ant run trusts that v belongs to t, as Reflect.valueOf does (stdlib.md,
		// Json, Writing): a value of an unchecked program that does not is written from the value
		// alone, as Json.stringify writes it.
		if !belongs(f, v) {
			f = nil
		}
	}
	switch x := v.(type) {
	case int64:
		sb.Write(strconv.AppendInt(e.num[:0], x, 10))
	case int8:
		sb.Write(strconv.AppendInt(e.num[:0], int64(x), 10))
	case int16:
		sb.Write(strconv.AppendInt(e.num[:0], int64(x), 10))
	case int32:
		sb.Write(strconv.AppendInt(e.num[:0], int64(x), 10))
	case uint8:
		sb.Write(strconv.AppendUint(e.num[:0], uint64(x), 10))
	case uint16:
		sb.Write(strconv.AppendUint(e.num[:0], uint64(x), 10))
	case uint32:
		sb.Write(strconv.AppendUint(e.num[:0], uint64(x), 10))
	case uint64:
		sb.Write(strconv.AppendUint(e.num[:0], x, 10))
	case float64:
		return writeFloat(sb, x, 64)
	case float32:
		return writeFloat(sb, float64(x), 32)
	case string:
		writeJSONString(sb, x)
	case bool:
		sb.WriteString(strconv.FormatBool(x))
	case *value.Tagged:
		if x.Tag == rawTag {
			return e.raw(x.Payload.(string))
		}
		var base *form
		if f != nil {
			base = f.elem
		}
		return e.write(base, x.Payload)
	case *value.Record:
		if !e.stack.Enter(x) {
			return "cyclic value"
		}
		defer e.stack.Leave(x)
		e.open('{')
		for i, name := range x.Tag.Fields {
			member(sb, i, e.indent, e.depth)
			writeJSONString(sb, name)
			colon(sb, e.indent)
			var ff *form
			if f != nil {
				ff = f.fields[i]
			}
			if msg := e.write(ff, x.Get(i)); msg != "" {
				return msg
			}
		}
		e.close('}', len(x.Tag.Fields))
	case *value.Array, *value.Set:
		if !e.stack.Enter(x) {
			return "cyclic value"
		}
		defer e.stack.Leave(x)
		var xs []value.Value
		if a, ok := x.(*value.Array); ok {
			xs = a.Values()
		} else {
			xs = x.(*value.Set).Values()
		}
		var elem *form
		if f != nil {
			elem = f.elem
		}
		e.open('[')
		for i, el := range xs {
			member(sb, i, e.indent, e.depth)
			if msg := e.write(elem, el); msg != "" {
				return msg
			}
		}
		e.close(']', len(xs))
	case *value.Map:
		if !e.stack.Enter(x) {
			return "cyclic value"
		}
		defer e.stack.Leave(x)
		var elem *form
		if f != nil {
			elem = f.elem
		}
		e.open('{')
		names := make(map[string]value.Value, x.Len())
		entries := x.Entries()
		for i, en := range entries {
			member(sb, i, e.indent, e.depth)
			name, msg := keyName(en.Key)
			if msg != "" {
				return msg
			}
			if first, ok := names[name]; ok {
				return "map keys " + renderKey(first) + " and " + renderKey(en.Key) + " both give the property name " + strconv.Quote(name)
			}
			names[name] = en.Key
			writeJSONString(sb, name)
			colon(sb, e.indent)
			if msg := e.write(elem, en.Value); msg != "" {
				return msg
			}
		}
		e.close('}', len(entries))
	case value.Time:
		writeJSONString(sb, x.String())
	case *value.Regex:
		writeJSONString(sb, x.String())
	default:
		if v == value.Null {
			sb.WriteString("null")
			break
		}
		return noJSON(v)
	}
	return ""
}

// raw writes the text of a Json.Raw as its tokens, as spelled, with the white space between them
// following the indent; it returns why the text is not one JSON value.
func (e *encoder) raw(text string) string {
	if err := checkJSON(text); err != nil {
		return "Json.Raw is not JSON: " + err.Error()
	}
	sb := &e.sb
	n := []int{} // the members written so far in each array and object open in the text
	for i := 0; i < len(text); {
		switch c := text[i]; c {
		case ' ', '\t', '\n', '\r':
			i++
		case '{', '[':
			e.open(c)
			n = append(n, 0)
			i++
			if j := skipSpace(text, i); text[j] == '}' || text[j] == ']' {
				// an empty array or object stays [] or {}
				n = n[:len(n)-1]
				e.close(text[j], 0)
				i = j + 1
				continue
			}
			member(sb, 0, e.indent, e.depth)
		case '}', ']':
			e.close(c, 1)
			n = n[:len(n)-1]
			i++
		case ',':
			n[len(n)-1]++
			member(sb, n[len(n)-1], e.indent, e.depth)
			i++
		case ':':
			colon(sb, e.indent)
			i++
		case '"':
			j := i + 1
			for text[j] != '"' {
				if text[j] == '\\' {
					j++
				}
				j++
			}
			sb.WriteString(text[i : j+1])
			i = j + 1
		default: // a number or a literal
			j := i
			for j < len(text) && !strings.ContainsRune(" \t\n\r,:]}", rune(text[j])) {
				j++
			}
			sb.WriteString(text[i:j])
			i = j
		}
	}
	return ""
}

func skipSpace(s string, i int) int {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r') {
		i++
	}
	return i
}

// member starts the i-th member of an array or object at depth levels down: a comma after the
// first, and with an indent, a new line indented depth times.
func member(sb *strings.Builder, i int, indent string, depth int) {
	if i > 0 {
		sb.WriteByte(',')
	}
	if indent != "" {
		sb.WriteByte('\n')
		sb.WriteString(strings.Repeat(indent, depth))
	}
}

// closing puts the bracket that ends an array or object of n members, its members depth levels
// down, on a line of its own when there is an indent; an empty one stays [] or {}.
func closing(sb *strings.Builder, n int, indent string, depth int) {
	if indent != "" && n > 0 {
		sb.WriteByte('\n')
		sb.WriteString(strings.Repeat(indent, depth-1))
	}
}

// colon follows a property name: ":", or ": " when there is an indent.
func colon(sb *strings.Builder, indent string) {
	sb.WriteByte(':')
	if indent != "" {
		sb.WriteByte(' ')
	}
}

// bytesNoJSON is why Json.stringify panics on Bytes: JSON has no form for them (stdlib.md, Json).
const bytesNoJSON = "Bytes has no JSON form; write Encoding.toBase64 of it"

// noJSON is why Json.stringify panics on v, a value that is none of the ones JSON can carry: Bytes,
// a function, void, a type, or a reference such as a channel, a Random or a File.Handle.
func noJSON(v value.Value) string {
	switch x := v.(type) {
	case *value.Bytes:
		return bytesNoJSON
	case *value.Html:
		return "Html has no JSON form; write String.from of it"
	case value.Callable, *value.Constructor:
		return "a function has no JSON form"
	case *value.Tag, value.TypeValue:
		return "a type has no JSON form"
	case value.Declaration:
		return "a declaration has no JSON form"
	case *value.Reflected:
		return "a reflected value has no JSON form; take the value out with Reflect.to"
	case value.Sync:
		return x.SyncName() + " has no JSON form"
	}
	return value.Render(v) + " has no JSON form"
}

// keyName is the property name of a map key, a string or a named primitive over one without its
// tag, or why the key has none (stdlib.md, Json).
func keyName(k value.Value) (string, string) {
	payload := k
	if t, ok := k.(*value.Tagged); ok {
		payload = t.Payload
	}
	if s, ok := payload.(string); ok {
		return s, ""
	}
	return "", "a map key must be a string, got " + describeKey(k)
}

// describeKey names the type of a map key with no JSON form, without rendering it, since a key can
// be a container of any depth.
func describeKey(k value.Value) string {
	if x, ok := k.(value.Sync); ok {
		return x.SyncName()
	}
	if d := value.Describe(k); d != "invalid" {
		return d
	}
	return value.Render(k) // a Random, a File.Handle or a Net.Listener renders as its type's name
}

// renderKey renders a map key as String.from renders it inside a container, a string quoted.
func renderKey(k value.Value) string {
	if s, ok := k.(string); ok {
		return strconv.Quote(s)
	}
	return value.Render(k)
}

// writeFloat writes f as JSON, or returns why it has no JSON form: NaN and the infinities, which
// JSON cannot carry, as Go's encoding/json refuses them.
func writeFloat(sb *strings.Builder, f float64, bits int) string {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return value.FormatFloat(f, bits) + " has no JSON form"
	}
	sb.WriteString(value.FormatFloat(f, bits))
	return ""
}

// writeJSONString writes s as a JSON string: a quote and a backslash escaped, a control character
// as \n or its kind or else as \u00XX, U+2028 and U+2029 as \u escapes, since JavaScript once
// read them as line breaks, and every other code point as it is, a byte that is not UTF-8 as
// U+FFFD. A run of code points written as they are is copied at once.
func writeJSONString(sb *strings.Builder, s string) {
	const hex = "0123456789abcdef"
	sb.WriteByte('"')
	start := 0
	for i := 0; i < len(s); {
		c := s[i]
		if c >= ' ' && c != '"' && c != '\\' && c < utf8.RuneSelf {
			i++
			continue
		}
		size := 1
		if c >= utf8.RuneSelf {
			var r rune
			r, size = utf8.DecodeRuneInString(s[i:])
			if r != utf8.RuneError && r != '\u2028' && r != '\u2029' {
				i += size
				continue
			}
		}
		sb.WriteString(s[start:i])
		switch c {
		case '"', '\\':
			sb.WriteByte('\\')
			sb.WriteByte(c)
		case '\b':
			sb.WriteString(`\b`)
		case '\f':
			sb.WriteString(`\f`)
		case '\n':
			sb.WriteString(`\n`)
		case '\r':
			sb.WriteString(`\r`)
		case '\t':
			sb.WriteString(`\t`)
		default:
			switch {
			case c < ' ':
				sb.WriteString(`\u00`)
				sb.WriteByte(hex[c>>4])
				sb.WriteByte(hex[c&0xF])
			case size == 3 && s[i+2] >= 0xA8 && s[i] == 0xE2: // U+2028 or U+2029, E2 80 A8 or A9
				sb.WriteString(`\u202`)
				sb.WriteByte(hex[s[i+2]-0xA0])
			default: // a byte that is not UTF-8, or the encoding of U+FFFD itself
				sb.WriteRune(utf8.RuneError)
			}
		}
		i += size
		start = i
	}
	sb.WriteString(s[start:])
	sb.WriteByte('"')
}
