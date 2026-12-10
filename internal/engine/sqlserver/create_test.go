package sqlserver

import (
	"strings"
	"testing"

	"github.com/amffz9/schemadiff/internal/diff"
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
		Indexes: []model.Index{{Columns: []model.IndexColumn{{Name: "a"}}}, {Columns: []model.IndexColumn{{Name: "a"}}, Filter: "a > 0"}},
	}
	script, warnings := CreateScript([]model.Table{tbl})
	all := strings.Join(warnings, "\n")
	if !strings.Contains(all, "column b: mysql:tinytext has no SQL Server type") ||
		!strings.Contains(all, "created as IX_T_a") || !strings.Contains(script, "CREATE NONCLUSTERED INDEX [IX_T_a]") ||
		!strings.Contains(script, "[IX_T_a_2]") {
		t.Errorf("warnings:\n%s\nscript:\n%s", all, script)
	}
}

func TestDefaultNow(t *testing.T) {
	for typ, want := range map[string]string{"datetime2(7)": "sysdatetime()", "datetimeoffset(7)": "sysdatetimeoffset()", "datetime": "getdate()"} {
		if got := defaultSQL("CURRENT_TIMESTAMP(3)", typ); got != want {
			t.Errorf("CURRENT_TIMESTAMP(3) on %s = %s, want %s", typ, got, want)
		}
		if got := defaultSQL("now", typ); got != want {
			t.Errorf("now on %s = %s, want %s", typ, got, want)
		}
	}
}

func TestAlterScriptRename(t *testing.T) {
	tbl := model.Table{Schema: "dbo", Name: "Bob's"}
	script, _ := AlterScript(tbl, diff.TablePlan{Renames: [][2]string{{"old", "it's new"}}, AlterColumns: []model.Column{{Name: "n", Type: "string(max)", Nullable: true}}}, []string{"column x type: int in a, bigint in b"})
	for _, want := range []string{
		"EXEC sp_rename N'[dbo].[Bob''s].[old]', N'it''s new', N'COLUMN';",
		"-- manual: [dbo].[Bob's]: column x type: int in a, bigint in b",
		"ALTER TABLE [dbo].[Bob's] ALTER COLUMN [n] nvarchar(max) NULL;",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("want %q in:\n%s", want, script)
		}
	}
}

func TestWrapScript(t *testing.T) {
	got := WrapScript("CREATE TABLE [T] ([a] int);\n")
	// The options come first, as SQL Server reads QUOTED_IDENTIFIER when it parses the batch.
	if !strings.HasPrefix(got, "SET ANSI_NULLS, ANSI_PADDING, ANSI_WARNINGS, ARITHABORT, CONCAT_NULL_YIELDS_NULL, QUOTED_IDENTIFIER ON;\n") ||
		!strings.Contains(got, "BEGIN TRANSACTION;\n\nCREATE TABLE [T] ([a] int);\n\nCOMMIT TRANSACTION;\n") {
		t.Errorf("WrapScript:\n%s", got)
	}
}
