package schemafile

import (
	"fmt"
	"slices"
	"strings"

	"github.com/amffz9/schemadiff/internal/model"
	"go.yaml.in/yaml/v4"
)

// ReadTableFile reads one table's file. schema is the table's schema, which comes from the file's
// folder. Unknown keys and words are errors, reported with their line.
func ReadTableFile(data []byte, schema string) (model.Table, error) {
	return readTable(data, schema, nil)
}

// readTable reads a table file. types holds the project's own types from its manifest, which a
// column's type may name.
func readTable(data []byte, schema string, types map[string]string) (model.Table, error) {
	var doc yaml.Node
	if err := yaml.Load(data, &doc); err != nil {
		return model.Table{}, err
	}
	root := &doc
	if root.Kind == yaml.DocumentNode && len(root.Content) == 1 {
		root = root.Content[0]
	}
	if root.Kind != yaml.MappingNode {
		return model.Table{}, fmt.Errorf("line %d: a table file must be a mapping", root.Line)
	}
	r := tableReader{t: model.Table{Schema: schema}, types: types}
	if err := r.read(root); err != nil {
		return model.Table{}, err
	}
	return r.t, nil
}

type tableReader struct {
	t     model.Table
	types map[string]string
}

func errAt(n *yaml.Node, format string, args ...any) error {
	return fmt.Errorf("line %d: %s", n.Line, fmt.Sprintf(format, args...))
}

func (r *tableReader) read(root *yaml.Node) error {
	err := eachKey(root, func(_ string, k, v *yaml.Node) error {
		var err error
		switch k.Value {
		case "table":
			r.t.Name, err = scalarValue(v)
		case "columns":
			err = r.columns(v)
		case "primary_key":
			var k model.Key
			k, err = r.key(v, true)
			r.t.PrimaryKey = &k
		case "uniques":
			err = eachItem(v, func(n *yaml.Node) error {
				k, err := r.key(n, false)
				r.t.Uniques = append(r.t.Uniques, k)
				return err
			})
		case "foreign_keys":
			err = eachItem(v, r.foreignKey)
		case "checks":
			err = eachItem(v, r.check)
		case "indexes":
			err = eachItem(v, r.index)
		case "unsupported":
			err = eachItem(v, func(n *yaml.Node) error {
				s, err := scalarValue(n)
				r.t.Unsupported = append(r.t.Unsupported, s)
				return err
			})
		default:
			err = errAt(k, "unknown key %q", k.Value)
		}
		return err
	})
	if err != nil {
		return err
	}
	// A primary key's columns cannot hold nulls, whether or not the file says not null.
	if pk := r.t.PrimaryKey; pk != nil {
		for i, c := range r.t.Columns {
			if slices.Contains(pk.Columns, c.Name) {
				r.t.Columns[i].Nullable = false
			}
		}
	}
	if r.t.Name == "" {
		return errAt(root, "the file has no table:")
	}
	return nil
}

func scalarValue(n *yaml.Node) (string, error) {
	if n.Kind != yaml.ScalarNode {
		return "", errAt(n, "expected a single value")
	}
	return n.Value, nil
}

func boolValue(n *yaml.Node) (bool, error) {
	switch n.Value {
	case "true":
		return true, nil
	case "false":
		return false, nil
	}
	return false, errAt(n, "expected true or false, not %q", n.Value)
}

func stringList(n *yaml.Node) ([]string, error) {
	var out []string
	err := eachItem(n, func(item *yaml.Node) error {
		s, err := scalarValue(item)
		out = append(out, s)
		return err
	})
	return out, err
}

func eachItem(n *yaml.Node, f func(*yaml.Node) error) error {
	if n.Kind != yaml.SequenceNode {
		return errAt(n, "expected a list")
	}
	for _, item := range n.Content {
		if err := f(item); err != nil {
			return err
		}
	}
	return nil
}

// eachKey calls f for each key of a mapping, with the key's name and its value.
func eachKey(n *yaml.Node, f func(key string, k, v *yaml.Node) error) error {
	if n.Kind != yaml.MappingNode {
		return errAt(n, "expected a mapping")
	}
	seen := map[string]bool{}
	for i := 0; i < len(n.Content); i += 2 {
		k := n.Content[i]
		if seen[k.Value] {
			return errAt(k, "%s appears twice", k.Value)
		}
		seen[k.Value] = true
		if err := f(k.Value, k, n.Content[i+1]); err != nil {
			return err
		}
	}
	return nil
}

// unnamed is the name of something the file gives no name: like a generated name, it is not
// compared.
var unnamed = model.Name{Generated: true}

func (r *tableReader) columns(n *yaml.Node) error {
	return eachKey(n, func(name string, k, v *yaml.Node) error {
		col := model.Column{Name: name, Nullable: true}
		var err error
		if v.Kind == yaml.ScalarNode {
			err = r.columnLine(&col, v)
		} else {
			err = r.columnLong(&col, v)
		}
		r.t.Columns = append(r.t.Columns, col)
		return err
	})
}

// columnLine reads a column's compact line: its type, then any of the words.
func (r *tableReader) columnLine(col *model.Column, n *yaml.Node) error {
	words := splitWords(n.Value)
	if len(words) == 0 {
		return errAt(n, "column %s has no type", col.Name)
	}
	if def, ok := r.types[words[0]]; ok {
		// A project type stands for its definition, words and all.
		words = append(splitWords(def), words[1:]...)
	}
	col.Type, words = typeWords(words)
	for len(words) > 0 {
		w := words[0]
		words = words[1:]
		switch {
		case w == "pk":
			r.setPK(col)
		case w == "identity" || strings.HasPrefix(w, "identity("):
			id, err := parseIdentity(w)
			if err != nil {
				return errAt(n, "column %s: %v", col.Name, err)
			}
			col.Identity = id
		case w == "not" && len(words) > 0 && words[0] == "null":
			col.Nullable = false
			words = words[1:]
		case w == "unique":
			r.t.Uniques = append(r.t.Uniques, model.Key{Name: unnamed, Columns: []string{col.Name}})
		case w == "collate" && len(words) > 0:
			col.Collation, words = words[0], words[1:]
		case w == "default":
			var expr []string
			for len(words) > 0 && !isWord(words) {
				expr, words = append(expr, words[0]), words[1:]
			}
			if len(expr) == 0 {
				return errAt(n, "column %s: default needs an expression", col.Name)
			}
			col.Default = strings.Join(expr, " ")
		case w == "->" && len(words) > 0:
			if err := r.reference(col.Name, words[0]); err != nil {
				return errAt(n, "column %s: %v", col.Name, err)
			}
			words = words[1:]
		default:
			return errAt(n, "column %s: unknown word %q", col.Name, w)
		}
	}
	return nil
}

// typeWords takes the type from the front of a column's words, with the string words 8bit or any,
// or MySQL's unsigned and zerofill after a mysql: type.
func typeWords(words []string) (string, []string) {
	typ, rest := words[0], words[1:]
	if len(rest) > 0 && (rest[0] == "8bit" || rest[0] == "any") {
		typ, rest = typ+" "+rest[0], rest[1:]
	}
	for strings.HasPrefix(typ, "mysql:") && len(rest) > 0 && (rest[0] == "unsigned" || rest[0] == "zerofill") {
		typ, rest = typ+" "+rest[0], rest[1:]
	}
	return typ, rest
}

// isWord reports whether the next words start one of a column line's keywords, which ends a
// default's expression.
func isWord(words []string) bool {
	w := words[0]
	switch {
	case w == "pk", w == "unique", w == "default", w == "->", w == "collate",
		w == "identity", strings.HasPrefix(w, "identity("):
		return true
	case w == "not":
		return len(words) > 1 && words[1] == "null"
	}
	return false
}

func (r *tableReader) setPK(col *model.Column) {
	col.Nullable = false
	r.t.PrimaryKey = &model.Key{Name: unnamed, Columns: []string{col.Name}, Clustered: true}
}

func parseIdentity(w string) (*model.Identity, error) {
	if w == "identity" {
		return &model.Identity{Seed: "1", Increment: "1"}, nil
	}
	inner := strings.TrimSuffix(strings.TrimPrefix(w, "identity("), ")")
	seed, step, ok := strings.Cut(inner, ",")
	if !ok || !strings.HasSuffix(w, ")") {
		return nil, fmt.Errorf("identity must be identity or identity(seed,step), not %q", w)
	}
	return &model.Identity{Seed: strings.TrimSpace(seed), Increment: strings.TrimSpace(step)}, nil
}

// reference adds a column's compact foreign key, written [schema.]Table.column.
func (r *tableReader) reference(col, ref string) error {
	parts := splitNames(ref, '.')
	if len(parts) < 2 || len(parts) > 3 || slices.Contains(parts, "") {
		return fmt.Errorf("a reference is written Table.column, not %q", ref)
	}
	schema, table := r.t.Schema, parts[len(parts)-2]
	if len(parts) == 3 {
		schema = parts[0]
	}
	r.t.ForeignKeys = append(r.t.ForeignKeys, model.ForeignKey{
		Name: unnamed, Columns: []string{col}, RefSchema: schema, RefTable: table,
		RefColumns: []string{parts[len(parts)-1]}, OnDelete: "no action", OnUpdate: "no action",
	})
	return nil
}

// splitTable splits [schema.]Table; without a schema, the table is in this table's schema.
func (r *tableReader) splitTable(s string) (schema, table string) {
	parts := splitNames(s, '.')
	if len(parts) == 2 {
		return parts[0], parts[1]
	}
	return r.t.Schema, unbracket(s)
}

func (r *tableReader) columnLong(col *model.Column, n *yaml.Node) error {
	return eachKey(n, func(key string, k, v *yaml.Node) error {
		var err error
		var on bool
		switch key {
		case "type":
			col.Type, err = scalarValue(v)
		case "pk":
			if on, err = boolValue(v); on {
				r.setPK(col)
			}
		case "identity":
			var s string
			if s, err = scalarValue(v); err == nil {
				col.Identity, err = parseIdentity(s)
			}
		case "nullable":
			col.Nullable, err = boolValue(v)
		case "unique":
			if on, err = boolValue(v); on {
				r.t.Uniques = append(r.t.Uniques, model.Key{Name: unnamed, Columns: []string{col.Name}})
			}
		case "collation":
			col.Collation, err = scalarValue(v)
		case "default":
			col.Default, err = scalarValue(v)
		case "references":
			var s string
			if s, err = scalarValue(v); err == nil {
				err = r.reference(col.Name, s)
			}
		case "computed":
			col.Computed, err = scalarValue(v)
		case "persisted":
			col.Persisted, err = boolValue(v)
		case "was":
			col.Was, err = scalarValue(v)
		case "check":
			var s string
			s, err = scalarValue(v)
			r.t.Checks = append(r.t.Checks, model.Check{Name: unnamed, Column: col.Name, Expression: s})
		default:
			err = errAt(k, "column %s: unknown key %q", col.Name, key)
		}
		if err != nil && !strings.HasPrefix(err.Error(), "line ") {
			err = errAt(v, "column %s: %v", col.Name, err)
		}
		return err
	})
}

// key reads a primary_key or one item of uniques.
func (r *tableReader) key(n *yaml.Node, primary bool) (model.Key, error) {
	k := model.Key{Name: unnamed, Clustered: primary}
	if n.Kind == yaml.SequenceNode {
		// The short form: just the columns.
		var err error
		k.Columns, err = stringList(n)
		if err == nil && len(k.Columns) == 0 {
			err = errAt(n, "a key needs columns")
		}
		return k, err
	}
	err := eachKey(n, func(key string, kn, v *yaml.Node) error {
		var err error
		switch key {
		case "name":
			k.Name.Name, err = scalarValue(v)
			k.Name.Generated = false
		case "columns":
			k.Columns, err = stringList(v)
		case "clustered":
			k.Clustered, err = boolValue(v)
		default:
			err = errAt(kn, "unknown key %q", key)
		}
		return err
	})
	if err == nil && len(k.Columns) == 0 {
		err = errAt(n, "a key needs columns")
	}
	return k, err
}

func (r *tableReader) foreignKey(n *yaml.Node) error {
	fk := model.ForeignKey{Name: unnamed, OnDelete: "no action", OnUpdate: "no action"}
	err := eachKey(n, func(key string, kn, v *yaml.Node) error {
		var err error
		switch key {
		case "name":
			fk.Name.Name, err = scalarValue(v)
			fk.Name.Generated = false
		case "columns":
			fk.Columns, err = stringList(v)
		case "references":
			var s string
			if s, err = scalarValue(v); err == nil {
				open := indexOutside(s, '(')
				if open <= 0 || !strings.HasSuffix(s, ")") {
					return errAt(v, "references is written Table(column, ...), not %q", s)
				}
				fk.RefSchema, fk.RefTable = r.splitTable(s[:open])
				fk.RefColumns = splitNames(s[open+1:len(s)-1], ',')
			}
		case "on_delete":
			fk.OnDelete, err = actionValue(v)
		case "on_update":
			fk.OnUpdate, err = actionValue(v)
		case "disabled":
			fk.Disabled, err = boolValue(v)
		default:
			err = errAt(kn, "unknown key %q", key)
		}
		return err
	})
	if err == nil && (len(fk.Columns) == 0 || len(fk.Columns) != len(fk.RefColumns)) {
		err = errAt(n, "a foreign key needs as many columns as it references")
	}
	r.t.ForeignKeys = append(r.t.ForeignKeys, fk)
	return err
}

func actionValue(n *yaml.Node) (string, error) {
	switch n.Value {
	case "no action", "cascade", "set null", "set default":
		return n.Value, nil
	}
	return "", errAt(n, "an action is no action, cascade, set null or set default, not %q", n.Value)
}

func (r *tableReader) check(n *yaml.Node) error {
	ck := model.Check{Name: unnamed}
	err := eachKey(n, func(key string, kn, v *yaml.Node) error {
		var err error
		switch key {
		case "name":
			ck.Name.Name, err = scalarValue(v)
			ck.Name.Generated = false
		case "column":
			ck.Column, err = scalarValue(v)
		case "check":
			ck.Expression, err = scalarValue(v)
		case "disabled":
			ck.Disabled, err = boolValue(v)
		default:
			err = errAt(kn, "unknown key %q", key)
		}
		return err
	})
	if err == nil && ck.Expression == "" {
		err = errAt(n, "a check needs check:")
	}
	r.t.Checks = append(r.t.Checks, ck)
	return err
}

// index reads one item of indexes: a line, or name: line.
func (r *tableReader) index(n *yaml.Node) error {
	var ix model.Index
	line := n
	if n.Kind == yaml.MappingNode {
		if len(n.Content) != 2 {
			return errAt(n, "an index is a line, or name: line")
		}
		ix.Name, line = n.Content[0].Value, n.Content[1]
	}
	s, err := scalarValue(line)
	if err != nil {
		return err
	}
	words := splitWords(s)
	var cols []string
	for len(words) > 0 && !isIndexWord(words[0]) {
		cols, words = append(cols, words[0]), words[1:]
	}
	for _, c := range splitOutside(strings.Join(cols, " "), ',') {
		f := splitWords(strings.TrimSpace(c))
		switch {
		case len(f) == 1 || (len(f) == 2 && f[1] == "asc"):
			ix.Columns = append(ix.Columns, model.IndexColumn{Name: unbracket(f[0])})
		case len(f) == 2 && f[1] == "desc":
			ix.Columns = append(ix.Columns, model.IndexColumn{Name: unbracket(f[0]), Descending: true})
		default:
			return errAt(line, "index %s: cannot read the column %q", ix.Name, strings.TrimSpace(c))
		}
	}
	for len(words) > 0 {
		w := words[0]
		words = words[1:]
		switch {
		case w == "unique":
			ix.Unique = true
		case w == "clustered":
			ix.Clustered = true
		case w == "include" && len(words) > 0 && strings.HasPrefix(words[0], "("):
			if inner := words[0]; strings.HasSuffix(inner, ")") {
				ix.Include = append(ix.Include, splitNames(inner[1:len(inner)-1], ',')...)
			}
			words = words[1:]
		case w == "where" && len(words) > 0:
			ix.Filter, words = strings.Join(words, " "), nil
		default:
			return errAt(line, "index %s: unknown word %q", ix.Name, w)
		}
	}
	r.t.Indexes = append(r.t.Indexes, ix)
	return nil
}

func isIndexWord(w string) bool {
	return w == "unique" || w == "clustered" || w == "include" || w == "where"
}

// splitWords splits a line at spaces, except inside quotes, brackets and parentheses, so
// default 'a b' and include (a, b) stay whole.
func splitWords(s string) []string {
	var words []string
	var cur strings.Builder
	depth, quoted, bracketed := 0, false, false
	flush := func() {
		if cur.Len() > 0 {
			words = append(words, cur.String())
			cur.Reset()
		}
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quoted:
			quoted = c != '\''
		case bracketed:
			bracketed = c != ']'
		case c == '\'':
			quoted = true
		case c == '[':
			bracketed = true
		case c == '(':
			depth++
		case c == ')':
			depth--
		case c == ' ' && depth == 0:
			flush()
			continue
		}
		cur.WriteByte(c)
	}
	flush()
	return words
}
