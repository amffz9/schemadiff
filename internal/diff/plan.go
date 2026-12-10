package diff

import "github.com/amffz9/schemadiff/internal/model"

// TablePlan is what it takes to bring a table that exists from current to desired: the steps
// that are safe to write as SQL, and the differences left for a person.
type TablePlan struct {
	AddColumns []model.Column
	AddIndexes []model.Index
	// Manual lists every other difference. Nothing that drops or changes data is ever planned.
	Manual []Difference
}

// Plan works out how to bring table current to desired.
func Plan(desired, current model.Table, opts Options) TablePlan {
	var p TablePlan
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
