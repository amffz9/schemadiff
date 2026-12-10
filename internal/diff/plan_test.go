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
