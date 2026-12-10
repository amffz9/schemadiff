package mysql

import (
	"strings"
	"testing"

	"github.com/amffz9/schemadiff/internal/diff"
	"github.com/amffz9/schemadiff/internal/model"
)

func TestDefaultSQL(t *testing.T) {
	tests := []struct{ expr, typ, want string }{
		{"now", "datetime(3)", "CURRENT_TIMESTAMP(3)"},
		{"getdate()", "datetime", "CURRENT_TIMESTAMP"},
		{"sysdatetime()", "datetime(6)", "CURRENT_TIMESTAMP(6)"},
		{"'new'", "varchar(20)", "'new'"},
		{"0", "int", "0"},
		{"true", "tinyint(1)", "1"},
		{"uuid()", "char(36)", "(uuid())"},
	}
	for _, tt := range tests {
		if got := defaultSQL(tt.expr, tt.typ); got != tt.want {
			t.Errorf("defaultSQL(%q, %q) = %q, want %q", tt.expr, tt.typ, got, tt.want)
		}
	}
}

func TestAlterScriptForeignKeyColumns(t *testing.T) {
	p := diff.TablePlan{
		AlterColumns: []model.Column{{Name: "a", Type: "bigint"}, {Name: "b", Type: "bigint"}, {Name: "c", Type: "bigint"}},
		Dependents: map[string]diff.Dependents{
			"a": {ForeignKeys: []model.ForeignKey{{Columns: []string{"a"}, RefTable: "U", RefColumns: []string{"id"}}}},
			"b": {Referenced: true},
			"c": {Indexes: []model.Index{{Name: "IX_c", Columns: []model.IndexColumn{{Name: "c"}}}}},
		},
	}
	got, _ := AlterScript(model.Table{Name: "T"}, p, nil)
	for _, want := range []string{
		"-- manual: T: change column a: a foreign key of the table uses it",
		"-- manual: T: change column b: a foreign key references it",
		"ALTER TABLE `T` MODIFY COLUMN `c` bigint NOT NULL;",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("want %q in:\n%s", want, got)
		}
	}
}
