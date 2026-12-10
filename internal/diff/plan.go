package diff

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/amffz9/schemadiff/internal/model"
)

// TablePlan is what it takes to bring a table that exists from current to desired: the steps
// that are safe to write as SQL, and the differences left for a person.
type TablePlan struct {
	// Renames are [old, new] column names, from the columns a written schema marks with was.
	Renames    [][2]string
	AddColumns []model.Column
	// AlterColumns are columns to change in place: only a wider type or allowing nulls, so no data
	// can be lost.
	AlterColumns []model.Column
	// Dependents lists, by column name, what in the current table uses a column of AlterColumns.
	// Each engine decides what it must drop and make again around the change, and what it leaves
	// to a person.
	Dependents map[string]Dependents
	AddIndexes []model.Index
	// ChangeIndexes are indexes both sides name, with the desired definition; rebuilding an index
	// loses no data.
	ChangeIndexes []model.Index
	// AddForeignKeys are foreign keys current lacks. Adding one changes no data; it fails if rows
	// break it.
	AddForeignKeys []model.ForeignKey
	// AddUniques and AddChecks are constraints current lacks; like foreign keys, adding one fails
	// rather than changes data when rows break it.
	AddUniques []model.Key
	AddChecks  []model.Check
	// RenameObjects are keys, indexes and constraints that match but are named differently.
	RenameObjects []ObjectRename
	// SetDefaults are columns whose default is to change: each holds the current column with
	// the desired default, empty to drop it. Changing a default changes no data.
	SetDefaults []model.Column
	// Manual lists every other difference. Nothing that drops or changes data is ever planned.
	Manual []Difference
}

// Dependents are what in a table uses one of its columns.
type Dependents struct {
	PrimaryKey  bool
	Uniques     []model.Key
	Indexes     []model.Index
	Checks      []model.Check
	ForeignKeys []model.ForeignKey
	// Computed names the computed columns whose expression uses the column.
	Computed []string
	// Default is the column's current default, empty for none, and DefaultName its name.
	Default     string
	DefaultName model.Name
	// RestoreDefault is true when the plan leaves the default as it is, so a script that drops it
	// to change the column must make it again.
	RestoreDefault bool
	// Referenced is true when a foreign key, of this table or another, references the column.
	Referenced bool
}

// Any reports whether anything uses the column.
func (d Dependents) Any() bool {
	return d.PrimaryKey || len(d.Uniques)+len(d.Indexes)+len(d.Checks)+len(d.ForeignKeys)+len(d.Computed) > 0 ||
		d.Default != "" || d.Referenced
}

// Plan works out how to bring table current to desired. referenced holds the columns of current
// that foreign keys reference, from any table of its database.
func Plan(desired, current model.Table, opts Options, referenced map[string]bool) TablePlan {
	var p TablePlan
	current = p.renameColumns(desired, current)
	// A column with a feature the model does not keep, such as MySQL's ON UPDATE, is never
	// restated: the statement would drop the feature.
	extras := columnsWithExtras(current)
	// handled marks the column differences, by column and attribute, the plan already covers.
	handled := map[[2]string]bool{}
	p.setDefaults(desired, current, extras, handled)
	p.alterColumns(desired, current, extras, handled, referenced)

	want := wantedObjects(desired)
	currentIndexes := map[string]model.Index{}
	for _, ix := range current.Indexes {
		currentIndexes[ix.Name] = ix
	}
	r := Compare(model.Database{Tables: []model.Table{desired}}, model.Database{Tables: []model.Table{current}}, opts)
	for _, d := range r.Differences {
		if d.Kind == "unsupported features" {
			// The features themselves are not created or dropped here, but a person should know.
			p.Manual = append(p.Manual, d)
			continue
		}
		if d.Note || (d.Kind == "column" && handled[[2]string{d.Name, d.Attr}]) {
			continue
		}
		if !p.add(d, want, currentIndexes) {
			p.Manual = append(p.Manual, d)
		}
	}
	// Renames come first in a script, so dependents are dropped and made again by their new names.
	for col, dep := range p.Dependents {
		p.Dependents[col] = dep.renamed(p.RenameObjects)
	}
	return p
}

// renameColumns plans the renames desired asks for with was:, where current still has the old
// name and not the new, and returns current with them made.
func (p *TablePlan) renameColumns(desired, current model.Table) model.Table {
	have := map[string]bool{}
	for _, c := range current.Columns {
		have[c.Name] = true
	}
	for _, c := range desired.Columns {
		if c.Was != "" && have[c.Was] && !have[c.Name] {
			p.Renames = append(p.Renames, [2]string{c.Was, c.Name})
			current = renameColumn(current, c.Was, c.Name)
			delete(have, c.Was)
			have[c.Name] = true
		}
	}
	return current
}

// setDefaults plans a new default for each column both tables have whose default differs. Identity
// and computed columns are left alone.
func (p *TablePlan) setDefaults(desired, current model.Table, extras map[string]bool, handled map[[2]string]bool) {
	currentCols := map[string]model.Column{}
	for _, c := range current.Columns {
		currentCols[c.Name] = c
	}
	for _, d := range desired.Columns {
		c, ok := currentCols[d.Name]
		if !ok || extras[d.Name] || normExpr(c.Default) == normExpr(d.Default) || c.Identity != nil || d.Identity != nil ||
			c.Computed != "" || d.Computed != "" {
			continue
		}
		c.Default = d.Default
		p.SetDefaults = append(p.SetDefaults, c)
		handled[[2]string{d.Name, "default"}] = true
	}
}

// alterColumns plans the column changes that keep every value, with what uses each column.
func (p *TablePlan) alterColumns(desired, current model.Table, extras map[string]bool, handled map[[2]string]bool, referenced map[string]bool) {
	for _, c := range safeChanges(desired, current) {
		if extras[c.Name] {
			continue
		}
		p.AlterColumns = append(p.AlterColumns, c)
		handled[[2]string{c.Name, "type"}] = true
		handled[[2]string{c.Name, "nullable"}] = true
		dep := dependentsOf(current, c.Name, referenced)
		dep.RestoreDefault = dep.Default != "" && !handled[[2]string{c.Name, "default"}]
		if dep.Any() {
			if p.Dependents == nil {
				p.Dependents = map[string]Dependents{}
			}
			p.Dependents[c.Name] = dep
		}
	}
}

// wanted holds what the desired table defines, looked up the way differences name it: columns
// and indexes by name, the rest by their description.
type wanted struct {
	columns     map[string]model.Column
	indexes     map[string]model.Index
	foreignKeys map[string]model.ForeignKey
	uniques     map[string]model.Key
	checks      map[string]model.Check
}

func wantedObjects(desired model.Table) wanted {
	w := wanted{
		columns: map[string]model.Column{}, indexes: map[string]model.Index{},
		foreignKeys: map[string]model.ForeignKey{}, uniques: map[string]model.Key{}, checks: map[string]model.Check{},
	}
	for _, c := range desired.Columns {
		w.columns[c.Name] = c
	}
	for _, ix := range desired.Indexes {
		if ix.Name != "" {
			w.indexes[ix.Name] = ix
		}
	}
	for i, it := range fkItems(desired) {
		w.foreignKeys[it.desc] = desired.ForeignKeys[i]
	}
	for i, it := range uniqueItems(desired.Uniques) {
		w.uniques[it.desc] = desired.Uniques[i]
	}
	for i, it := range checkItems(desired.Checks) {
		w.checks[it.desc] = desired.Checks[i]
	}
	return w
}

// add plans the statement for one difference, when it is one a script can make safely: a
// renamed key, index or constraint, a changed index, or a new column, foreign key, unique
// constraint, check or index. It reports false for anything else, which stays with a person.
func (p *TablePlan) add(d Difference, want wanted, currentIndexes map[string]model.Index) bool {
	added := d.A != "" && d.B == ""
	switch {
	case d.Attr == "name" && d.Kind != "column":
		p.RenameObjects = append(p.RenameObjects, ObjectRename{Kind: d.Kind, From: d.B, To: d.A})
		return true
	case d.Kind == "index" && d.Attr == "" && d.A != "" && d.B != "":
		if ix, ok := want.indexes[d.Name]; ok && currentIndexes[d.Name].Clustered == ix.Clustered {
			p.ChangeIndexes = append(p.ChangeIndexes, ix)
			return true
		}
	case added && d.Kind == "column" && d.Attr == "":
		if c, ok := want.columns[d.Name]; ok {
			p.AddColumns = append(p.AddColumns, c)
			return true
		}
	case added && d.Kind == "foreign key":
		if fk, ok := want.foreignKeys[d.A]; ok {
			p.AddForeignKeys = append(p.AddForeignKeys, fk)
			return true
		}
	case added && d.Kind == "unique":
		if u, ok := want.uniques[d.A]; ok {
			p.AddUniques = append(p.AddUniques, u)
			return true
		}
	case added && d.Kind == "check":
		if ck, ok := want.checks[d.A]; ok {
			p.AddChecks = append(p.AddChecks, ck)
			return true
		}
	case added && d.Kind == "index":
		if ix, ok := want.indexes[d.Name]; ok && d.Name != "" {
			p.AddIndexes = append(p.AddIndexes, ix)
			return true
		}
	}
	return false
}

// dependentsOf finds what in table t uses column col.
func dependentsOf(t model.Table, col string, referenced map[string]bool) Dependents {
	d := Dependents{Referenced: referenced[col]}
	uses := func(e string) bool {
		for _, w := range nameWord.FindAllString(normExpr(e), -1) {
			if w == strings.ToLower(col) {
				return true
			}
		}
		return false
	}
	d.PrimaryKey = t.PrimaryKey != nil && slices.Contains(t.PrimaryKey.Columns, col)
	for _, u := range t.Uniques {
		if slices.Contains(u.Columns, col) {
			d.Uniques = append(d.Uniques, u)
		}
	}
	for _, ix := range t.Indexes {
		in := slices.Contains(ix.Include, col) || uses(ix.Filter)
		for _, c := range ix.Columns {
			in = in || c.Name == col
		}
		if in {
			d.Indexes = append(d.Indexes, ix)
		}
	}
	for _, ck := range t.Checks {
		if ck.Column == col || uses(ck.Expression) {
			d.Checks = append(d.Checks, ck)
		}
	}
	for _, fk := range t.ForeignKeys {
		if slices.Contains(fk.Columns, col) {
			d.ForeignKeys = append(d.ForeignKeys, fk)
		}
		if fk.RefTable == t.Name && (fk.RefSchema == t.Schema || fk.RefSchema == "") && slices.Contains(fk.RefColumns, col) {
			d.Referenced = true
		}
	}
	for _, c := range t.Columns {
		if c.Name == col {
			d.Default, d.DefaultName = c.Default, c.DefaultName
		} else if c.Computed != "" && uses(c.Computed) {
			d.Computed = append(d.Computed, c.Name)
		}
	}
	return d
}

// renamed gives the dependents the names the renames give them.
func (d Dependents) renamed(renames []ObjectRename) Dependents {
	to := func(kind string, n model.Name) model.Name {
		for _, r := range renames {
			if r.Kind == kind && r.From == n.Name {
				n.Name = r.To
			}
		}
		return n
	}
	d.Uniques = slices.Clone(d.Uniques)
	for i := range d.Uniques {
		d.Uniques[i].Name = to("unique", d.Uniques[i].Name)
	}
	d.Checks = slices.Clone(d.Checks)
	for i := range d.Checks {
		d.Checks[i].Name = to("check", d.Checks[i].Name)
	}
	d.ForeignKeys = slices.Clone(d.ForeignKeys)
	for i := range d.ForeignKeys {
		d.ForeignKeys[i].Name = to("foreign key", d.ForeignKeys[i].Name)
	}
	d.Indexes = slices.Clone(d.Indexes)
	for i := range d.Indexes {
		d.Indexes[i].Name = to("index", model.Name{Name: d.Indexes[i].Name}).Name
	}
	return d
}

// isWordByte reports whether c can be part of a bare name, in any letter case.
func isWordByte(c byte) bool {
	return c == '_' || c == '$' || c == '#' || c == '@' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' ||
		c >= '0' && c <= '9' || c >= 0x80
}

// columnsWithExtras are the columns that an entry of the table's unsupported features names.
func columnsWithExtras(t model.Table) map[string]bool {
	out := map[string]bool{}
	for _, u := range t.Unsupported {
		for _, c := range t.Columns {
			if strings.HasPrefix(u, "column "+c.Name+" ") || strings.HasPrefix(u, "column "+c.Name+":") {
				out[c.Name] = true
			}
		}
	}
	return out
}

// renameColumn returns a copy of the table with a column renamed everywhere it is named,
// expressions included.
func renameColumn(t model.Table, from, to string) model.Table {
	rename := func(names []string) []string {
		out := append([]string(nil), names...)
		for i, n := range out {
			if n == from {
				out[i] = to
			}
		}
		return out
	}
	expr := func(e string) string { return renameInExpr(e, from, to) }
	t.Columns = append([]model.Column(nil), t.Columns...)
	for i := range t.Columns {
		if t.Columns[i].Name == from {
			t.Columns[i].Name = to
		}
		t.Columns[i].Computed = expr(t.Columns[i].Computed)
	}
	if t.PrimaryKey != nil {
		pk := *t.PrimaryKey
		pk.Columns = rename(pk.Columns)
		t.PrimaryKey = &pk
	}
	t.Uniques = append([]model.Key(nil), t.Uniques...)
	for i := range t.Uniques {
		t.Uniques[i].Columns = rename(t.Uniques[i].Columns)
	}
	t.ForeignKeys = append([]model.ForeignKey(nil), t.ForeignKeys...)
	for i := range t.ForeignKeys {
		fk := &t.ForeignKeys[i]
		fk.Columns = rename(fk.Columns)
		if fk.RefTable == t.Name && (fk.RefSchema == t.Schema || fk.RefSchema == "") {
			fk.RefColumns = rename(fk.RefColumns)
		}
	}
	t.Indexes = append([]model.Index(nil), t.Indexes...)
	for i, ix := range t.Indexes {
		ix.Columns = append([]model.IndexColumn(nil), ix.Columns...)
		for j := range ix.Columns {
			if ix.Columns[j].Name == from {
				ix.Columns[j].Name = to
			}
		}
		ix.Include = rename(ix.Include)
		ix.Filter = expr(ix.Filter)
		t.Indexes[i] = ix
	}
	t.Checks = append([]model.Check(nil), t.Checks...)
	for i := range t.Checks {
		if t.Checks[i].Column == from {
			t.Checks[i].Column = to
		}
		t.Checks[i].Expression = expr(t.Checks[i].Expression)
	}
	return t
}

// renameInExpr renames a column wherever an expression names it, bare, in brackets, in
// backticks or in double quotes, leaving string literals alone. Names match without regard to
// letter case.
func renameInExpr(e, from, to string) string {
	if e == "" {
		return e
	}
	var b strings.Builder
	for i := 0; i < len(e); {
		ch := e[i]
		switch {
		case ch == '\'':
			j := i + 1
			for j < len(e) {
				if e[j] == '\'' {
					if j+1 < len(e) && e[j+1] == '\'' {
						j += 2
						continue
					}
					break
				}
				j++
			}
			end := min(j+1, len(e))
			b.WriteString(e[i:end])
			i = end
		case ch == '[' || ch == '`' || ch == '"':
			closer := map[byte]byte{'[': ']', '`': '`', '"': '"'}[ch]
			j := i + 1
			var name strings.Builder
			for j < len(e) {
				if e[j] == closer {
					if j+1 < len(e) && e[j+1] == closer {
						name.WriteByte(closer)
						j += 2
						continue
					}
					break
				}
				name.WriteByte(e[j])
				j++
			}
			end := min(j+1, len(e))
			if strings.EqualFold(name.String(), from) {
				q := string(closer)
				b.WriteString(string(ch) + strings.ReplaceAll(to, q, q+q) + q)
			} else {
				b.WriteString(e[i:end])
			}
			i = end
		case isWordByte(ch) && (i == 0 || !isWordByte(e[i-1])):
			j := i
			for j < len(e) && isWordByte(e[j]) {
				j++
			}
			if strings.EqualFold(e[i:j], from) {
				b.WriteString(to)
			} else {
				b.WriteString(e[i:j])
			}
			i = j
		default:
			b.WriteByte(ch)
			i++
		}
	}
	return b.String()
}

// safeChanges lists the desired columns whose only differences from current are a wider type or
// allowing nulls.
func safeChanges(desired, current model.Table) []model.Column {
	have := map[string]model.Column{}
	for _, c := range current.Columns {
		have[c.Name] = c
	}
	var out []model.Column
	for _, d := range desired.Columns {
		c, ok := have[d.Name]
		if !ok || c.Identity != nil || d.Identity != nil ||
			c.Computed != "" || d.Computed != "" || c.Collation != d.Collation {
			continue
		}
		typeOK := sameType(d.Type, c.Type) || wider(d.Type, c.Type)
		nullOK := d.Nullable == c.Nullable || d.Nullable
		changed := !sameType(d.Type, c.Type) || d.Nullable != c.Nullable
		if typeOK && nullOK && changed {
			if sameType(d.Type, c.Type) {
				// The type stays as it is: a bare type or `any` would otherwise restate it with
				// another size or kind of string.
				d.Type = c.Type
			}
			d.NativeCollation = c.NativeCollation
			out = append(out, d)
		}
	}
	return out
}

// nameWord is a name as it appears in a normalized expression.
var nameWord = regexp.MustCompile(`[\p{L}_][\p{L}\p{N}_$#@]*`)

// widerInts orders the integer types by size.
var widerInts = map[string]int{"sqlserver:tinyint": 1, "mysql:tinyint": 1, "smallint": 2, "mysql:mediumint": 3, "int": 4, "bigint": 8}

// wider reports whether type a holds every value type b holds, and more.
func wider(a, b string) bool {
	if wa, wb := widerInts[a], widerInts[b]; wa > 0 && wb > 0 {
		return wa > wb
	}
	ma, mb := sizeRE.FindStringSubmatch(a), sizeRE.FindStringSubmatch(b)
	if ma == nil || mb == nil || ma[1] != mb[1] || ma[4] != mb[4] || ma[2] == "" || mb[2] == "" {
		return false
	}
	switch ma[1] {
	// Fixed-length types are left out: a longer one pads every value it holds.
	case "string", "binary", "sqlserver:varchar":
		if ma[3] == "max" {
			return mb[3] != "max"
		}
		na, ea := strconv.Atoi(ma[3])
		nb, eb := strconv.Atoi(mb[3])
		return ea == nil && eb == nil && na > nb
	case "decimal":
		pa, sa, okA := precisionScale(ma[3])
		pb, sb, okB := precisionScale(mb[3])
		return okA && okB && sa >= sb && pa-sa >= pb-sb && (pa != pb || sa != sb)
	}
	return false
}

func precisionScale(s string) (int, int, bool) {
	p, sc, _ := strings.Cut(s, ",")
	pi, err1 := strconv.Atoi(strings.TrimSpace(p))
	si := 0
	var err2 error
	if sc != "" {
		si, err2 = strconv.Atoi(strings.TrimSpace(sc))
	}
	return pi, si, err1 == nil && err2 == nil
}

// ObjectRename renames a key, index or constraint.
type ObjectRename struct {
	// Kind is primary key, unique, foreign key, check or index.
	Kind     string
	From, To string
}
