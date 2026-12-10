// Package schemafile reads and writes the YAML schema format: one file per table, plus a
// manifest at the root of each schema folder.
package schemafile

import (
	"fmt"
	"strings"

	"github.com/amffz9/schemadiff/internal/model"
	"go.yaml.in/yaml/v4"
)

// TableFile returns a table's file in the compact form wherever that loses nothing. The table's
// schema is not written; it comes from the file's folder.
func TableFile(t model.Table) ([]byte, error) {
	w := tableWriter{t: t}
	return dump(w.node())
}

func dump(n *yaml.Node) ([]byte, error) {
	return yaml.Dump(n, yaml.WithIndent(2), yaml.WithLineWidth(-1), yaml.WithCompactSeqIndent(false))
}

// tableWriter decides, for one table, which keys and constraints fit on a column's line and
// which need a list of their own.
type tableWriter struct {
	t model.Table
	// usedFK and usedCheck mark the foreign keys and checks already written on a column.
	usedFK    map[int]bool
	usedCheck map[int]bool
	usedUQ    map[int]bool
}

func (w *tableWriter) node() *yaml.Node {
	w.usedFK, w.usedCheck, w.usedUQ = map[int]bool{}, map[int]bool{}, map[int]bool{}
	t := w.t
	root := mapping()
	add(root, "table", str(t.Name))

	cols := mapping()
	for _, c := range t.Columns {
		add(cols, c.Name, w.column(c))
	}
	add(root, "columns", cols)

	if pk := t.PrimaryKey; pk != nil && !w.pkOnColumn() {
		m := flowMapping()
		addName(m, pk.Name)
		add(m, "columns", flowList(pk.Columns))
		if !pk.Clustered {
			add(m, "clustered", boolean(false))
		}
		add(root, "primary_key", m)
	}

	if list := w.uniques(); len(list.Content) > 0 {
		add(root, "uniques", list)
	}
	if list := w.foreignKeys(); len(list.Content) > 0 {
		add(root, "foreign_keys", list)
	}
	if list := w.checks(); len(list.Content) > 0 {
		add(root, "checks", list)
	}
	if len(t.Indexes) > 0 {
		list := sequence()
		for _, ix := range t.Indexes {
			line := indexLine(ix)
			if ix.Name == "" {
				list.Content = append(list.Content, str(line))
				continue
			}
			m := mapping()
			add(m, ix.Name, str(line))
			list.Content = append(list.Content, m)
		}
		add(root, "indexes", list)
	}
	if len(t.Unsupported) > 0 {
		add(root, "unsupported", strList(t.Unsupported))
	}
	return root
}

// pkOnColumn reports whether the primary key fits the column word pk: one clustered column with a
// generated name.
func (w *tableWriter) pkOnColumn() bool {
	pk := w.t.PrimaryKey
	return pk != nil && len(pk.Columns) == 1 && pk.Clustered && pk.Name.Generated
}

// column returns a column's line, or its long form when the line cannot hold everything.
func (w *tableWriter) column(c model.Column) *yaml.Node {
	pk := w.pkOnColumn() && w.t.PrimaryKey.Columns[0] == c.Name
	unique := w.claimUnique(c.Name)
	ref := w.claimForeignKey(c.Name)
	check, hasCheck := w.claimCheck(c.Name)

	if c.Computed != "" || hasCheck {
		m := mapping()
		add(m, "type", str(c.Type))
		if pk {
			add(m, "pk", boolean(true))
		}
		if c.Identity != nil {
			add(m, "identity", str(identity(c.Identity)))
		}
		if !c.Nullable && !pk {
			add(m, "nullable", boolean(false))
		}
		if unique {
			add(m, "unique", boolean(true))
		}
		if c.Collation != "" {
			add(m, "collation", str(c.Collation))
		}
		if c.Default != "" {
			add(m, "default", str(stripOuter(c.Default)))
		}
		if ref != "" {
			add(m, "references", str(ref))
		}
		if c.Computed != "" {
			add(m, "computed", str(stripOuter(c.Computed)))
			if c.Persisted {
				add(m, "persisted", boolean(true))
			}
		}
		if hasCheck {
			add(m, "check", str(stripOuter(check.Expression)))
		}
		return m
	}

	words := []string{c.Type}
	if pk {
		words = append(words, "pk")
	}
	if c.Identity != nil {
		words = append(words, identity(c.Identity))
	}
	if !c.Nullable && !pk {
		words = append(words, "not null")
	}
	if unique {
		words = append(words, "unique")
	}
	if c.Collation != "" {
		words = append(words, "collate "+c.Collation)
	}
	if c.Default != "" {
		words = append(words, "default "+stripOuter(c.Default))
	}
	if ref != "" {
		words = append(words, "-> "+ref)
	}
	return str(strings.Join(words, " "))
}

func identity(id *model.Identity) string {
	if id.Seed == "1" && id.Increment == "1" {
		return "identity"
	}
	return fmt.Sprintf("identity(%s,%s)", id.Seed, id.Increment)
}

// claimUnique takes the unique constraint that fits the column word unique: this column alone,
// nonclustered, with a generated name.
func (w *tableWriter) claimUnique(col string) bool {
	for i, u := range w.t.Uniques {
		if !w.usedUQ[i] && len(u.Columns) == 1 && u.Columns[0] == col && !u.Clustered && u.Name.Generated {
			w.usedUQ[i] = true
			return true
		}
	}
	return false
}

// claimForeignKey takes the foreign key that fits on the column's line: this column alone, a
// generated name, no actions and enabled. It returns the reference, or "".
func (w *tableWriter) claimForeignKey(col string) string {
	for i, fk := range w.t.ForeignKeys {
		if w.usedFK[i] || len(fk.Columns) != 1 || fk.Columns[0] != col || !fk.Name.Generated ||
			fk.OnDelete != "no action" || fk.OnUpdate != "no action" || fk.Disabled {
			continue
		}
		w.usedFK[i] = true
		return w.refTable(fk) + "." + quoteName(fk.RefColumns[0])
	}
	return ""
}

// claimCheck takes the check that fits in the column's long form: this column's, a generated
// name and enabled.
func (w *tableWriter) claimCheck(col string) (model.Check, bool) {
	for i, ck := range w.t.Checks {
		if !w.usedCheck[i] && ck.Column == col && ck.Name.Generated && !ck.Disabled {
			w.usedCheck[i] = true
			return ck, true
		}
	}
	return model.Check{}, false
}

// refTable names a foreign key's table, with its schema only when that differs from this table's.
func (w *tableWriter) refTable(fk model.ForeignKey) string {
	if fk.RefSchema == "" || fk.RefSchema == w.t.Schema {
		return quoteName(fk.RefTable)
	}
	return quoteName(fk.RefSchema) + "." + quoteName(fk.RefTable)
}

func (w *tableWriter) uniques() *yaml.Node {
	list := sequence()
	for i, u := range w.t.Uniques {
		if w.usedUQ[i] {
			continue
		}
		m := flowMapping()
		addName(m, u.Name)
		add(m, "columns", flowList(u.Columns))
		if u.Clustered {
			add(m, "clustered", boolean(true))
		}
		list.Content = append(list.Content, m)
	}
	return list
}

func (w *tableWriter) foreignKeys() *yaml.Node {
	list := sequence()
	for i, fk := range w.t.ForeignKeys {
		if w.usedFK[i] {
			continue
		}
		m := flowMapping()
		addName(m, fk.Name)
		add(m, "columns", flowList(fk.Columns))
		add(m, "references", str(w.refTable(fk)+"("+quoteNames(fk.RefColumns)+")"))
		if fk.OnDelete != "no action" {
			add(m, "on_delete", str(fk.OnDelete))
		}
		if fk.OnUpdate != "no action" {
			add(m, "on_update", str(fk.OnUpdate))
		}
		if fk.Disabled {
			add(m, "disabled", boolean(true))
		}
		list.Content = append(list.Content, m)
	}
	return list
}

func (w *tableWriter) checks() *yaml.Node {
	list := sequence()
	for i, ck := range w.t.Checks {
		if w.usedCheck[i] {
			continue
		}
		m := flowMapping()
		addName(m, ck.Name)
		if ck.Column != "" {
			add(m, "column", str(ck.Column))
		}
		add(m, "check", str(stripOuter(ck.Expression)))
		if ck.Disabled {
			add(m, "disabled", boolean(true))
		}
		list.Content = append(list.Content, m)
	}
	return list
}

// indexLine writes an index as its columns, then unique, clustered, include and where.
func indexLine(ix model.Index) string {
	var cols []string
	for _, c := range ix.Columns {
		if c.Descending {
			cols = append(cols, quoteName(c.Name)+" desc")
		} else {
			cols = append(cols, quoteName(c.Name))
		}
	}
	line := strings.Join(cols, ", ")
	if ix.Unique {
		line += " unique"
	}
	if ix.Clustered {
		line += " clustered"
	}
	if len(ix.Include) > 0 {
		line += " include (" + quoteNames(ix.Include) + ")"
	}
	if ix.Filter != "" {
		line += " where " + stripOuter(ix.Filter)
	}
	return line
}

// stripOuter removes one pair of brackets around a whole expression, as SQL Server adds them:
// (getdate()) becomes getdate(), but (a)+(b) stays as it is.
func stripOuter(e string) string {
	e = strings.TrimSpace(e)
	if len(e) < 2 || e[0] != '(' || e[len(e)-1] != ')' {
		return e
	}
	depth, quoted, bracketed := 0, false, false
	for i := 0; i < len(e); i++ {
		switch ch := e[i]; {
		case quoted:
			if ch == '\'' {
				quoted = false // a doubled '' closes and reopens, which comes out the same
			}
		case bracketed:
			if ch == ']' {
				bracketed = false
			}
		case ch == '\'':
			quoted = true
		case ch == '[':
			bracketed = true
		case ch == '(':
			depth++
		case ch == ')':
			depth--
			if depth == 0 && i < len(e)-1 {
				return e // the first bracket closes before the end
			}
		}
	}
	return e[1 : len(e)-1]
}

// Small helpers for building YAML nodes.

// str makes a string. One that holds a ' and needs quoting is double-quoted, since SQL's own
// quotes would otherwise come out doubled.
func str(v string) *yaml.Node {
	n := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v}
	if strings.Contains(v, "'") && needsQuotes(v) {
		n.Style = yaml.DoubleQuotedStyle
	}
	return n
}

// needsQuotes reports whether a string cannot be written as a plain YAML scalar. It errs towards
// quoting; the library still quotes anything this misses.
func needsQuotes(v string) bool {
	return v == "" || strings.ContainsAny(v[:1], "[]{}'\"&*!|>%@`#,?:-") ||
		strings.Contains(v, ": ") || strings.Contains(v, " #") || strings.HasSuffix(v, ":") ||
		strings.TrimSpace(v) != v
}

func boolean(v bool) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: fmt.Sprint(v)}
}

func mapping() *yaml.Node  { return &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"} }
func sequence() *yaml.Node { return &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"} }

func flowMapping() *yaml.Node {
	m := mapping()
	m.Style = yaml.FlowStyle
	return m
}

func strList(items []string) *yaml.Node {
	s := sequence()
	for _, v := range items {
		s.Content = append(s.Content, str(v))
	}
	return s
}

func flowList(items []string) *yaml.Node {
	s := strList(items)
	s.Style = yaml.FlowStyle
	return s
}

func add(m *yaml.Node, key string, value *yaml.Node) {
	m.Content = append(m.Content, str(key), value)
}

// addName writes a name unless the database generated it.
func addName(m *yaml.Node, n model.Name) {
	if n.Name != "" && !n.Generated {
		add(m, "name", str(n.Name))
	}
}

func quoteNames(names []string) string {
	var q []string
	for _, n := range names {
		q = append(q, quoteName(n))
	}
	return strings.Join(q, ", ")
}
