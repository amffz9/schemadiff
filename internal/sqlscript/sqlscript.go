// Package sqlscript builds the text of SQL scripts, so that each engine writes a statement as one
// call that lists its parts in the order SQL puts them.
//
// A statement with a fixed shape is a format string:
//
//	s.Statement("ALTER TABLE %s ADD %s", table, column)
//
// A statement with optional clauses is a list of words, where an empty word is left out:
//
//	sqlscript.Words("CREATE", sqlscript.If(unique, "UNIQUE"), "INDEX", name, "ON", table)
package sqlscript

import (
	"fmt"
	"strings"
)

// Script collects the text of a script and the warnings met while writing it.
type Script struct {
	b        strings.Builder
	warnings []string
}

// Statement writes one statement and ends it with a semicolon.
func (s *Script) Statement(format string, args ...any) {
	fmt.Fprintf(&s.b, format, args...)
	s.b.WriteString(";\n")
}

// Comment writes a comment line.
func (s *Script) Comment(format string, args ...any) {
	s.b.WriteString("-- ")
	fmt.Fprintf(&s.b, format, args...)
	s.b.WriteString("\n")
}

// ManualPrefix starts every line that leaves a step to a person.
const ManualPrefix = "-- manual:"

// Manual writes a step left to a person, as a ManualPrefix line that names the table.
func (s *Script) Manual(table, format string, args ...any) {
	fmt.Fprintf(&s.b, "%s %s: %s\n", ManualPrefix, table, fmt.Sprintf(format, args...))
}

// Blank writes an empty line between groups of statements.
func (s *Script) Blank() {
	s.b.WriteString("\n")
}

// Raw writes text as it is, such as a statement that spans lines.
func (s *Script) Raw(text string) {
	s.b.WriteString(text)
}

// Warn records a warning about the table.
func (s *Script) Warn(table, format string, args ...any) {
	s.warnings = append(s.warnings, table+": "+fmt.Sprintf(format, args...))
}

// Result returns the script's text and its warnings.
func (s *Script) Result() (string, []string) {
	return s.b.String(), s.warnings
}

// Words joins the non-empty words with single spaces.
func Words(words ...string) string {
	kept := words[:0:0]
	for _, w := range words {
		if w != "" {
			kept = append(kept, w)
		}
	}
	return strings.Join(kept, " ")
}

// If returns text when cond holds, and otherwise nothing, for an optional word of Words.
func If(cond bool, text string) string {
	if cond {
		return text
	}
	return ""
}

// List writes names, each quoted, as a bracketed list: (a, b).
func List(names []string, quote func(string) string) string {
	quoted := make([]string, len(names))
	for i, n := range names {
		quoted[i] = quote(n)
	}
	return "(" + strings.Join(quoted, ", ") + ")"
}

// String escapes text for a SQL string literal, doubling each single quote.
func String(text string) string {
	return strings.ReplaceAll(text, "'", "''")
}
