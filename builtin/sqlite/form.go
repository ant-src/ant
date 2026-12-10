package sqlite

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"

	"github.com/ncruces/go-sqlite3"

	"ant-lang.org/internal/interp"
	"ant-lang.org/internal/temporal"
	"ant-lang.org/internal/types"
	"ant-lang.org/value"
)

// A type's SQLite form (the proposal's Rows at a type): how a column is read at it, and how a
// row is. A form is worked out once per type and run, as the forms of Json are.

// class is one of SQLite's five storage classes, in the order of sqlite3.Datatype.
type class uint8

const (
	classInteger class = iota
	classReal
	classText
	classBlob
	classNull
	classes
)

var classNames = [classes]string{"INTEGER", "REAL", "TEXT", "BLOB", "NULL"}

func classOf(t sqlite3.Datatype) class {
	switch t {
	case sqlite3.INTEGER:
		return classInteger
	case sqlite3.FLOAT:
		return classReal
	case sqlite3.TEXT:
		return classText
	case sqlite3.BLOB:
		return classBlob
	}
	return classNull
}

type colOp uint8

const (
	colNull colOp = iota
	colBool
	colInt    // kind is the integer kind
	colFloat  // kind is float32 or float64
	colString //
	colBytes  //
	colPrim   // a named primitive: tag, and elem reads its base
	colTime   // tag, parse
	colUnion  // members
)

// column is how one column is read at a type.
type column struct {
	op      colOp
	name    string // the type as a message names it
	kind    value.Kind
	tag     *value.Tag
	elem    *column
	parse   func(string) (value.Value, error)
	members [classes]*column // colUnion: the member that reads each class, nil where none does
}

type rowOp uint8

const (
	rowRecord rowOp = iota // tag, fields in the tag's order
	rowMap                 // elem reads every column
	rowArray               // elem reads every column
	rowOne                 // elem reads the one column
)

// row is how a row is read at a type.
type row struct {
	op     rowOp
	name   string
	tag    *value.Tag
	fields []*column
	elem   *column
}

// fault is why a type has no SQLite form, as analyze panics with it.
type fault struct{ msg string }

func fail(at, msg string) {
	if at != "" {
		msg = at + ": " + msg
	}
	panic(fault{msg})
}

// formCache keeps the forms of one run, by type value and, for a type value made again, by
// type.
type formCache struct {
	mu     sync.Mutex
	byPtr  map[*types.TypeValue]formResult
	byHash map[uint64][]formEntry
}

type formResult struct {
	r     *row
	fault string
}

type formEntry struct {
	t    types.Type
	name string
	formResult
}

// rowOf is the form of the type t holds, or a panic of the program with who and why it has none.
func rowOf(g *interp.Goroutine, who string, v value.Value) *row {
	tv, ok := v.(*types.TypeValue)
	if !ok {
		g.Panic("%s needs a type value, got %s", who, value.Describe(v))
	}
	c := g.Instance().Keep("sqlite.forms", func() any {
		return &formCache{byPtr: map[*types.TypeValue]formResult{}, byHash: map[uint64][]formEntry{}}
	}).(*formCache)
	c.mu.Lock()
	r, ok := c.byPtr[tv]
	if !ok {
		r = c.lookup(tv.T)
		if len(c.byPtr) >= 4096 {
			clear(c.byPtr)
		}
		c.byPtr[tv] = r
	}
	c.mu.Unlock()
	if r.fault != "" {
		g.Panic("%s: %s", who, r.fault)
	}
	return r.r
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

func analyze(t types.Type) (r formResult) {
	defer func() {
		if x := recover(); x != nil {
			f, ok := x.(fault)
			if !ok {
				panic(x)
			}
			r = formResult{fault: f.msg}
		}
	}()
	return formResult{r: rowForm(t)}
}

// rowForm is the form of a row at t: a named record type by its fields, a map or an array by
// every column, any other type by its one column.
func rowForm(t types.Type) *row {
	name := types.String(t)
	switch x := types.Expand(t).(type) {
	case types.Named:
		if x.Decl.Kind == types.RecordDecl {
			tag := x.Decl.Tag
			if tag == nil {
				fail("", name+" has no SQLite form")
			}
			r := &row{op: rowRecord, name: name, tag: tag}
			fields := x.FieldsOf()
			r.fields = make([]*column, len(tag.Fields))
			for i, fname := range tag.Fields {
				for _, fd := range fields {
					if fd.Name == fname {
						r.fields[i] = columnForm(fd.Type, x.Decl.Name+"."+fname)
					}
				}
				if r.fields[i] == nil {
					fail("", name+" has no SQLite form")
				}
			}
			return r
		}
	case types.Map:
		if !isString(x.Key) {
			fail("", fmt.Sprintf("%s has no SQLite form: a column's name is a string, and %s is not", name, types.String(x.Key)))
		}
		return &row{op: rowMap, name: name, elem: columnForm(x.Val, "")}
	case types.Array:
		return &row{op: rowArray, name: name, elem: columnForm(x.Elem, "")}
	}
	return &row{op: rowOne, name: name, elem: columnForm(t, "")}
}

func isString(t types.Type) bool {
	p, ok := types.Expand(t).(types.Prim)
	return ok && p.Kind == value.KindString
}

// columnForm is the form of a column at t, reached through the field at ("User.tags"), "" at
// the top.
func columnForm(t types.Type, at string) *column {
	name := types.String(t)
	switch x := types.Expand(t).(type) {
	case types.Null:
		return &column{op: colNull, name: name}
	case types.Prim:
		return primColumn(x.Kind, name)
	case types.Union:
		return unionColumn(x, name, at)
	case types.Named:
		switch x.Decl.Kind {
		case types.PrimitiveDecl:
			if x.Decl.Tag != nil {
				return &column{op: colPrim, name: name, tag: x.Decl.Tag, elem: primColumn(x.Decl.Base, name)}
			}
		case types.KindOpaqueDecl:
			if x.Decl.Base == value.KindBytes {
				return &column{op: colBytes, name: name}
			}
		case types.TaggedOpaqueDecl:
			if x.Decl.Tag != nil {
				if parse := timeParsers[x.Decl.Tag.Name]; parse != nil {
					return &column{op: colTime, name: name, tag: x.Decl.Tag, parse: parse}
				}
			}
		}
	}
	fail(at, name+" has no SQLite form")
	return nil
}

func primColumn(k value.Kind, name string) *column {
	switch {
	case k.IsInteger():
		return &column{op: colInt, name: name, kind: k}
	case k.IsFloat():
		return &column{op: colFloat, name: name, kind: k}
	case k == value.KindBool:
		return &column{op: colBool, name: name}
	}
	return &column{op: colString, name: name}
}

// class is the storage class a column form other than a union reads.
func (c *column) class() class {
	switch c.op {
	case colNull:
		return classNull
	case colBool, colInt:
		return classInteger
	case colFloat:
		return classReal
	case colString, colTime:
		return classText
	case colBytes:
		return classBlob
	case colPrim:
		return c.elem.class()
	}
	panic("unreachable")
}

// unionColumn reads each storage class by the one member that reads it. A float member reads
// INTEGER too where no member is an integer type or bool.
func unionColumn(u types.Union, name, at string) *column {
	where := at
	if where == "" {
		where = name
	}
	f := &column{op: colUnion, name: name}
	var owner [classes]types.Type
	var floats []*column
	for _, m := range u.Members {
		if n, ok := types.Expand(m).(types.Named); ok && n.Decl.Kind == types.RecordDecl {
			fail(where, fmt.Sprintf("%s is a record, which reads a whole row and is no member of a union", types.String(m)))
		}
		c := columnForm(m, at)
		if c.op == colUnion {
			// A union inside a union is flattened by the checker; one that is not is read whole.
			for k, mm := range c.members {
				if mm != nil {
					if owner[k] != nil {
						fail(where, fmt.Sprintf("%s and %s are both read from %s", types.String(owner[k]), types.String(m), classNames[k]))
					}
					owner[k], f.members[k] = m, mm
				}
			}
			continue
		}
		k := c.class()
		if owner[k] != nil {
			fail(where, fmt.Sprintf("%s and %s are both read from %s", types.String(owner[k]), types.String(m), classNames[k]))
		}
		owner[k], f.members[k] = m, c
		if c.op == colFloat || (c.op == colPrim && c.elem.op == colFloat) {
			floats = append(floats, c)
		}
	}
	if f.members[classInteger] == nil && len(floats) == 1 {
		f.members[classInteger] = floats[0]
	}
	return f
}

// timeParsers reads each time type from its string, as its parse function does.
var timeParsers = map[string]func(string) (value.Value, error){
	"Time.Instant":       readInstant,
	"Time.ZonedDateTime": timeParser(func(s string) (temporal.ZonedDateTime, error) { return temporal.ParseZoned(s, temporal.Compatible) }),
	"Time.PlainDate":     timeParser(temporal.ParsePlainDate),
	"Time.PlainTime":     timeParser(temporal.ParsePlainTime),
	"Time.PlainDateTime": timeParser(temporal.ParsePlainDateTime),
	"Time.Duration":      timeParser(temporal.ParseDuration),
	"Time.Zone":          timeParser(temporal.LoadZone),
}

// readInstant reads an instant in its own form, 2026-12-09T10:00:00Z, or in SQLite's, a date and
// a time with no offset, which SQLite's date functions take as UTC: 2026-12-09 10:00:00, as
// current_timestamp writes, and the form an instant is written in.
func readInstant(s string) (value.Value, error) {
	i, err := temporal.ParseInstant(s)
	if err == nil {
		return i, nil
	}
	if _, perr := temporal.ParsePlainDateTime(s); perr != nil {
		return nil, err
	}
	i, err = temporal.ParseInstant(strings.Replace(s, " ", "T", 1) + "Z")
	if err != nil {
		return nil, err
	}
	return i, nil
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

// misfit is a column that its form does not read: the message names the place.
type misfit struct{ msg string }

func (m *misfit) Error() string { return m.msg }

// read reads column i of the statement's current row at c. It makes no call into the program,
// so a panic of the library inside it is the library's.
func (c *column) read(s *sqlite3.Stmt, i int) (value.Value, string) {
	k := classOf(s.ColumnType(i))
	f := c
	if c.op == colUnion {
		f = c.members[k]
		if f == nil {
			return nil, got(s, i, k)
		}
	}
	return f.readAs(s, i, k)
}

func (c *column) readAs(s *sqlite3.Stmt, i int, k class) (value.Value, string) {
	switch c.op {
	case colNull:
		if k == classNull {
			return value.Null, ""
		}
	case colBool:
		if k == classInteger {
			switch s.ColumnInt64(i) {
			case 0:
				return false, ""
			case 1:
				return true, ""
			}
		}
	case colInt:
		if k == classInteger {
			if v, ok := fitInt(s.ColumnInt64(i), c.kind); ok {
				return v, ""
			}
		}
	case colFloat:
		var f float64
		switch k {
		case classReal:
			f = s.ColumnFloat(i)
		case classInteger:
			f = float64(s.ColumnInt64(i))
		default:
			return nil, got(s, i, k)
		}
		if c.kind == value.KindFloat32 {
			if f32 := float32(f); !math.IsInf(float64(f32), 0) || math.IsInf(f, 0) {
				return f32, ""
			}
			return nil, got(s, i, k)
		}
		return f, ""
	case colString:
		if k == classText {
			return s.ColumnText(i), ""
		}
	case colBytes:
		if k == classBlob {
			return value.NewBytes(s.ColumnBlob(i, nil)), ""
		}
	case colPrim:
		v, bad := c.elem.readAs(s, i, k)
		if bad != "" {
			return nil, bad
		}
		return &value.Tagged{Tag: c.tag, Payload: v}, ""
	case colTime:
		if k == classText {
			if v, err := c.parse(s.ColumnText(i)); err == nil {
				return v, ""
			}
		}
	}
	return nil, got(s, i, k)
}

// got names what column i holds, for a message.
func got(s *sqlite3.Stmt, i int, k class) string {
	switch k {
	case classInteger:
		return "INTEGER " + strconv.FormatInt(s.ColumnInt64(i), 10)
	case classReal:
		return "REAL " + strconv.FormatFloat(s.ColumnFloat(i), 'g', -1, 64)
	case classText:
		t := []rune(s.ColumnText(i))
		if len(t) > 40 {
			return "TEXT " + strconv.Quote(string(t[:40])) + "..."
		}
		return "TEXT " + strconv.Quote(string(t))
	case classBlob:
		return fmt.Sprintf("BLOB of %d bytes", len(s.ColumnRawBlob(i)))
	}
	return "NULL"
}

// fitInt converts an INTEGER to an integer kind, false when it is out of the kind's range.
func fitInt(n int64, k value.Kind) (value.Value, bool) {
	switch k {
	case value.KindInt64:
		return n, true
	case value.KindInt8:
		return int8(n), n >= math.MinInt8 && n <= math.MaxInt8
	case value.KindInt16:
		return int16(n), n >= math.MinInt16 && n <= math.MaxInt16
	case value.KindInt32:
		return int32(n), n >= math.MinInt32 && n <= math.MaxInt32
	case value.KindUint8:
		return uint8(n), n >= 0 && n <= math.MaxUint8
	case value.KindUint16:
		return uint16(n), n >= 0 && n <= math.MaxUint16
	case value.KindUint32:
		return uint32(n), n >= 0 && n <= math.MaxUint32
	case value.KindUint64:
		return uint64(n), n >= 0
	}
	return nil, false
}

// layout is how the columns of a statement fill a row of a form: for a record, the column of
// each field, -1 for none; for a map, the names of the columns.
type layout struct {
	cols     []int
	names    []string
	prepared int // how often SQLite had prepared the statement when the columns were matched
}

// layoutOf matches the columns of a prepared statement to the form, before any row is read. A
// record's field reads the column of its name, or, with none, the one column whose name in
// snake_case is the field's in lowerCamel: created_at for createdAt. Every field needs one.
func (r *row) layoutOf(s *sqlite3.Stmt) (layout, error) {
	n := s.ColumnCount()
	switch r.op {
	case rowRecord:
		names := make([]string, n)
		for j := range names {
			names[j] = s.ColumnName(j)
		}
		cols := make([]int, len(r.tag.Fields))
		for i, f := range r.tag.Fields {
			cols[i] = -1
			for j, name := range names {
				if name == f {
					if cols[i] >= 0 {
						return layout{}, fmt.Errorf("two columns are named %s", name)
					}
					cols[i] = j
				}
			}
			if cols[i] >= 0 {
				continue
			}
			for j, name := range names {
				if name != f && lowerCamel(name) == f {
					if cols[i] >= 0 {
						return layout{}, fmt.Errorf("two columns are read by the field %s of %s: %s and %s", f, r.name, names[cols[i]], name)
					}
					cols[i] = j
				}
			}
			if cols[i] < 0 {
				return layout{}, fmt.Errorf("no column for the field %s of %s", f, r.name)
			}
		}
		return layout{cols: cols}, nil
	case rowMap:
		names := make([]string, n)
		seen := make(map[string]bool, n)
		for j := range names {
			names[j] = s.ColumnName(j)
			if seen[names[j]] {
				return layout{}, fmt.Errorf("two columns are named %s", names[j])
			}
			seen[names[j]] = true
		}
		return layout{names: names}, nil
	case rowOne:
		if n != 1 {
			return layout{}, fmt.Errorf("want one column for %s, got %d", r.name, n)
		}
	}
	return layout{}, nil
}

// lowerCamel is a snake_case name in lowerCamel: each underscore after the first character that
// comes before a lower-case ASCII letter is dropped, and the letter is upper-cased.
func lowerCamel(name string) string {
	if !strings.Contains(name, "_") {
		return name
	}
	b := []byte(name)
	out := make([]byte, 0, len(b))
	for k := 0; k < len(b); k++ {
		if b[k] == '_' && k > 0 && k+1 < len(b) && b[k+1] >= 'a' && b[k+1] <= 'z' {
			out = append(out, b[k+1]-'a'+'A')
			k++
			continue
		}
		out = append(out, b[k])
	}
	return string(out)
}

// read reads the statement's current row, the nth, at the form. It makes no call into the
// program, so a panic inside it is the library's.
func (r *row) read(s *sqlite3.Stmt, l layout, nth int) (value.Value, error) {
	at := func(j int, c *column) (value.Value, error) {
		v, bad := c.read(s, j)
		if bad != "" {
			return nil, &misfit{fmt.Sprintf("row %d, column %s: want %s, got %s", nth, s.ColumnName(j), c.name, bad)}
		}
		return v, nil
	}
	switch r.op {
	case rowRecord:
		vals := make([]value.Value, len(r.fields))
		for i, j := range l.cols {
			v, err := at(j, r.fields[i])
			if err != nil {
				return nil, err
			}
			vals[i] = v
		}
		return value.NewRecord(r.tag, vals), nil
	case rowMap:
		m := value.NewMap()
		for j, name := range l.names {
			v, err := at(j, r.elem)
			if err != nil {
				return nil, err
			}
			m.Set(name, v)
		}
		return m, nil
	case rowArray:
		n := s.ColumnCount()
		vals := make([]value.Value, n)
		for j := range vals {
			v, err := at(j, r.elem)
			if err != nil {
				return nil, err
			}
			vals[j] = v
		}
		return value.NewArray(vals), nil
	}
	return at(0, r.elem)
}
