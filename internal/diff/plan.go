package diff

import "github.com/amffz9/schemadiff/internal/model"

// TablePlan is what it takes to bring a table that exists from current to desired: the steps
// that are safe to write as SQL, and the differences left for a person.
type TablePlan struct {
	// Renames are [old, new] column names, from the columns a written schema marks with was.
	Renames    [][2]string
	AddColumns []model.Column
	AddIndexes []model.Index
	// Manual lists every other difference. Nothing that drops or changes data is ever planned.
	Manual []Difference
}

// Plan works out how to bring table current to desired.
func Plan(desired, current model.Table, opts Options) TablePlan {
	var p TablePlan
	have := map[string]bool{}
	for _, c := range current.Columns {
		have[c.Name] = true
	}
	for _, c := range desired.Columns {
		if c.Was != "" && have[c.Was] && !have[c.Name] {
			p.Renames = append(p.Renames, [2]string{c.Was, c.Name})
			current = renameColumn(current, c.Was, c.Name)
		}
	}
	cols := map[string]model.Column{}
	for _, c := range desired.Columns {
		cols["column "+c.Name] = c
	}
	indexes := map[string]model.Index{}
	for _, ix := range desired.Indexes {
		if ix.Name != "" {
			indexes["index "+ix.Name] = ix
		}
	}
	r := Compare(model.Database{Tables: []model.Table{desired}}, model.Database{Tables: []model.Table{current}}, opts)
	for _, d := range r.Differences {
		if d.Note {
			continue
		}
		if d.A != "" && d.B == "" {
			if c, ok := cols[d.What]; ok {
				p.AddColumns = append(p.AddColumns, c)
				continue
			}
			if ix, ok := indexes[d.What]; ok {
				p.AddIndexes = append(p.AddIndexes, ix)
				continue
			}
		}
		p.Manual = append(p.Manual, d)
	}
	return p
}

// renameColumn returns a copy of the table with a column renamed everywhere it is named.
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
	t.Columns = append([]model.Column(nil), t.Columns...)
	for i := range t.Columns {
		if t.Columns[i].Name == from {
			t.Columns[i].Name = to
		}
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
		t.ForeignKeys[i].Columns = rename(t.ForeignKeys[i].Columns)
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
		t.Indexes[i] = ix
	}
	t.Checks = append([]model.Check(nil), t.Checks...)
	for i := range t.Checks {
		if t.Checks[i].Column == from {
			t.Checks[i].Column = to
		}
	}
	return t
}
