package sqlserver

import (
	"strings"
	"testing"

	"github.com/amffz9/schemadiff/internal/model"
)

func TestSQLType(t *testing.T) {
	tests := map[string]string{
		"int": "int", "bool": "bit", "uuid": "uniqueidentifier", "float": "float", "date": "date",
		"decimal(19,4)": "decimal(19,4)", "decimal": "decimal(18,0)",
		"string(50)": "nvarchar(50)", "string(max)": "nvarchar(max)", "string": "nvarchar(max)",
		"string(50) 8bit": "varchar(50)", "string(50) any": "nvarchar(50)",
		"binary(16)": "varbinary(16)", "binary": "varbinary(max)",
		"datetime(3)": "datetime2(3)", "datetime": "datetime2(7)", "time": "time(7)",
		"sqlserver:money": "money", "sqlserver:char(2)": "char(2)", "sqlserver:rowversion": "rowversion",
		"sqlserver:vector(3)": "vector(3)",
	}
	for in, want := range tests {
		if got, err := sqlType(in); err != nil || got != want {
			t.Errorf("sqlType(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"mysql:tinytext", "strng(5)"} {
		if _, err := sqlType(bad); err == nil {
			t.Errorf("sqlType(%q): want an error", bad)
		}
	}
	// Every type the type test reads maps back to a SQL Server type.
	for _, tc := range typeCases {
		if _, err := sqlType(tc.want); err != nil {
			t.Errorf("sqlType(%q): %v", tc.want, err)
		}
	}
}

func TestCreateScriptWarnings(t *testing.T) {
	tbl := model.Table{Schema: "dbo", Name: "T",
		Columns: []model.Column{{Name: "a", Type: "int"}, {Name: "b", Type: "mysql:tinytext"}},
		Indexes: []model.Index{{Columns: []model.IndexColumn{{Name: "a"}}}},
	}
	script, warnings := CreateScript([]model.Table{tbl})
	all := strings.Join(warnings, "\n")
	if !strings.Contains(all, "column b: mysql:tinytext has no SQL Server type") ||
		!strings.Contains(all, "created as IX_T_a") || !strings.Contains(script, "CREATE NONCLUSTERED INDEX [IX_T_a]") {
		t.Errorf("warnings:\n%s\nscript:\n%s", all, script)
	}
}
