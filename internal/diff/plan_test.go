package diff

import (
	"strings"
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
	if len(p.AlterColumns) != 1 || p.AlterColumns[0].Name != "total" {
		t.Errorf("alter columns = %+v; want total, which only widens", p.AlterColumns)
	}
	// The dropped column and the dropped index are left for a person.
	var manual []string
	for _, d := range p.Manual {
		manual = append(manual, d.What)
	}
	want := map[string]bool{"column old": true, "index IX_gone": true}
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

func TestPlanWidens(t *testing.T) {
	current := model.Table{Name: "T", Columns: []model.Column{
		{Name: "id", Type: "int"},
		{Name: "note", Type: "string(50)"},
		{Name: "total", Type: "decimal(10,2)", Nullable: true},
		{Name: "code", Type: "string(20)"},
		{Name: "qty", Type: "int"},
		{Name: "small", Type: "string(50)"},
	},
		Indexes: []model.Index{{Name: "IX_code", Columns: []model.IndexColumn{{Name: "code"}}}},
	}
	desired := model.Table{Name: "T", Columns: []model.Column{
		{Name: "id", Type: "int"},
		{Name: "note", Type: "string(max)", Nullable: true},    // wider and nullable: safe
		{Name: "total", Type: "decimal(19,4)", Nullable: true}, // wider: safe
		{Name: "code", Type: "string(40)"},                     // indexed: manual
		{Name: "qty", Type: "bigint"},                          // wider: safe
		{Name: "small", Type: "string(30)"},                    // narrower: manual
	},
		Indexes: []model.Index{{Name: "IX_code", Columns: []model.IndexColumn{{Name: "code"}}}},
	}
	p := Plan(desired, current, Options{})
	var altered []string
	for _, c := range p.AlterColumns {
		altered = append(altered, c.Name)
	}
	if got := strings.Join(altered, ","); got != "note,total,qty" {
		t.Errorf("altered = %s, want note,total,qty", got)
	}
	var manual []string
	for _, d := range p.Manual {
		manual = append(manual, d.What)
	}
	if got := strings.Join(manual, ","); got != "column code type,column small type" {
		t.Errorf("manual = %s", got)
	}
}

func TestPlanAddsForeignKeys(t *testing.T) {
	current := model.Table{Name: "T", Columns: []model.Column{{Name: "a", Type: "int"}}}
	desired := current
	desired.ForeignKeys = []model.ForeignKey{{Name: model.Name{Generated: true}, Columns: []string{"a"},
		RefTable: "U", RefColumns: []string{"id"}, OnDelete: "no action", OnUpdate: "no action"}}
	p := Plan(desired, current, Options{})
	if len(p.AddForeignKeys) != 1 || len(p.Manual) != 0 {
		t.Errorf("plan = %+v", p)
	}
}

func TestPlanAddsConstraints(t *testing.T) {
	current := model.Table{Name: "T", Columns: []model.Column{{Name: "a", Type: "int"}, {Name: "b", Type: "int"}}}
	desired := current
	desired.Uniques = []model.Key{{Name: model.Name{Name: "UQ_T_b"}, Columns: []string{"b"}}}
	desired.Checks = []model.Check{{Name: model.Name{Generated: true}, Expression: "a > 0"}}
	p := Plan(desired, current, Options{})
	if len(p.AddUniques) != 1 || len(p.AddChecks) != 1 || len(p.Manual) != 0 {
		t.Errorf("plan = %+v", p)
	}
}

func TestPlanCheckDependsOnWholeNames(t *testing.T) {
	current := model.Table{Name: "T",
		Columns: []model.Column{{Name: "qty", Type: "int"}, {Name: "max_qty", Type: "int"}},
		Checks:  []model.Check{{Name: model.Name{Generated: true}, Expression: "([max_qty]>(0))"}},
	}
	desired := current
	desired.Columns = []model.Column{{Name: "qty", Type: "bigint"}, {Name: "max_qty", Type: "bigint"}}
	p := Plan(desired, current, Options{})
	if len(p.AlterColumns) != 1 || p.AlterColumns[0].Name != "qty" {
		t.Errorf("alter = %+v; want qty only, as the check names max_qty", p.AlterColumns)
	}
}

func TestPlanSetsDefaults(t *testing.T) {
	current := model.Table{Name: "T", Columns: []model.Column{
		{Name: "a", Type: "int", Default: "((0))"},
		{Name: "b", Type: "string(10)", Default: "(N'x')"},
		{Name: "c", Type: "int"},
	}}
	desired := model.Table{Name: "T", Columns: []model.Column{
		{Name: "a", Type: "int", Default: "0"},
		{Name: "b", Type: "string"},
		{Name: "c", Type: "int", Default: "5"},
	}}
	p := Plan(desired, current, Options{})
	if len(p.Manual) != 0 || len(p.SetDefaults) != 2 {
		t.Fatalf("plan = %+v", p)
	}
	if b := p.SetDefaults[0]; b.Name != "b" || b.Default != "" || b.Type != "string(10)" {
		t.Errorf("b = %+v; want the current column with no default", b)
	}
	if c := p.SetDefaults[1]; c.Name != "c" || c.Default != "5" {
		t.Errorf("c = %+v", c)
	}
}

func TestPlanChangesIndexes(t *testing.T) {
	current := model.Table{Name: "T", Columns: []model.Column{{Name: "a", Type: "int"}, {Name: "b", Type: "int"}},
		Indexes: []model.Index{
			{Name: "IX_a", Columns: []model.IndexColumn{{Name: "a"}}},
			{Name: "IX_b", Columns: []model.IndexColumn{{Name: "b"}}, Clustered: true},
		}}
	desired := current
	desired.Indexes = []model.Index{
		{Name: "IX_a", Columns: []model.IndexColumn{{Name: "a"}, {Name: "b"}}},
		{Name: "IX_b", Columns: []model.IndexColumn{{Name: "b"}}},
	}
	p := Plan(desired, current, Options{})
	if len(p.ChangeIndexes) != 1 || p.ChangeIndexes[0].Name != "IX_a" {
		t.Errorf("change = %+v", p.ChangeIndexes)
	}
	if len(p.Manual) != 1 || p.Manual[0].What != "index IX_b" {
		t.Errorf("manual = %+v; want IX_b, which changes from clustered", p.Manual)
	}
}

func TestPlanRenamesObjects(t *testing.T) {
	current := model.Table{Name: "T", Columns: []model.Column{{Name: "a", Type: "int"}},
		Indexes: []model.Index{{Name: "IX_old", Columns: []model.IndexColumn{{Name: "a"}}}},
		Checks:  []model.Check{{Name: model.Name{Name: "CK_old"}, Expression: "a > 0"}},
	}
	desired := current
	desired.Indexes = []model.Index{{Name: "IX_new", Columns: []model.IndexColumn{{Name: "a"}}}}
	desired.Checks = []model.Check{{Name: model.Name{Name: "CK_new"}, Expression: "a > 0"}}
	p := Plan(desired, current, Options{})
	want := []ObjectRename{{"check", "CK_old", "CK_new"}, {"index", "IX_old", "IX_new"}}
	if len(p.Manual) != 0 || len(p.RenameObjects) != 2 {
		t.Fatalf("plan = %+v", p)
	}
	for i, r := range p.RenameObjects {
		if r != want[i] {
			t.Errorf("rename %d = %+v, want %+v", i, r, want[i])
		}
	}
}
