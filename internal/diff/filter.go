package diff

import (
	"path"
	"strings"

	"github.com/amffz9/schemadiff/internal/model"
)

// Filter leaves tables and columns out of a comparison. It is used when comparing, never when
// taking a snapshot.
type Filter struct {
	// Schemas and Tables, when set, keep only what matches one of them.
	Schemas []string
	Tables  []string
	// ExcludeSchemas and IgnoreTables drop what matches.
	ExcludeSchemas []string
	IgnoreTables   []string
	// IgnoreColumns drops columns by name, only in the tables its patterns match.
	IgnoreColumns []ColumnRule
}

// ColumnRule drops the named columns in the tables that match its patterns.
type ColumnRule struct {
	Tables []string
	Names  []string
}

// Apply returns the database with what the filter leaves out removed.
func (f Filter) Apply(db model.Database) model.Database {
	out := model.Database{Name: db.Name}
	for _, t := range db.Tables {
		if !f.keep(t) {
			continue
		}
		var drop []string
		for _, rule := range f.IgnoreColumns {
			if matchesAny(rule.Tables, t) {
				drop = append(drop, rule.Names...)
			}
		}
		if len(drop) > 0 {
			t.Columns = withoutColumns(t.Columns, drop)
		}
		out.Tables = append(out.Tables, t)
	}
	return out
}

func (f Filter) keep(t model.Table) bool {
	if len(f.Schemas) > 0 && !matchesName(f.Schemas, t.Schema) {
		return false
	}
	if len(f.Tables) > 0 && !matchesAny(f.Tables, t) {
		return false
	}
	return !matchesName(f.ExcludeSchemas, t.Schema) && !matchesAny(f.IgnoreTables, t)
}

// matchesAny reports whether a table matches one of the patterns. A pattern with a dot matches
// schema.table; one without matches the table's name. Letter case is ignored.
func matchesAny(patterns []string, t model.Table) bool {
	for _, p := range patterns {
		target := t.Name
		if strings.Contains(p, ".") {
			target = t.Schema + "." + t.Name
		}
		if match(p, target) {
			return true
		}
	}
	return false
}

func matchesName(patterns []string, name string) bool {
	for _, p := range patterns {
		if match(p, name) {
			return true
		}
	}
	return false
}

func match(pattern, name string) bool {
	ok, err := path.Match(strings.ToLower(pattern), strings.ToLower(name))
	return err == nil && ok
}

func withoutColumns(cols []model.Column, names []string) []model.Column {
	var out []model.Column
	for _, c := range cols {
		if !matchesName(names, c.Name) {
			out = append(out, c)
		}
	}
	return out
}
