package sqlite

import (
	"fmt"
	"math"

	"github.com/ncruces/go-sqlite3"

	"ant-lang.org/internal/temporal"
	"ant-lang.org/value"
)

// noForm is a parameter whose value has no SQLite form: the caller panics with it, outside the
// library's calls.
type noForm struct{ msg string }

func (e *noForm) Error() string { return e.msg }

// given reports whether params gives a value: anything but the empty array, the default.
func given(params value.Value) bool {
	a, ok := params.(*value.Array)
	return !ok || a.Len() > 0
}

// bind gives the parameters of s their values from params: an array by number, a map or a
// record by name. A missing value or one too many in an array is an error of the call.
func bind(s *sqlite3.Stmt, params value.Value) error {
	n := s.BindCount()
	switch p := params.(type) {
	case *value.Array:
		if p.Len() != n {
			return fmt.Errorf("the statement has %s, and the array has %d", plural(n, "parameter"), p.Len())
		}
		for i := 0; i < n; i++ {
			v, _ := p.Get(i)
			if err := bindValue(s, i+1, v, func() string { return fmt.Sprintf("the value at %d", i) }); err != nil {
				return err
			}
		}
		return nil
	case *value.Map:
		return bindNamed(s, n, "a map", func(name string) (value.Value, bool) { return p.Get(name) }, func(name string) string {
			return fmt.Sprintf("the value of %q", name)
		})
	case *value.Record:
		return bindNamed(s, n, "a record", p.Field, func(name string) string {
			return fmt.Sprintf("the field %s of %s", name, p.Tag.Name)
		})
	}
	return &noForm{fmt.Sprintf("the parameters are %s, not an array, a map, or a record", value.Describe(params))}
}

func bindNamed(s *sqlite3.Stmt, n int, what string, get func(string) (value.Value, bool), where func(string) string) error {
	for i := 1; i <= n; i++ {
		name := s.BindName(i)
		if name == "" || name[0] == '?' {
			return fmt.Errorf("the parameter ?%d has no name, and %s gives values by name", i, what)
		}
		v, ok := get(name[1:])
		if !ok {
			return fmt.Errorf("no value for the parameter %s", name)
		}
		if err := bindValue(s, i, v, func() string { return where(name[1:]) }); err != nil {
			return err
		}
	}
	return nil
}

// bindValue binds one value by the table of forms: a named primitive as its base, a time value
// as its string.
func bindValue(s *sqlite3.Stmt, i int, v value.Value, where func() string) error {
	switch x := v.(type) {
	case *value.Tagged:
		return bindValue(s, i, x.Payload, where)
	case bool:
		return s.BindBool(i, x)
	case int64:
		return s.BindInt64(i, x)
	case int8:
		return s.BindInt64(i, int64(x))
	case int16:
		return s.BindInt64(i, int64(x))
	case int32:
		return s.BindInt64(i, int64(x))
	case uint8:
		return s.BindInt64(i, int64(x))
	case uint16:
		return s.BindInt64(i, int64(x))
	case uint32:
		return s.BindInt64(i, int64(x))
	case uint64:
		if x > math.MaxInt64 {
			return fmt.Errorf("%s is %d, above the largest INTEGER, 2^63 − 1", where(), x)
		}
		return s.BindInt64(i, int64(x))
	case float64:
		if math.IsNaN(x) {
			return s.BindNull(i)
		}
		return s.BindFloat(i, x)
	case float32:
		if math.IsNaN(float64(x)) {
			return s.BindNull(i)
		}
		return s.BindFloat(i, float64(x))
	case string:
		return s.BindText(i, x)
	case *value.Bytes:
		return s.BindBlob(i, x.View())
	case temporal.Instant:
		return s.BindText(i, instantText(x))
	case value.Time:
		return s.BindText(i, x.String())
	}
	if v == value.Null {
		return s.BindNull(i)
	}
	return &noForm{fmt.Sprintf("%s is %s, which has no SQLite form", where(), value.Describe(v))}
}

// instantText is an instant as SQLite writes a time, in UTC with no offset, with the digits of a
// second's fraction up to the last that is not 0, so that the text sorts as the time and a whole
// second is the text of datetime(): 2026-12-09 10:00:00.5, 2026-12-09 10:00:00. A
// year outside 0 to 9999, which SQLite's date functions do not read, keeps the instant's own form.
func instantText(i temporal.Instant) string {
	t := i.GoTime()
	if t.Year() < 0 || t.Year() > 9999 {
		return i.String()
	}
	return t.Format("2006-01-02 15:04:05.999999999")
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}
