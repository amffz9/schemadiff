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
	p := Plan(desired, current, Options{}, nil)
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
	p := Plan(desired, current, Options{}, nil)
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
	if p := Plan(desired, renameColumn(current, "placed", "placed_on"), Options{}, nil); len(p.Renames) != 0 {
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
		{Name: "code", Type: "string(40)"},                     // wider, with an index on it
		{Name: "qty", Type: "bigint"},                          // wider: safe
		{Name: "small", Type: "string(30)"},                    // narrower: manual
	},
		Indexes: []model.Index{{Name: "IX_code", Columns: []model.IndexColumn{{Name: "code"}}}},
	}
	p := Plan(desired, current, Options{}, nil)
	var altered []string
	for _, c := range p.AlterColumns {
		altered = append(altered, c.Name)
	}
	if got := strings.Join(altered, ","); got != "note,total,code,qty" {
		t.Errorf("altered = %s, want note,total,code,qty", got)
	}
	if dep := p.Dependents["code"]; len(dep.Indexes) != 1 || dep.Indexes[0].Name != "IX_code" || len(p.Dependents) != 1 {
		t.Errorf("dependents = %+v", p.Dependents)
	}
	var manual []string
	for _, d := range p.Manual {
		manual = append(manual, d.What)
	}
	if got := strings.Join(manual, ","); got != "column small type" {
		t.Errorf("manual = %s", got)
	}
}

func TestPlanAddsForeignKeys(t *testing.T) {
	current := model.Table{Name: "T", Columns: []model.Column{{Name: "a", Type: "int"}}}
	desired := current
	desired.ForeignKeys = []model.ForeignKey{{Name: model.Name{Generated: true}, Columns: []string{"a"},
		RefTable: "U", RefColumns: []string{"id"}, OnDelete: "no action", OnUpdate: "no action"}}
	p := Plan(desired, current, Options{}, nil)
	if len(p.AddForeignKeys) != 1 || len(p.Manual) != 0 {
		t.Errorf("plan = %+v", p)
	}
}

func TestPlanAddsConstraints(t *testing.T) {
	current := model.Table{Name: "T", Columns: []model.Column{{Name: "a", Type: "int"}, {Name: "b", Type: "int"}}}
	desired := current
	desired.Uniques = []model.Key{{Name: model.Name{Name: "UQ_T_b"}, Columns: []string{"b"}}}
	desired.Checks = []model.Check{{Name: model.Name{Generated: true}, Expression: "a > 0"}}
	p := Plan(desired, current, Options{}, nil)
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
	p := Plan(desired, current, Options{}, nil)
	if _, ok := p.Dependents["qty"]; ok || len(p.Dependents["max_qty"].Checks) != 1 {
		t.Errorf("dependents = %+v; want the check on max_qty only", p.Dependents)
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
	p := Plan(desired, current, Options{}, nil)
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
	p := Plan(desired, current, Options{}, nil)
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
	p := Plan(desired, current, Options{}, nil)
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

func TestPlanItemNamedName(t *testing.T) {
	// An index called "name" is not a rename: its definition changed, or it is new.
	current := model.Table{Name: "T", Columns: []model.Column{{Name: "name", Type: "string(50)"}, {Name: "code", Type: "int"}},
		Indexes: []model.Index{{Name: "name", Columns: []model.IndexColumn{{Name: "name"}}}}}
	desired := current
	desired.Indexes = []model.Index{
		{Name: "name", Columns: []model.IndexColumn{{Name: "name"}, {Name: "code"}}},
	}
	p := Plan(desired, current, Options{}, nil)
	if len(p.RenameObjects) != 0 || len(p.ChangeIndexes) != 1 || len(p.Manual) != 0 {
		t.Errorf("changed index: %+v", p)
	}
	current.Indexes = nil
	p = Plan(desired, current, Options{}, nil)
	if len(p.RenameObjects) != 0 || len(p.AddIndexes) != 1 || len(p.Manual) != 0 {
		t.Errorf("new index: %+v", p)
	}
}

func TestPlanRenameReachesExpressions(t *testing.T) {
	current := model.Table{Name: "T",
		Columns: []model.Column{{Name: "id", Type: "int"}, {Name: "lo", Type: "decimal(10,2)"}, {Name: "hi", Type: "decimal(10,2)"},
			{Name: "parent", Type: "int", Nullable: true}},
		PrimaryKey:  &model.Key{Columns: []string{"id"}},
		Checks:      []model.Check{{Name: model.Name{Name: "CK_x", Generated: true}, Expression: "([lo]<=[hi])"}},
		ForeignKeys: []model.ForeignKey{{Columns: []string{"parent"}, RefTable: "T", RefColumns: []string{"id"}}},
	}
	desired := model.Table{Name: "T",
		Columns: []model.Column{{Name: "key", Type: "int", Was: "id"}, {Name: "lo2", Type: "decimal(12,2)", Was: "lo"},
			{Name: "hi", Type: "decimal(10,2)"}, {Name: "parent", Type: "int", Nullable: true}},
		PrimaryKey:  &model.Key{Columns: []string{"key"}},
		Checks:      []model.Check{{Expression: "lo2 <= hi"}},
		ForeignKeys: []model.ForeignKey{{Columns: []string{"parent"}, RefTable: "T", RefColumns: []string{"key"}}},
	}
	p := Plan(desired, current, Options{}, nil)
	if len(p.Renames) != 2 || len(p.AddChecks) != 0 || len(p.AddForeignKeys) != 0 || len(p.Manual) != 0 {
		t.Errorf("plan = %+v", p)
	}
	// The renamed column keeps its check, found under its new name.
	if dep := p.Dependents["lo2"]; len(p.AlterColumns) != 1 || len(dep.Checks) != 1 || !strings.Contains(dep.Checks[0].Expression, "lo2") {
		t.Errorf("dependents = %+v", p.Dependents)
	}
}

func TestRenameInExpr(t *testing.T) {
	for _, c := range [][2]string{
		{"([Lo]<=[hi])", "([lo2]<=[hi])"},
		{"`lo` <= hi AND lo > 0", "`lo2` <= hi AND lo2 > 0"},
		{"low > 0 AND 'lo' <> name", "low > 0 AND 'lo' <> name"},
		{"upper(\"lo\")", "upper(\"lo2\")"},
	} {
		if got := renameInExpr(c[0], "lo", "lo2"); got != c[1] {
			t.Errorf("renameInExpr(%q) = %q, want %q", c[0], got, c[1])
		}
	}
}

func TestPlanLeavesDependentColumns(t *testing.T) {
	// A computed column uses code; the plan says so, and each engine decides what to do.
	current := model.Table{Name: "T", Columns: []model.Column{{Name: "code", Type: "string(10)"},
		{Name: "up", Type: "string(10)", Computed: "(upper([code]))"}}}
	desired := current
	desired.Columns = []model.Column{{Name: "code", Type: "string(20)"}, current.Columns[1]}
	if p := Plan(desired, current, Options{}, nil); len(p.Dependents["code"].Computed) != 1 || len(p.Manual) != 0 {
		t.Errorf("computed dependency: %+v", p)
	}

	// A column with a feature the model does not keep is never restated.
	current = model.Table{Name: "T", Columns: []model.Column{{Name: "u", Type: "datetime", Nullable: true}},
		Unsupported: []string{"column u: on update current_timestamp"}}
	desired = model.Table{Name: "T", Columns: []model.Column{{Name: "u", Type: "datetime", Nullable: true, Default: "now"}}}
	if p := Plan(desired, current, Options{}, nil); len(p.SetDefaults) != 0 || len(p.Manual) != 2 {
		t.Errorf("on update: %+v", p)
	}
}

func TestPlanKeepsTheCurrentType(t *testing.T) {
	current := model.Table{Name: "T", Columns: []model.Column{{Name: "s", Type: "string(8000) 8bit", NativeCollation: "x"}}}
	desired := model.Table{Name: "T", Columns: []model.Column{{Name: "s", Type: "string(8000) any", Nullable: true}}}
	p := Plan(desired, current, Options{}, nil)
	if len(p.AlterColumns) != 1 || p.AlterColumns[0].Type != "string(8000) 8bit" || p.AlterColumns[0].NativeCollation != "x" {
		t.Errorf("plan = %+v", p)
	}
}

func TestPlanFixedLengthStaysManual(t *testing.T) {
	current := model.Table{Name: "T", Columns: []model.Column{{Name: "c", Type: "sqlserver:nchar(5)"}}}
	desired := model.Table{Name: "T", Columns: []model.Column{{Name: "c", Type: "sqlserver:nchar(10)"}}}
	if p := Plan(desired, current, Options{}, nil); len(p.AlterColumns) != 0 || len(p.Manual) != 1 {
		t.Errorf("plan = %+v", p)
	}
}

func TestPlanRepeatedWas(t *testing.T) {
	current := model.Table{Name: "T", Columns: []model.Column{{Name: "a", Type: "int"}}}
	desired := model.Table{Name: "T", Columns: []model.Column{{Name: "x", Type: "int", Was: "a"}, {Name: "y", Type: "int", Was: "a"}}}
	p := Plan(desired, current, Options{}, nil)
	if len(p.Renames) != 1 || len(p.AddColumns) != 1 || p.AddColumns[0].Name != "y" {
		t.Errorf("plan = %+v", p)
	}
}

func TestPlanUnsupportedIsManual(t *testing.T) {
	current := model.Table{Name: "T", Columns: []model.Column{{Name: "a", Type: "int"}}, Unsupported: []string{"temporal table"}}
	desired := model.Table{Name: "T", Columns: []model.Column{{Name: "a", Type: "int"}}}
	if p := Plan(desired, current, Options{}, nil); len(p.Manual) != 1 || p.Manual[0].Kind != "unsupported features" {
		t.Errorf("plan = %+v", p)
	}
}

func TestPlanDependents(t *testing.T) {
	current := model.Table{Name: "T",
		Columns: []model.Column{{Name: "id", Type: "int"}, {Name: "code", Type: "string(10)", Default: "('x')",
			DefaultName: model.Name{Name: "DF_code"}}, {Name: "parent", Type: "int", Nullable: true}},
		PrimaryKey:  &model.Key{Columns: []string{"id"}},
		Uniques:     []model.Key{{Name: model.Name{Name: "UQ_code"}, Columns: []string{"code"}}},
		Indexes:     []model.Index{{Name: "IX_old", Columns: []model.IndexColumn{{Name: "parent"}}, Include: []string{"code"}}},
		ForeignKeys: []model.ForeignKey{{Name: model.Name{Name: "FK_parent"}, Columns: []string{"parent"}, RefTable: "T", RefColumns: []string{"id"}}},
	}
	desired := current
	desired.Columns = []model.Column{{Name: "id", Type: "bigint"}, {Name: "code", Type: "string(20)", Default: "'y'"},
		{Name: "parent", Type: "bigint", Nullable: true}}
	desired.Indexes = []model.Index{{Name: "IX_new", Columns: []model.IndexColumn{{Name: "parent"}}, Include: []string{"code"}}}
	p := Plan(desired, current, Options{}, map[string]bool{"code": true})
	code, id, parent := p.Dependents["code"], p.Dependents["id"], p.Dependents["parent"]
	// The default changes too, so the plan's own step makes the new one.
	if len(code.Uniques) != 1 || code.Default == "" || code.RestoreDefault || !code.Referenced {
		t.Errorf("code: %+v", code)
	}
	// The index is renamed first, so it is found by its new name.
	if len(code.Indexes) != 1 || code.Indexes[0].Name != "IX_new" {
		t.Errorf("code indexes: %+v", code.Indexes)
	}
	if !id.PrimaryKey || !id.Referenced {
		t.Errorf("id: %+v", id)
	}
	if len(parent.ForeignKeys) != 1 || len(parent.Indexes) != 1 || parent.Referenced {
		t.Errorf("parent: %+v", parent)
	}
}
