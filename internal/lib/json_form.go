package lib

import (
	"fmt"
	"strings"
	"sync"

	"ant-lang.org/ast"
	"ant-lang.org/internal/interp"
	"ant-lang.org/internal/temporal"
	"ant-lang.org/internal/types"
	"ant-lang.org/value"
)

// A type's JSON form (stdlib.md, Json, JSON forms): what Json.decode reads at it and Json.encode
// writes. A form is worked out once per type, from the checker's types.Type, and kept by the run;
// a recursive type is a graph of forms.

// jsonKind is one of the six kinds of JSON value.
type jsonKind uint8

const (
	jsonNull jsonKind = iota
	jsonBool
	jsonNumber
	jsonString
	jsonArray
	jsonObject
	jsonKinds
)

// kindWord names a kind of JSON value for the message of a union that reads it twice.
var kindWord = [jsonKinds]string{"null", "a JSON boolean", "a JSON number", "a JSON string", "a JSON array", "a JSON object"}

type formOp uint8

const (
	formNull formOp = iota
	formBool
	formInt    // kind is the integer kind
	formFloat  // kind is float32 or float64
	formString //
	formPrim   // a named primitive: tag, and elem reads its base
	formArray  // elem
	formSet    // elem
	formMap    // tag is the named primitive the keys are, nil for string; elem reads the values
	formRecord // tag, fields in the tag's order, required
	formTime   // tag, parse
	formRegex  //
	formRaw    // tag is Json.Raw's
	formUnion  // members, and named for a union of two or more records
)

// form is how one type is read and written.
type form struct {
	op       formOp
	name     string // the type as String.from renders it, for "want"
	kind     value.Kind
	tag      *value.Tag
	elem     *form
	fields   []*form // formRecord: the form of each field, in the tag's order
	required []bool  // formRecord: whether each field has no default
	// formTime: reads the string, as the type's parse function does
	parse func(string) (value.Value, error)
	// formUnion: the member that reads each kind, nil where none does; for a union of two or more
	// records, named holds them by name and they read objects and strings, byTag by tag.
	members [jsonKinds]*form
	named   map[string]*form
	byTag   map[*value.Tag]*form
}

// jsonKind is the one kind of JSON value a form other than a union or a raw value reads.
func (f *form) jsonKind() jsonKind {
	switch f.op {
	case formNull:
		return jsonNull
	case formBool:
		return jsonBool
	case formInt, formFloat:
		return jsonNumber
	case formString, formTime, formRegex:
		return jsonString
	case formPrim:
		return f.elem.jsonKind()
	case formArray, formSet:
		return jsonArray
	}
	return jsonObject // formMap, formRecord
}

// jsonFault is why a type has no JSON form, as analyze panics with it.
type jsonFault struct{ msg string }

// formCache keeps the forms of one run: by type value, and by type for a type value made again,
// as Reflect.arrayOf makes one per call. A type with no JSON form is kept with its fault, so a call
// at it panics every time.
type formCache struct {
	mu     sync.Mutex
	byPtr  map[*types.TypeValue]formResult
	byHash map[uint64][]formEntry
}

type formResult struct {
	f     *form
	fault string
}

type formEntry struct {
	t    types.Type
	name string
	formResult
}

// formOf returns the form of the type t holds, or panics with who and why it has none.
func formOf(g *interp.Goroutine, who string, tv *types.TypeValue) *form {
	c := g.Instance().Keep("Json.forms", func() any {
		return &formCache{byPtr: map[*types.TypeValue]formResult{}, byHash: map[uint64][]formEntry{}}
	}).(*formCache)
	c.mu.Lock()
	r, ok := c.byPtr[tv]
	if !ok {
		r = c.lookup(tv.T)
		// A type value from a type expression is one per expression, but a builder such as
		// Reflect.arrayOf makes one per call, so the table by pointer is only a shortcut and is
		// started over when it grows.
		if len(c.byPtr) >= 4096 {
			clear(c.byPtr)
		}
		c.byPtr[tv] = r
	}
	c.mu.Unlock()
	if r.fault != "" {
		g.Panic("%s: %s", who, r.fault)
	}
	return r.f
}

func (c *formCache) lookup(t types.Type) formResult {
	h, name := types.Hash(t), types.String(t)
	for _, e := range c.byHash[h] {
		if e.name == name && types.Equal(e.t, t) {
			return e.formResult
		}
	}
	r := analyze(t)
	c.byHash[h] = append(c.byHash[h], formEntry{t: t, name: name, formResult: r})
	return r
}

// analyze works out t's form, or the fault that leaves it with none.
func analyze(t types.Type) (r formResult) {
	defer func() {
		if x := recover(); x != nil {
			f, ok := x.(jsonFault)
			if !ok {
				panic(x)
			}
			r = formResult{fault: f.msg}
		}
	}()
	an := &analysis{}
	return formResult{f: an.of(t, "")}
}

// analysis works out the forms of one type. memo holds the named types under way, so that a
// recursive type is a cycle of forms.
type analysis struct {
	memo []memoEntry
}

type memoEntry struct {
	t types.Named
	f *form
}

// fail ends the analysis: at is the field that reaches the fault, "" at the top.
func fail(at, msg string) {
	if at != "" {
		msg = at + ": " + msg
	}
	panic(jsonFault{msg})
}

func (an *analysis) remembered(n types.Named) *form {
	for _, e := range an.memo {
		if e.t.Decl == n.Decl && len(e.t.Args) == len(n.Args) {
			same := true
			for i := range n.Args {
				same = same && types.Equal(e.t.Args[i], n.Args[i])
			}
			if same {
				return e.f
			}
		}
	}
	return nil
}

// of is the form of t, reached through the field at ("Config.servers"), "" at the top.
func (an *analysis) of(t types.Type, at string) *form {
	name := types.String(t)
	if n, ok := t.(types.Named); ok {
		if f := an.remembered(n); f != nil {
			return f
		}
		switch n.Decl.Kind {
		case types.AliasDecl:
			f := &form{}
			an.memo = append(an.memo, memoEntry{n, f})
			*f = *an.of(types.Expand(n), at)
			f.name = name
			return f
		case types.RecordDecl:
			return an.record(n, name, at)
		}
	}
	switch x := t.(type) {
	case types.Null:
		return &form{op: formNull, name: name}
	case types.Prim:
		return primForm(x.Kind, name)
	case types.Array:
		return &form{op: formArray, name: name, elem: an.of(x.Elem, at)}
	case types.Set:
		return &form{op: formSet, name: name, elem: an.of(x.Elem, at)}
	case types.Map:
		f := &form{op: formMap, name: name}
		switch k := types.Expand(x.Key).(type) {
		case types.Prim:
			if k.Kind == value.KindString {
				break
			}
			fail(at, fmt.Sprintf("%s has no JSON form: a JSON name is a string, and %s is not", name, types.String(x.Key)))
		case types.Named:
			if k.Decl.Kind == types.PrimitiveDecl && k.Decl.Base == value.KindString && k.Decl.Tag != nil {
				f.tag = k.Decl.Tag
				break
			}
			fail(at, fmt.Sprintf("%s has no JSON form: a JSON name is a string, and %s is not", name, types.String(x.Key)))
		default:
			fail(at, fmt.Sprintf("%s has no JSON form: a JSON name is a string, and %s is not", name, types.String(x.Key)))
		}
		f.elem = an.of(x.Val, at)
		return f
	case types.Union:
		return an.union(x, name, at)
	case types.Record:
		fail(at, name+" has no JSON form: an anonymous record type has none")
	case types.Named:
		switch x.Decl.Kind {
		case types.PrimitiveDecl:
			if x.Decl.Tag == nil {
				break
			}
			if x.Decl.Tag == rawTag {
				return &form{op: formRaw, name: name, tag: rawTag}
			}
			return &form{op: formPrim, name: name, tag: x.Decl.Tag, elem: primForm(x.Decl.Base, name)}
		case types.TaggedOpaqueDecl:
			if x.Decl.Tag == nil {
				break
			}
			if x.Decl.Tag.Kind == value.RegexTag {
				return &form{op: formRegex, name: name, tag: x.Decl.Tag}
			}
			if parse := timeParsers[x.Decl.Tag.Name]; parse != nil {
				return &form{op: formTime, name: name, tag: x.Decl.Tag, parse: parse}
			}
		}
	}
	fail(at, name+" has no JSON form")
	return nil
}

func primForm(k value.Kind, name string) *form {
	switch {
	case k.IsInteger():
		return &form{op: formInt, name: name, kind: k}
	case k.IsFloat():
		return &form{op: formFloat, name: name, kind: k}
	case k == value.KindBool:
		return &form{op: formBool, name: name}
	}
	return &form{op: formString, name: name}
}

// record is the form of a named record type, kept before its fields are worked out so that a
// field may reach the type again.
func (an *analysis) record(n types.Named, name, at string) *form {
	tag := n.Decl.Tag
	if tag == nil {
		fail(at, name+" has no JSON form")
	}
	f := &form{op: formRecord, name: name, tag: tag}
	an.memo = append(an.memo, memoEntry{n, f})
	fields := n.FieldsOf()
	f.fields = make([]*form, len(tag.Fields))
	f.required = make([]bool, len(tag.Fields))
	for i, fname := range tag.Fields {
		f.required[i] = !interp.HasDefault(tag, i)
		for _, fd := range fields {
			if fd.Name == fname {
				f.fields[i] = an.of(fd.Type, n.Decl.Name+"."+fname)
			}
		}
		if f.fields[i] == nil {
			fail(at, name+" has no JSON form")
		}
	}
	return f
}

// union is the form of a union (stdlib.md, Json, Unions): each member reads one kind, and two
// or more records read objects and strings by their names.
func (an *analysis) union(u types.Union, name, at string) *form {
	where := at
	if where == "" {
		where = name
	}
	f := &form{op: formUnion, name: name}
	members := make([]*form, len(u.Members))
	written := make([]types.Type, len(u.Members))
	records := 0
	for i, m := range u.Members {
		written[i] = m
		members[i] = an.of(types.Expand(m), at)
		if members[i].op == formRecord {
			records++
		}
	}
	for i, m := range members {
		if m.op == formRaw && len(members) > 1 {
			other := written[(i+1)%len(written)]
			if i > 0 {
				other = written[0]
			}
			fail(where, fmt.Sprintf("Json.Raw reads every kind of JSON value, %s included", types.String(other)))
		}
	}
	var decls map[string]*types.Decl
	var owner [jsonKinds]types.Type
	claim := func(k jsonKind, m *form, t types.Type) {
		if owner[k] != nil {
			fail(where, fmt.Sprintf("%s and %s are both read from %s", types.String(owner[k]), types.String(t), kindWord[k]))
		}
		owner[k] = t
		f.members[k] = m
	}
	for i, m := range members {
		if m.op != formRecord || records < 2 {
			continue
		}
		if f.named == nil {
			f.named = map[string]*form{}
			f.byTag = map[*value.Tag]*form{}
			decls = map[string]*types.Decl{}
			claim(jsonObject, nil, written[i])
			claim(jsonString, nil, written[i])
		}
		d := types.Expand(written[i]).(types.Named).Decl
		if old, ok := decls[d.Name]; ok {
			fail(where, fmt.Sprintf("two members are named %s, declared at %s and %s", d.Name, declaredAt(old), declaredAt(d)))
		}
		decls[d.Name] = d
		f.named[d.Name] = m
		f.byTag[m.tag] = m
	}
	for i, m := range members {
		if m.op == formRecord && records >= 2 {
			continue
		}
		claim(m.jsonKind(), m, written[i])
	}
	return f
}

// declaredAt is where a declaration is, as file:line.
func declaredAt(d *types.Decl) string {
	line := 0
	if p, ok := d.Pos.(ast.Pos); ok {
		line = p.Line
	}
	path := d.Path
	if path == "" {
		path = "the prelude"
	}
	return fmt.Sprintf("%s:%d", path, line)
}

// timeParsers reads each time type from its string, as its parse function does.
var timeParsers = map[string]func(string) (value.Value, error){
	"Time.Instant":       timeParser(temporal.ParseInstant),
	"Time.ZonedDateTime": timeParser(func(s string) (temporal.ZonedDateTime, error) { return temporal.ParseZoned(s, temporal.Compatible) }),
	"Time.PlainDate":     timeParser(temporal.ParsePlainDate),
	"Time.PlainTime":     timeParser(temporal.ParsePlainTime),
	"Time.PlainDateTime": timeParser(temporal.ParsePlainDateTime),
	"Time.Duration":      timeParser(temporal.ParseDuration),
	"Time.Zone":          timeParser(temporal.LoadZone),
}

func timeParser[T value.Time](parse func(string) (T, error)) func(string) (value.Value, error) {
	return func(s string) (value.Value, error) {
		v, err := parse(s)
		if err != nil {
			return nil, err
		}
		return v, nil
	}
}

// regexFromRendering reads a pattern back from its rendering, /source/flags.
func regexFromRendering(s string) (value.Value, error) {
	end := strings.LastIndexByte(s, '/')
	if len(s) < 2 || s[0] != '/' || end < 1 {
		return nil, fmt.Errorf("not a pattern")
	}
	return value.NewRegex(s[1:end], s[end+1:])
}

// valueForm is the form of Json.Value, which Json.parse reads at: one member for each kind.
var valueForm = func() *form {
	f := &form{op: formUnion, name: "Json.Value"}
	f.members = [jsonKinds]*form{
		{op: formNull, name: "null"},
		{op: formBool, name: "bool"},
		{op: formFloat, name: "float64", kind: value.KindFloat64},
		{op: formString, name: "string"},
		{op: formArray, name: "Array[Json.Value]", elem: f},
		{op: formMap, name: "Map[string, Json.Value]", elem: f},
	}
	return f
}()
