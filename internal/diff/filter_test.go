package diff

import (
	"reflect"
	"testing"

	"github.com/amffz9/schemadiff/internal/model"
)

func tables(db model.Database) []string {
	var names []string
	for _, t := range db.Tables {
		names = append(names, t.Schema+"."+t.Name)
	}
	return names
}

func TestFilter(t *testing.T) {
	cols := []model.Column{{Name: "id"}, {Name: "row_version"}, {Name: "changed_by"}}
	db := model.Database{Tables: []model.Table{
		{Schema: "dbo", Name: "Orders", Columns: cols},
		{Schema: "dbo", Name: "Orders_backup"},
		{Schema: "dbo", Name: "tmp_load"},
		{Schema: "dbo", Name: "sysdiagrams"},
		{Schema: "archive", Name: "Orders"},
		{Schema: "audit", Name: "Logins", Columns: cols},
	}}
	f := Filter{
		ExcludeSchemas: []string{"archive"},
		IgnoreTables:   []string{"sysdiagrams", "TMP_*", "*_backup"},
		IgnoreColumns:  []ColumnRule{{Tables: []string{"audit.*"}, Names: []string{"row_version", "changed_by"}}},
	}
	got := f.Apply(db)
	if want := []string{"dbo.Orders", "audit.Logins"}; !reflect.DeepEqual(tables(got), want) {
		t.Errorf("tables = %v, want %v", tables(got), want)
	}
	if n := len(got.Tables[0].Columns); n != 3 {
		t.Errorf("dbo.Orders kept %d columns, want all 3: column ignores apply only to their tables", n)
	}
	if n := len(got.Tables[1].Columns); n != 1 {
		t.Errorf("audit.Logins kept %d columns, want 1", n)
	}

	narrow := Filter{Schemas: []string{"dbo"}, Tables: []string{"Order*"}}
	if want := []string{"dbo.Orders", "dbo.Orders_backup"}; !reflect.DeepEqual(tables(narrow.Apply(db)), want) {
		t.Errorf("narrowed tables = %v, want %v", tables(narrow.Apply(db)), want)
	}
}
