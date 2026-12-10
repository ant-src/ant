// Package sqlite is ant/sqlite, the built-in package of Ant for SQLite databases
// (proposals/sqlite.md): a connection as the opaque type Db, SQL with parameters, and rows read at
// a type, over github.com/ncruces/go-sqlite3, which is SQLite translated to Go. The ant command
// has it, and a host that embeds Ant gets it with
//
//	ant.Load(path, ant.WithPackage(sqlite.Package))
package sqlite

import (
	"container/list"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"runtime"
	"strings"
	"sync"
	"syscall"

	"github.com/ncruces/go-sqlite3"

	"ant-lang.org"
	"ant-lang.org/internal/interp"
	"ant-lang.org/internal/temporal"
	"ant-lang.org/value"
)

//go:embed sqlite.d.ant
var declarations string

// Package is ant/sqlite at version 1.
var Package = ant.Package{
	Path:       "ant/sqlite",
	Version:    1,
	Signatures: declarations,
	Funcs: map[string]ant.HostFunc{
		"Db.open":        fn("Db.open", open),
		"Db.close":       fn("Db.close", closeDb),
		"Db.exec":        fn("Db.exec", exec),
		"Db.query":       fn("Db.query", query),
		"Db.get":         fn("Db.get", get),
		"Db.rows":        fn("Db.rows", rows),
		"Db.transaction": fn("Db.transaction", transaction),
	},
}

// fn makes a function of the package. The package's functions run inside the interpreter, which
// is in the same Go module, and use its goroutine directly.
func fn(who string, body func(g *interp.Goroutine, who string, args []value.Value) value.Value) ant.HostFunc {
	return func(rt ant.Runtime, args []value.Value) (value.Value, error) {
		return body(rt.(*interp.Goroutine), who, args), nil
	}
}

// maxExprDepth is the deepest expression SQLite parses: below the depth at which the library
// panics, about 330 for (((1 + 1) + 1) ...).
const maxExprDepth = 250

// cacheSize is how many prepared statements a connection keeps, by their SQL.
const cacheSize = 64

// db is a connection: what a Db holds.
type db struct {
	// token is the connection's lock, a channel of one token so that a wait can end with a
	// context. owner and depth make it re-entrant for the goroutine that holds it.
	token chan struct{}
	mu    sync.Mutex
	owner *interp.Goroutine
	depth int

	// The rest belongs to the goroutine that holds the token.
	conn     *sqlite3.Conn
	readOnly bool
	closed   bool
	tx       int // transactions and savepoints open
	// txCtx is the context of the innermost transaction open, which a call inside it takes when
	// it gives none. Written by the holder, under mu.
	txCtx context.Context
	loops int // Db.rows loops running
	lru   *list.List
	cache map[string]*list.Element
}

func newDb(conn *sqlite3.Conn, readOnly bool) *db {
	d := &db{token: make(chan struct{}, 1), conn: conn, readOnly: readOnly, lru: list.New(), cache: map[string]*list.Element{}}
	d.token <- struct{}{}
	return d
}

type cached struct {
	sql  string
	stmt *sqlite3.Stmt
}

// acquire takes the connection for g, waiting while another goroutine holds it, until ctx ends.
func (d *db) acquire(g *interp.Goroutine, ctx context.Context) bool {
	d.mu.Lock()
	if d.owner == g {
		d.depth++
		d.mu.Unlock()
		return true
	}
	d.mu.Unlock()
	select {
	case <-d.token:
	default:
		select {
		case <-d.token:
			if g.Context().Err() != nil {
				// AfterWait panics, and nothing would release the token taken.
				d.token <- struct{}{}
			}
		case <-ctx.Done():
			g.AfterWait()
			return false
		}
		g.AfterWait()
	}
	d.mu.Lock()
	d.owner, d.depth = g, 1
	d.mu.Unlock()
	return true
}

func (d *db) release() {
	d.mu.Lock()
	d.depth--
	if d.depth > 0 {
		d.mu.Unlock()
		return
	}
	d.owner = nil
	d.mu.Unlock()
	d.token <- struct{}{}
}

// errClosed is the error of a call on a closed Db.
var errClosed = errors.New("database is closed")

// broken is a panic of the library, after which the connection is closed.
type broken struct{ msg string }

func (e *broken) Error() string { return e.msg }

// guard runs f, which calls the library and never the program, with ctx as the connection's
// interrupt. A panic of the library closes the connection, whose state is then not known, and
// is the error.
func (d *db) guard(ctx context.Context, f func() error) (err error) {
	if d.closed {
		return errClosed
	}
	old := d.conn.SetInterrupt(ctx)
	defer func() {
		if r := recover(); r != nil {
			d.abandon()
			err = &broken{fmt.Sprintf("the connection failed and is closed: %v", r)}
			return
		}
		d.conn.SetInterrupt(old)
	}()
	return f()
}

// abandon drops a connection whose library panicked, freeing what it can.
func (d *db) abandon() {
	conn := d.conn
	d.closed, d.conn = true, nil
	d.lru.Init()
	clear(d.cache)
	func() {
		defer func() { _ = recover() }()
		conn.Close()
	}()
}

// take returns a statement of sql from the cache, which it leaves, or nil.
func (d *db) take(sql string) *sqlite3.Stmt {
	e, ok := d.cache[sql]
	if !ok {
		return nil
	}
	delete(d.cache, sql)
	d.lru.Remove(e)
	return e.Value.(*cached).stmt
}

// keep returns a statement of one statement of SQL to the cache, or closes it when the cache
// has one of that SQL.
func (d *db) keep(sql string, s *sqlite3.Stmt) {
	if d.closed {
		return
	}
	s.Reset()
	s.ClearBindings()
	if _, ok := d.cache[sql]; ok {
		s.Close()
		return
	}
	d.cache[sql] = d.lru.PushFront(&cached{sql, s})
	if d.lru.Len() > cacheSize {
		e := d.lru.Back()
		c := e.Value.(*cached)
		d.lru.Remove(e)
		delete(d.cache, c.sql)
		c.stmt.Close()
	}
}

// close closes the cached statements and the connection.
func (d *db) close() error {
	for e := d.lru.Front(); e != nil; e = e.Next() {
		e.Value.(*cached).stmt.Close()
	}
	d.lru.Init()
	clear(d.cache)
	d.closed = true
	err := d.conn.Close()
	d.conn = nil
	return err
}

// prepareOne prepares sql, which holds one statement, from the cache when it has it.
func (d *db) prepareOne(who, sql string) (*sqlite3.Stmt, error) {
	if s := d.take(sql); s != nil {
		return s, nil
	}
	s, tail, err := d.conn.Prepare(sql)
	if err != nil {
		return nil, err
	}
	if s == nil {
		return nil, errors.New("the SQL has no statement")
	}
	if hasStatement(tail) {
		s.Close()
		return nil, fmt.Errorf("%s takes one statement, and the SQL has more", who)
	}
	return s, nil
}

// hasStatement reports whether the rest of some SQL holds more than space, comments, and
// semicolons. It reads the text alone: preparing the rest would fail on a statement that needs
// what the first creates.
func hasStatement(tail string) bool {
	for i := 0; i < len(tail); {
		switch c := tail[i]; {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == ';':
			i++
		case strings.HasPrefix(tail[i:], "--"):
			end := strings.IndexByte(tail[i:], '\n')
			if end < 0 {
				return false
			}
			i += end + 1
		case strings.HasPrefix(tail[i:], "/*"):
			end := strings.Index(tail[i+2:], "*/")
			if end < 0 {
				return false // SQLite reads an unclosed comment to the end
			}
			i += 2 + end + 2
		default:
			return true
		}
	}
	return false
}

// dbArg is the Db at args[0].
func dbArg(g *interp.Goroutine, who string, v value.Value) (*value.Opaque, *db) {
	o, ok := v.(*value.Opaque)
	if ok {
		if d, ok := o.Data.(*db); ok {
			return o, d
		}
	}
	g.Panic("%s needs a Db, got %s", who, value.Describe(v))
	return nil, nil
}

func stringArg(g *interp.Goroutine, who string, v value.Value) string {
	s, ok := v.(string)
	if !ok {
		g.Panic("%s needs a string, got %s", who, value.Describe(v))
	}
	return s
}

func boolArg(g *interp.Goroutine, who string, v value.Value) bool {
	b, ok := v.(bool)
	if !ok {
		g.Panic("%s needs a bool, got %s", who, value.Describe(v))
	}
	return b
}

// callCtx is the context a call on d takes: the one given, or the run's. Inside a transaction of
// the goroutine that holds d, the transaction's context holds too, and a context given narrows
// it. done releases what joining the two took.
func (d *db) callCtx(g *interp.Goroutine, who string, v value.Value) (ctx context.Context, done func()) {
	var own context.Context
	if v != value.Null && v != nil {
		c, ok := v.(*value.Context)
		if !ok {
			g.Panic("%s needs a Context, got %s", who, value.Describe(v))
		}
		own = c.Ctx
	}
	d.mu.Lock()
	var tx context.Context
	if d.owner == g {
		tx = d.txCtx
	}
	d.mu.Unlock()
	switch {
	case tx == nil && own == nil:
		return g.Context(), func() {}
	case tx == nil:
		return own, func() {}
	case own == nil:
		return tx, func() {}
	}
	joined, cancel := context.WithCancelCause(tx)
	stop := context.AfterFunc(own, func() { cancel(context.Cause(own)) })
	return joined, func() {
		stop()
		cancel(nil)
	}
}

// errByHand is a statement outside Db.transaction that left a transaction open.
var errByHand = errors.New("a transaction begun by hand is rolled back: begin one with Db.transaction")

// byHand rolls back a transaction that a statement outside Db.transaction began, with begin or
// savepoint: other goroutines' statements would run inside it, since the connection is held only
// for each call.
// It runs inside the call's guard, after the call's statements, whatever their error.
func (d *db) byHand(err error) error {
	if d.closed || d.tx > 0 || d.conn.GetAutocommit() {
		return err
	}
	old := d.conn.SetInterrupt(context.Background())
	d.conn.Exec("rollback")
	d.conn.SetInterrupt(old)
	return errByHand
}

// failed is the Err of a call that failed: the context's reason when it ended the call, a panic
// of the program for a parameter with no SQLite form, the library's message without its
// prefix otherwise.
func failed(g *interp.Goroutine, who string, ctx context.Context, err error) value.Value {
	var nf *noForm
	if errors.As(err, &nf) {
		g.Panic("%s: %s", who, nf.msg)
	}
	if ctx.Err() != nil {
		g.AfterWait()
		return gaveUp(ctx)
	}
	return value.Err(value.ErrorOf(trimmed{err}))
}

func gaveUp(ctx context.Context) value.Value {
	return value.Err(value.ErrorValue(value.ReasonOf(ctx)))
}

// trimmed is an error of the library without "sqlite3: " in front, as the program reads it.
type trimmed struct{ error }

func (t trimmed) Error() string { return strings.TrimPrefix(t.error.Error(), "sqlite3: ") }
func (t trimmed) Unwrap() error { return t.error }

// Is makes a duplicate key fs.ErrExist, so that value.ErrorOf gives it the kind Error.Exist.
func (t trimmed) Is(target error) bool {
	return target == fs.ErrExist &&
		(errors.Is(t.error, sqlite3.CONSTRAINT_UNIQUE) || errors.Is(t.error, sqlite3.CONSTRAINT_PRIMARYKEY))
}

func errValue(err error) value.Value { return value.Err(value.ErrorOf(err)) }

func open(g *interp.Goroutine, who string, a []value.Value) value.Value {
	path := stringArg(g, who, a[0])
	readOnly := boolArg(g, who, a[1])
	create := boolArg(g, who, a[2])
	span, ok := a[3].(temporal.Duration)
	if !ok {
		g.Panic("%s needs a Time.Duration, got %s", who, value.Describe(a[3]))
	}
	busy, exact := span.Exact()
	if !exact {
		g.Panic("%s needs a busyTimeout without years, months or weeks, which have no fixed length", who)
	}
	busy = max(busy, 0)
	if path == "" {
		return errValue(&fs.PathError{Op: "open", Path: path, Err: syscall.ENOENT})
	}
	name := path
	var flags sqlite3.OpenFlag
	switch {
	case readOnly:
		flags = sqlite3.OPEN_READONLY
	case create:
		flags = sqlite3.OPEN_READWRITE | sqlite3.OPEN_CREATE
	default:
		flags = sqlite3.OPEN_READWRITE
	}
	if path != ":memory:" {
		if strings.HasPrefix(path, "file:") {
			name = "./" + path // a file of that name, never a URI
		}
		if readOnly || !create {
			if _, err := os.Stat(path); err != nil {
				var pe *fs.PathError
				if errors.As(err, &pe) {
					err = pe.Err
				}
				return errValue(&fs.PathError{Op: "open", Path: path, Err: err})
			}
		}
	}
	var conn *sqlite3.Conn
	err := func() (err error) {
		defer func() {
			if r := recover(); r != nil {
				err = fmt.Errorf("the library failed: %v", r)
			}
		}()
		conn, err = sqlite3.OpenFlags(name, flags)
		if err == nil {
			err = conn.BusyTimeout(busy)
		}
		if err == nil {
			// The library's SQLite runs out of stack on an expression nested about 330 levels
			// deep and panics, which closes the connection. SQLite's own limit, 1000, is above
			// that; below it, such SQL is an error of the statement.
			conn.Limit(sqlite3.LIMIT_EXPR_DEPTH, maxExprDepth)
		}
		return err
	}()
	if err != nil {
		if conn != nil {
			conn.Close()
		}
		var pe *fs.PathError
		if errors.As(err, &pe) {
			// The system refused the file: say so as File.open does, by the path given.
			return errValue(&fs.PathError{Op: "open", Path: path, Err: pe.Err})
		}
		return value.Err(value.ErrorOf(trimmed{err}))
	}
	tag, ok := g.Tag("Db")
	if !ok {
		g.Panic("%s: the package has no type Db", who)
	}
	d := newDb(conn, readOnly)
	o := &value.Opaque{Tag: tag, Data: d}
	// A Db that the program drops is closed, as Go closes a dropped os.File: the library frees
	// a connection's memory only in Close.
	runtime.AddCleanup(o, (*db).dropped, d)
	return value.Ok(o)
}

// dropped closes the connection of a Db that no goroutine can reach, so none holds it.
func (d *db) dropped() {
	if d.closed {
		return
	}
	defer func() { _ = recover() }()
	d.close()
}

func closeDb(g *interp.Goroutine, who string, a []value.Value) value.Value {
	o, d := dbArg(g, who, a[0])
	defer runtime.KeepAlive(o)
	d.acquire(g, context.Background())
	defer d.release()
	if d.closed {
		return value.Ok(value.Void)
	}
	if d.tx > 0 || d.loops > 0 {
		return errValue(errors.New("Db.close inside a transaction or a Db.rows loop of the same Db"))
	}
	var err error
	func() {
		defer func() {
			if r := recover(); r != nil {
				d.closed, d.conn = true, nil
				err = fmt.Errorf("the connection failed and is closed: %v", r)
			}
		}()
		err = d.close()
	}()
	if err != nil {
		return value.Err(value.ErrorOf(trimmed{err}))
	}
	return value.Ok(value.Void)
}

func exec(g *interp.Goroutine, who string, a []value.Value) value.Value {
	o, d := dbArg(g, who, a[0])
	defer runtime.KeepAlive(o)
	sql := stringArg(g, who, a[1])
	params := a[2]
	ctx, done := d.callCtx(g, who, a[3])
	defer done()
	if !d.acquire(g, ctx) {
		return gaveUp(ctx)
	}
	defer d.release()
	var rows, lastId int64
	err := d.guard(ctx, func() error { return d.byHand(d.execute(sql, params, &rows, &lastId)) })
	if err != nil {
		return failed(g, who, ctx, err)
	}
	tag, _ := g.Tag("Changes")
	return value.Ok(value.NewRecord(tag, []value.Value{rows, lastId}))
}

// execute runs the statements of sql, counting the rows they change and the last rowid inserted.
func (d *db) execute(sql string, params value.Value, rows, lastId *int64) error {
	conn := d.conn
	saved := conn.LastInsertRowID()
	conn.SetLastInsertRowID(0)
	defer func() {
		if d.closed {
			return
		}
		*lastId = conn.LastInsertRowID()
		if *lastId == 0 {
			conn.SetLastInsertRowID(saved)
		}
	}()
	run := func(s *sqlite3.Stmt, p value.Value) error {
		if err := bind(s, p); err != nil {
			return err
		}
		before := conn.TotalChanges()
		if err := s.Exec(); err != nil {
			return err
		}
		if conn.TotalChanges() != before {
			*rows += conn.Changes()
		}
		return nil
	}
	if s := d.take(sql); s != nil {
		err := run(s, params)
		d.keep(sql, s)
		return err
	}
	rest := sql
	for first := true; ; first = false {
		s, tail, err := conn.Prepare(rest)
		if err != nil {
			return err
		}
		if s == nil {
			return nil // only space and comments are left
		}
		if first {
			if !hasStatement(tail) {
				err := run(s, params)
				d.keep(sql, s)
				return err
			}
			if given(params) {
				s.Close()
				return errors.New("Db.exec with parameters takes one statement, and the SQL has more")
			}
		}
		err = run(s, params)
		s.Close()
		if err != nil {
			return err
		}
		rest = tail
	}
}

// statement prepares sql with its parameters and matches its columns to the form.
// A statement from the cache may have the columns of an older schema, since SQLite prepares it
// again only as it steps, so columns that do not match are matched again on a fresh statement.
func (d *db) statement(who, sql string, params value.Value, form *row) (*sqlite3.Stmt, layout, error) {
	for again := false; ; again = true {
		s, err := d.prepareOne(who, sql)
		if err != nil {
			return nil, layout{}, err
		}
		if err := bind(s, params); err != nil {
			d.keep(sql, s)
			return nil, layout{}, err
		}
		l, err := form.layoutOf(s)
		if err != nil {
			if !again {
				s.Close()
				continue
			}
			d.keep(sql, s)
			return nil, layout{}, err
		}
		l.prepared = s.Status(sqlite3.STMTSTATUS_REPREPARE, false)
		return s, l, nil
	}
}

// step steps s to its next row, and when SQLite prepared it again on the way, after a change of
// the schema, matches its columns to the form again: a select * may have other columns now.
func (l *layout) step(s *sqlite3.Stmt, form *row) (bool, error) {
	if !s.Step() {
		return false, s.Err()
	}
	if n := s.Status(sqlite3.STMTSTATUS_REPREPARE, false); n != l.prepared {
		fresh, err := form.layoutOf(s)
		if err != nil {
			return false, err
		}
		*l = fresh
		l.prepared = n
	}
	return true, nil
}

// collect runs a statement of one statement and reads up to limit rows, every row for -1.
func collect(g *interp.Goroutine, who string, a []value.Value, limit int) ([]value.Value, value.Value) {
	o, d := dbArg(g, who, a[0])
	defer runtime.KeepAlive(o)
	form := rowOf(g, who, a[1])
	sql := stringArg(g, who, a[2])
	params := a[3]
	ctx, done := d.callCtx(g, who, a[4])
	defer done()
	if !d.acquire(g, ctx) {
		return nil, gaveUp(ctx)
	}
	defer d.release()
	var out []value.Value
	err := d.guard(ctx, func() error {
		s, l, err := d.statement(who, sql, params, form)
		if err != nil {
			return d.byHand(err)
		}
		defer d.keep(sql, s)
		for n := 1; limit < 0 || n <= limit; n++ {
			if more, err := l.step(s, form); !more {
				return d.byHand(err)
			}
			v, err := form.read(s, l, n)
			if err != nil {
				return err
			}
			out = append(out, v)
		}
		return nil
	})
	if err != nil {
		return nil, failed(g, who, ctx, err)
	}
	return out, nil
}

func query(g *interp.Goroutine, who string, a []value.Value) value.Value {
	out, bad := collect(g, who, a, -1)
	if bad != nil {
		return bad
	}
	return value.Ok(value.NewArray(out))
}

func get(g *interp.Goroutine, who string, a []value.Value) value.Value {
	out, bad := collect(g, who, a, 1)
	if bad != nil {
		return bad
	}
	if len(out) == 0 {
		return value.Ok(value.Null)
	}
	return value.Ok(out[0])
}

func rows(g *interp.Goroutine, who string, a []value.Value) value.Value {
	o, _ := dbArg(g, who, a[0])
	form := rowOf(g, who, a[1])
	sql := stringArg(g, who, a[2])
	params := a[3]
	ctxV := a[4]
	return &interp.Builtin{Name: who, Params: []string{"yield"}, Fn: func(g *interp.Goroutine, y []value.Value) value.Value {
		defer runtime.KeepAlive(o)
		d := o.Data.(*db)
		ctx, done := d.callCtx(g, who, ctxV)
		defer done()
		push := func(v value.Value) bool {
			b, _ := g.Call(y[0], v).(bool)
			return b
		}
		if !d.acquire(g, ctx) {
			push(gaveUp(ctx))
			return value.Void
		}
		defer d.release()
		var s *sqlite3.Stmt
		var l layout
		err := d.guard(ctx, func() (err error) {
			s, l, err = d.statement(who, sql, params, form)
			return err
		})
		if err != nil {
			push(failed(g, who, ctx, err))
			return value.Void
		}
		d.loops++
		defer func() {
			d.loops--
			d.guard(context.Background(), func() error {
				d.keep(sql, s)
				return nil
			})
		}()
		for n := 1; ; n++ {
			var v value.Value
			more := false
			err := d.guard(ctx, func() (err error) {
				if more, err = l.step(s, form); !more {
					return d.byHand(err)
				}
				v, err = form.read(s, l, n)
				return err
			})
			if err != nil {
				push(failed(g, who, ctx, err))
				return value.Void
			}
			if !more || !push(value.Ok(v)) {
				return value.Void
			}
		}
	}}
}

func transaction(g *interp.Goroutine, who string, a []value.Value) value.Value {
	o, d := dbArg(g, who, a[0])
	defer runtime.KeepAlive(o)
	f := a[1]
	ctx, done := d.callCtx(g, who, a[2])
	defer done()
	if !d.acquire(g, ctx) {
		return gaveUp(ctx)
	}
	defer d.release()
	var begin, commit, rollback string
	if d.tx > 0 {
		name := fmt.Sprintf("ant_%d", d.tx)
		begin, commit, rollback = "savepoint "+name, "release "+name, "rollback to "+name+"; release "+name
	} else {
		begin, commit, rollback = "begin immediate", "commit", "rollback"
		if d.readOnly {
			begin = "begin"
		}
	}
	if err := d.guard(ctx, func() error { return d.conn.Exec(begin) }); err != nil {
		return failed(g, who, ctx, err)
	}
	d.tx++
	d.mu.Lock()
	outer := d.txCtx
	d.txCtx = ctx
	d.mu.Unlock()
	undo := func() error {
		return d.guard(context.Background(), func() error {
			if d.conn.GetAutocommit() {
				return nil // SQLite rolled it back itself, as it does for some errors
			}
			return d.conn.Exec(rollback)
		})
	}
	finished := false
	defer func() {
		d.mu.Lock()
		d.txCtx = outer
		d.mu.Unlock()
		d.tx--
		if !finished { // f panicked, and the panic goes on
			undo()
		}
	}()
	res := g.Call(f)
	finished = true
	r, ok := res.(*value.Record)
	if !ok || (r.Tag != value.OkTag && r.Tag != value.ErrTag) {
		undo()
		g.Panic("%s needs a function that returns a Result, got %s", who, value.Describe(res))
	}
	if r.Tag == value.ErrTag {
		if err := undo(); err != nil && !errors.Is(err, errClosed) {
			return failed(g, who, context.Background(), err)
		}
		return res
	}
	if d.closed {
		return errValue(errClosed)
	}
	if d.conn.GetAutocommit() {
		return errValue(errors.New("the transaction ended inside its function"))
	}
	if err := d.guard(ctx, func() error { return d.conn.Exec(commit) }); err != nil {
		undo()
		return failed(g, who, ctx, err)
	}
	return value.Ok(value.Void)
}
