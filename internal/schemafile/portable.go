package schemafile

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/amffz9/schemadiff/internal/model"
)

// portability lists what in a table has no equivalent on one of the engines the schema must work
// on: native types of another engine, expressions written for one engine when there are several,
// and index features an engine lacks.
func portability(t model.Table, engines []string) []string {
	var msgs []string
	for _, c := range t.Columns {
		if engine, _, ok := strings.Cut(c.Type, ":"); ok {
			for _, e := range engines {
				if e != engine {
					msgs = append(msgs, fmt.Sprintf("column %s: type %s has no equivalent on %s", c.Name, c.Type, e))
				}
			}
		}
	}
	if len(engines) > 1 {
		cols := map[string]bool{}
		for _, c := range t.Columns {
			cols[strings.ToLower(c.Name)] = true
		}
		expr := func(what, e string) {
			if e != "" && !portableExpr(e, cols) {
				msgs = append(msgs, fmt.Sprintf("%s %s is written for one engine; it may not work on the others", what, e))
			}
		}
		for _, c := range t.Columns {
			expr("column "+c.Name+": default", c.Default)
			expr("column "+c.Name+": computed", c.Computed)
		}
		for _, ck := range t.Checks {
			expr("check", ck.Expression)
		}
		for _, ix := range t.Indexes {
			expr("index "+ix.Name+": filter", ix.Filter)
		}
	}
	if slices.Contains(engines, "mysql") {
		for _, ix := range t.Indexes {
			if ix.Filter != "" {
				msgs = append(msgs, fmt.Sprintf("index %s has a filter, which MySQL does not have", ix.Name))
			}
			if len(ix.Include) > 0 {
				msgs = append(msgs, fmt.Sprintf("index %s has included columns, which MySQL does not have", ix.Name))
			}
		}
	}
	return msgs
}

var exprToken = regexp.MustCompile(`^(\s+|'(?:[^']|'')*'|[0-9]+(?:\.[0-9]+)?|[A-Za-z_][A-Za-z0-9_]*|<>|!=|<=|>=|[=<>()+\-*/%,])`)

// portableWords are the words a portable expression may use besides the table's columns.
var portableWords = map[string]bool{
	"and": true, "or": true, "not": true, "is": true, "null": true, "in": true, "like": true,
	"between": true, "true": true, "false": true, "now": true,
}

// portableExpr reports whether an expression uses only what every engine reads the same way:
// the table's columns, numbers, quoted strings, now, true, false, null, comparisons, arithmetic
// and logic. A function call, a bracketed or backticked name, or N” counts as native.
func portableExpr(e string, cols map[string]bool) bool {
	rest := strings.TrimSpace(e)
	for rest != "" {
		tok := exprToken.FindString(rest)
		if tok == "" {
			return false
		}
		rest = rest[len(tok):]
		w := strings.ToLower(tok)
		if w[0] == '_' || (w[0] >= 'a' && w[0] <= 'z') {
			next := strings.TrimLeft(rest, " \t\n")
			if !portableWords[w] && (strings.HasPrefix(next, "(") || strings.HasPrefix(next, "'")) {
				return false // a function call, or a prefix such as N'' on a string
			}
			if !portableWords[w] && !cols[w] {
				return false
			}
		}
	}
	return true
}
