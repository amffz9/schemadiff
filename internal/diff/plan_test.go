package diff

import (
	"testing"

	"github.com/amffz9/schemadiff/internal/model"
)

func TestPlan(t *testing.T) {
	current := model.Table{Schema: "dbo", Name: "Orders",
		Columns: []model.Column{{Name: "id", Type: "int"}, {Name: "old", Type: "int", Nullable: true}, {Name: "total", Type: "decimal(10,2)"}},
		Indexes: []model.Index{{Name: "IX_gone", Columns: []model.IndexColumn{{Name: "old"}}}},
	}
	desired := model.Table{Schema: "dbo", Name: "Orders",
		Columns: []model.Column{{Name: "id", Type: "int"}, {Name: "total", Type: "decimal(19,4)"}, {Name: "note", Type: "string(50)", Nullable: true}},
		Indexes: []model.Index{{Name: "IX_total", Columns: []model.IndexColumn{{Name: "total"}}}},
	}
	p := Plan(desired, current, Options{})
	if len(p.AddColumns) != 1 || p.AddColumns[0].Name != "note" {
		t.Errorf("add columns = %+v", p.AddColumns)
	}
	if len(p.AddIndexes) != 1 || p.AddIndexes[0].Name != "IX_total" {
		t.Errorf("add indexes = %+v", p.AddIndexes)
	}
	// The changed type, the dropped column and the dropped index are left for a person.
	var manual []string
	for _, d := range p.Manual {
		manual = append(manual, d.What)
	}
	want := map[string]bool{"column total type": true, "column old": true, "index IX_gone": true}
	if len(manual) != len(want) {
		t.Fatalf("manual = %v", manual)
	}
	for _, m := range manual {
		if !want[m] {
			t.Errorf("unexpected manual step %q", m)
		}
	}
}

func TestPlanRename(t *testing.T) {
	current := model.Table{Name: "T",
		Columns: []model.Column{{Name: "id", Type: "int"}, {Name: "placed", Type: "date"}},
		Indexes: []model.Index{{Name: "IX_placed", Columns: []model.IndexColumn{{Name: "placed"}}}},
	}
	desired := model.Table{Name: "T",
		Columns: []model.Column{{Name: "id", Type: "int"}, {Name: "placed_on", Type: "date", Was: "placed"}},
		Indexes: []model.Index{{Name: "IX_placed", Columns: []model.IndexColumn{{Name: "placed_on"}}}},
	}
	p := Plan(desired, current, Options{})
	if len(p.Renames) != 1 || p.Renames[0] != [2]string{"placed", "placed_on"} {
		t.Errorf("renames = %v", p.Renames)
	}
	if len(p.AddColumns)+len(p.AddIndexes)+len(p.Manual) != 0 {
		t.Errorf("after the rename nothing should be left: %+v", p)
	}
	if current.Columns[1].Name != "placed" || current.Indexes[0].Columns[0].Name != "placed" {
		t.Error("Plan changed the table it was given")
	}
	// Once renamed, was no longer applies.
	if p := Plan(desired, renameColumn(current, "placed", "placed_on"), Options{}); len(p.Renames) != 0 {
		t.Errorf("renamed twice: %v", p.Renames)
	}
}
