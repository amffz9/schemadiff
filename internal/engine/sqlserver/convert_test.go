package sqlserver

import (
	"strings"
	"testing"

	"github.com/amffz9/schemadiff/internal/model"
)

func TestConvert(t *testing.T) {
	for yamlType, want := range map[string]string{
		"mysql:int unsigned":     "bigint",
		"mysql:tinyint":          "smallint",
		"mysql:tinyint unsigned": "tinyint",
		"mysql:char(36)":         "nvarchar(36)",
		"mysql:mediumtext":       "nvarchar(max)",
		"mysql:timestamp(3)":     "datetime2(3)",
		"mysql:timestamp":        "datetime2(0)",
		"mysql:json":             "nvarchar(max)",
		"mysql:bit(1)":           "bit",
		"mysql:point":            "geometry",
		"string(8000)":           "nvarchar(max)",
		"string(4000)":           "nvarchar(4000)",
		"string(8000) 8bit":      "varchar(8000)",
		"string(9000) 8bit":      "varchar(max)",
		"binary(9000)":           "varbinary(max)",
	} {
		if got, err := sqlType(yamlType); err != nil || got != want {
			t.Errorf("sqlType(%q) = %q, %v; want %q", yamlType, got, err, want)
		}
	}
	for _, bad := range []string{"mysql:bit(3)", "mysql:enum('a','b')", "mysql:set('a')"} {
		if _, err := sqlType(bad); err == nil {
			t.Errorf("sqlType(%q): want an error", bad)
		}
	}
}

func TestRewrite(t *testing.T) {
	for in, want := range map[string]string{
		"json_valid(`doc`)":            "1 = ISJSON([doc])",
		"(uuid())":                     "(newid())",
		"char_length(`a`) > 0":         "len([a]) > 0",
		"[a] > 0 AND len([a]) < 5":     "[a] > 0 AND len([a]) < 5",
		"`note` <> 'it''s `x`'":        "[note] <> 'it''s `x`'",
		"ifnull(`a`, 0) + length(`b`)": "isnull([a], 0) + datalength([b])",
	} {
		if got := rewrite(in); got != want {
			t.Errorf("rewrite(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMySQLCollations(t *testing.T) {
	tbl := model.Table{Name: "T", Columns: []model.Column{
		{Name: "a", Type: "string(10)", Collation: "utf8mb4_general_ci"},
		{Name: "b", Type: "string(10)", Collation: "utf8mb4_general_ci"},
		{Name: "c", Type: "string(10)", Collation: "Latin1_General_CI_AS"},
	}}
	script, warnings := CreateScript([]model.Table{tbl})
	if strings.Contains(script, "utf8mb4") || !strings.Contains(script, "[c] nvarchar(10) COLLATE Latin1_General_CI_AS") {
		t.Errorf("script:\n%s", script)
	}
	if got := strings.Join(warnings, "\n"); !strings.Contains(got, "2 columns have MySQL collations, which SQL Server lacks; left out") {
		t.Errorf("warnings:\n%s", got)
	}
}

func TestConversionWarnings(t *testing.T) {
	tbl := model.Table{Name: "T", Columns: []model.Column{{Name: "doc", Type: "mysql:json"}, {Name: "n", Type: "mysql:int unsigned"}}}
	_, warnings := CreateScript([]model.Table{tbl})
	got := strings.Join(warnings, "\n")
	if !strings.Contains(got, "column doc: mysql:json becomes nvarchar(max): SQL Server does not check that the text is JSON") ||
		strings.Contains(got, "column n") {
		t.Errorf("warnings:\n%s", got)
	}
}
