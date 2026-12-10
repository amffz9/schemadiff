// Package diff compares two databases read into the model and lists what differs.
package diff

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/amffz9/schemadiff/internal/model"
)

// Options changes how two databases are compared.
type Options struct {
	// DeclaredA and DeclaredB mark a side as a written schema, which declares only some of a
	// database's tables: tables only the other side has are then skipped and counted.
	DeclaredA, DeclaredB bool
	// IgnoreNames compares keys, indexes and constraints by their definition alone.
	IgnoreNames bool
	// StrictOrder makes a different column order a difference rather than a note.
	StrictOrder bool
}

// Difference is one thing that differs between the two sides, A and B.
type Difference struct {
	Table string `json:"table"`
	What  string `json:"what"`
	// A and B describe each side; empty means the side does not have it.
	A string `json:"a,omitempty"`
	B string `json:"b,omitempty"`
	// Note is true for something worth knowing that is not a difference, such as a possible rename.
	Note bool `json:"note,omitempty"`
}

// Result is the outcome of comparing two databases.
type Result struct {
	Differences []Difference
	// Skipped lists the tables skipped because a written schema does not declare them.
	Skipped []string
}

// Compare compares database a with database b.
func Compare(a, b model.Database, opts Options) Result {
	var r Result
	at, bt := tablesByName(a), tablesByName(b)
	for _, name := range sortedKeys(at, bt) {
		ta, inA := at[name]
		tb, inB := bt[name]
		switch {
		case inA && inB:
			r.Differences = append(r.Differences, compareTables(name, ta, tb, opts)...)
		case inA && opts.DeclaredB, inB && opts.DeclaredA:
			r.Skipped = append(r.Skipped, name)
		case inA:
			r.Differences = append(r.Differences, Difference{Table: name, What: "table", A: "present"})
		default:
			r.Differences = append(r.Differences, Difference{Table: name, What: "table", B: "present"})
		}
	}
	return r
}

func tableName(t model.Table) string {
	if t.Schema == "" {
		return t.Name
	}
	return t.Schema + "." + t.Name
}

func tablesByName(db model.Database) map[string]model.Table {
	m := map[string]model.Table{}
	for _, t := range db.Tables {
		m[tableName(t)] = t
	}
	return m
}

func sortedKeys[V any](maps ...map[string]V) []string {
	seen := map[string]bool{}
	var keys []string
	for _, m := range maps {
		for k := range m {
			if !seen[k] {
				seen[k] = true
				keys = append(keys, k)
			}
		}
	}
	sort.Strings(keys)
	return keys
}

func compareTables(name string, a, b model.Table, opts Options) []Difference {
	var ds []Difference
	diff := func(what, va, vb string) {
		if va != vb {
			ds = append(ds, Difference{Table: name, What: what, A: va, B: vb})
		}
	}

	// Columns, by name.
	ac, bc := map[string]model.Column{}, map[string]model.Column{}
	for _, c := range a.Columns {
		ac[c.Name] = c
	}
	for _, c := range b.Columns {
		bc[c.Name] = c
	}
	var onlyA, onlyB []model.Column
	for _, c := range a.Columns {
		other, ok := bc[c.Name]
		if !ok {
			onlyA = append(onlyA, c)
			continue
		}
		col := "column " + c.Name
		if !sameType(c.Type, other.Type) {
			diff(col+" type", c.Type, other.Type)
		}
		diff(col+" nullable", yesNo(c.Nullable), yesNo(other.Nullable))
		diff(col+" identity", identity(c.Identity), identity(other.Identity))
		if normExpr(c.Default) != normExpr(other.Default) {
			diff(col+" default", c.Default, other.Default)
		}
		diff(col+" collation", c.Collation, other.Collation)
		if normExpr(c.Computed) != normExpr(other.Computed) {
			diff(col+" computed", c.Computed, other.Computed)
		}
		diff(col+" persisted", yesNo(c.Persisted), yesNo(other.Persisted))
	}
	for _, c := range b.Columns {
		if _, ok := ac[c.Name]; !ok {
			onlyB = append(onlyB, c)
		}
	}
	for _, c := range onlyA {
		ds = append(ds, Difference{Table: name, What: "column " + c.Name, A: c.Type})
	}
	for _, c := range onlyB {
		ds = append(ds, Difference{Table: name, What: "column " + c.Name, B: c.Type})
	}
	for _, ca := range onlyA {
		for _, cb := range onlyB {
			if sameType(ca.Type, cb.Type) {
				ds = append(ds, Difference{Table: name, What: "possible rename",
					A: "column " + ca.Name, B: "column " + cb.Name, Note: true})
			}
		}
	}
	if oa, ob := commonOrder(a.Columns, bc), commonOrder(b.Columns, ac); oa != ob {
		ds = append(ds, Difference{Table: name, What: "column order", A: oa, B: ob, Note: !opts.StrictOrder})
	}

	// Keys, indexes and constraints, each described in one line and matched by name where both
	// sides name it, otherwise by that description.
	ds = append(ds, compareItems(name, "primary key", keyItems(a.PrimaryKey), keyItems(b.PrimaryKey), opts)...)
	ds = append(ds, compareItems(name, "unique", uniqueItems(a.Uniques), uniqueItems(b.Uniques), opts)...)
	ds = append(ds, compareItems(name, "foreign key", fkItems(a), fkItems(b), opts)...)
	ds = append(ds, compareItems(name, "check", checkItems(a.Checks), checkItems(b.Checks), opts)...)
	ds = append(ds, compareItems(name, "index", indexItems(a.Indexes), indexItems(b.Indexes), opts)...)

	ua, ub := strings.Join(a.Unsupported, "; "), strings.Join(b.Unsupported, "; ")
	if ua != ub {
		ds = append(ds, Difference{Table: name, What: "unsupported features", A: ua, B: ub, Note: true})
	}
	return ds
}

// commonOrder lists, in table order, the columns that the other side also has.
func commonOrder(cols []model.Column, other map[string]model.Column) string {
	var names []string
	for _, c := range cols {
		if _, ok := other[c.Name]; ok {
			names = append(names, c.Name)
		}
	}
	return strings.Join(names, ", ")
}

// item is a key, index or constraint: its name, if anyone gave it one, and a description that
// is equal on both sides when the definitions match.
type item struct {
	name string
	desc string
}

func compareItems(table, kind string, a, b []item, opts Options) []Difference {
	var ds []Difference
	usedB := make([]bool, len(b))
	var restA []item
	// Named on both sides: match by name.
	for _, ia := range a {
		j := -1
		if ia.name != "" && !opts.IgnoreNames {
			for k, ib := range b {
				if !usedB[k] && ib.name == ia.name {
					j = k
					break
				}
			}
		}
		if j < 0 {
			restA = append(restA, ia)
			continue
		}
		usedB[j] = true
		if ia.desc != b[j].desc {
			ds = append(ds, Difference{Table: table, What: kind + " " + ia.name, A: ia.desc, B: b[j].desc})
		}
	}
	// The rest: match by definition.
	var onlyA []item
	for _, ia := range restA {
		j := -1
		for k, ib := range b {
			if !usedB[k] && ib.desc == ia.desc {
				j = k
				break
			}
		}
		if j < 0 {
			onlyA = append(onlyA, ia)
			continue
		}
		usedB[j] = true
		if !opts.IgnoreNames && ia.name != "" && b[j].name != "" && ia.name != b[j].name {
			ds = append(ds, Difference{Table: table, What: kind + " name", A: ia.name, B: b[j].name})
		}
	}
	label := func(i item) string {
		if i.name != "" {
			return kind + " " + i.name
		}
		return kind
	}
	for _, ia := range onlyA {
		ds = append(ds, Difference{Table: table, What: label(ia), A: ia.desc})
	}
	for k, ib := range b {
		if !usedB[k] {
			ds = append(ds, Difference{Table: table, What: label(ib), B: ib.desc})
		}
	}
	return ds
}

func name(n model.Name) string {
	if n.Generated {
		return ""
	}
	return n.Name
}

func keyItems(k *model.Key) []item {
	if k == nil {
		return nil
	}
	return []item{{name(k.Name), keyDesc(*k)}}
}

func keyDesc(k model.Key) string {
	d := "(" + strings.Join(k.Columns, ", ") + ")"
	if k.Clustered {
		d += " clustered"
	}
	return d
}

func uniqueItems(ks []model.Key) []item {
	var items []item
	for _, k := range ks {
		items = append(items, item{name(k.Name), keyDesc(k)})
	}
	return items
}

func fkItems(t model.Table) []item {
	var items []item
	for _, fk := range t.ForeignKeys {
		d := fmt.Sprintf("(%s) -> %s.%s(%s)", strings.Join(fk.Columns, ", "), fk.RefSchema, fk.RefTable,
			strings.Join(fk.RefColumns, ", "))
		if fk.OnDelete != "no action" {
			d += " on delete " + fk.OnDelete
		}
		if fk.OnUpdate != "no action" {
			d += " on update " + fk.OnUpdate
		}
		if fk.Disabled {
			d += " disabled"
		}
		items = append(items, item{name(fk.Name), d})
	}
	return items
}

func checkItems(cs []model.Check) []item {
	var items []item
	for _, c := range cs {
		d := normExpr(c.Expression)
		if c.Disabled {
			d += " disabled"
		}
		items = append(items, item{name(c.Name), d})
	}
	return items
}

func indexItems(ix []model.Index) []item {
	var items []item
	for _, i := range ix {
		var cols []string
		for _, c := range i.Columns {
			if c.Descending {
				cols = append(cols, c.Name+" desc")
			} else {
				cols = append(cols, c.Name)
			}
		}
		d := "(" + strings.Join(cols, ", ") + ")"
		if i.Unique {
			d += " unique"
		}
		if i.Clustered {
			d += " clustered"
		}
		if len(i.Include) > 0 {
			d += " include (" + strings.Join(i.Include, ", ") + ")"
		}
		if i.Filter != "" {
			d += " where " + normExpr(i.Filter)
		}
		items = append(items, item{i.Name, d})
	}
	return items
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func identity(id *model.Identity) string {
	if id == nil {
		return "no"
	}
	return fmt.Sprintf("(%s,%s)", id.Seed, id.Increment)
}

// synonyms are types that are the same type under two names.
var synonyms = map[string]string{"sqlserver:numeric": "decimal"}

var sizeRE = regexp.MustCompile(`^([a-z:_0-9]+)(\(([^)]*)\))?(.*)$`)

// sameType reports whether two YAML types match. A type without a size matches the same type of
// any size, and a type's synonym matches it.
func sameType(a, b string) bool {
	if a == b {
		return true
	}
	ma, mb := sizeRE.FindStringSubmatch(a), sizeRE.FindStringSubmatch(b)
	if ma == nil || mb == nil {
		return false
	}
	base := func(s string) string {
		if t, ok := synonyms[s]; ok {
			return t
		}
		return s
	}
	if base(ma[1]) != base(mb[1]) || strings.TrimSpace(ma[4]) != strings.TrimSpace(mb[4]) {
		return false
	}
	return ma[2] == "" || mb[2] == "" || ma[3] == mb[3]
}

var (
	spaces      = regexp.MustCompile(`\s+`)
	bracketed   = regexp.MustCompile(`\[([^\]]*)\]`)
	numberParen = regexp.MustCompile(`\((-?[0-9.]+)\)`)
	unicodeStr  = regexp.MustCompile(`(^|[^a-z0-9_])n'`)
	nowCalls    = regexp.MustCompile(`^(getdate\(\)|sysdatetime\(\)|current_timestamp(\([0-6]?\))?|now\([0-6]?\))$`)
)

// normExpr puts an expression in a form where two ways of writing the same thing are equal:
// lower case, no spaces, no brackets around names or numbers or the whole, N'x' as 'x', the
// engine's current time as now, and true and false as 1 and 0.
func normExpr(e string) string {
	e = strings.ToLower(strings.TrimSpace(e))
	e = bracketed.ReplaceAllString(e, "$1")
	e = unicodeStr.ReplaceAllString(e, "$1'")
	e = spaces.ReplaceAllString(e, "")
	for inner := stripOuter(e); inner != e; inner = stripOuter(e) {
		e = inner
	}
	if nowCalls.MatchString(e) {
		return "now"
	}
	for {
		next := numberParen.ReplaceAllString(stripOuter(e), "$1")
		if next == e {
			break
		}
		e = next
	}
	switch {
	case e == "true":
		return "1"
	case e == "false":
		return "0"
	}
	return e
}

// stripOuter removes one pair of brackets around a whole expression.
func stripOuter(e string) string {
	if len(e) < 2 || e[0] != '(' || e[len(e)-1] != ')' {
		return e
	}
	depth, quoted := 0, false
	for i := 0; i < len(e); i++ {
		switch c := e[i]; {
		case quoted:
			quoted = c != '\''
		case c == '\'':
			quoted = true
		case c == '(':
			depth++
		case c == ')':
			depth--
			if depth == 0 && i < len(e)-1 {
				return e
			}
		}
	}
	return e[1 : len(e)-1]
}
