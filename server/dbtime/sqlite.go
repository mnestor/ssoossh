package dbtime

import (
	"database/sql/driver"
	"reflect"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// OpenSQLite is sqlite.Open with the bound-parameter half of this package's
// invariant built in: every time a statement binds, whether a value being
// written or the cutoff of a WHERE, reaches SQLite as UTC text. Every SQLite
// handle in this project is opened through it, so a caller that passes
// time.Now() straight into a query is correct on a host that is not on UTC.
//
// Postgres needs none of this (TIMESTAMPTZ compares instants) and its
// dialector is left alone.
func OpenSQLite(dsn string) gorm.Dialector {
	return sqliteDialector{Dialector: sqlite.Dialector{DSN: dsn}}
}

// sqliteDialector embeds the concrete SQLite dialector, not the
// gorm.Dialector interface, so the optional interfaces GORM looks for by
// type assertion (error translation, savepoints) are still found.
type sqliteDialector struct {
	sqlite.Dialector
}

// BindVarTo is the one place every bound parameter passes through: GORM
// calls it from Statement.AddVar straight after appending the value to
// stmt.Vars, for built clauses and raw SQL alike. The value just appended is
// rewritten there; anything that is not a time is left as it was.
func (d sqliteDialector) BindVarTo(writer clause.Writer, stmt *gorm.Statement, v any) {
	if n := len(stmt.Vars); n > 0 {
		stmt.Vars[n-1] = utcParam(stmt.Vars[n-1])
	}
	d.Dialector.BindVarTo(writer, stmt, v)
}

// utcParam returns v re-expressed in UTC when it carries a time, and v
// itself otherwise. It never writes through a pointer: the caller's own
// variable keeps its zone.
func utcParam(v any) any {
	switch t := v.(type) {
	case time.Time:
		return t.UTC()
	case *time.Time:
		if t == nil {
			return v
		}
		utc := t.UTC()
		return &utc
	case driver.Valuer:
		// sql.NullTime, gorm.DeletedAt and the like. database/sql would
		// call Value itself at bind time, so calling it here changes only
		// when, and a nil pointer is left for database/sql to bind as NULL.
		if rv := reflect.ValueOf(v); rv.Kind() == reflect.Pointer && rv.IsNil() {
			return v
		}
		if inner, err := t.Value(); err == nil {
			if at, ok := inner.(time.Time); ok {
				return at.UTC()
			}
		}
	}
	return v
}
