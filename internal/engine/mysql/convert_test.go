package mysql

import (
	"strings"
	"testing"

	"github.com/amffz9/schemadiff/internal/model"
)

func TestConvert(t *testing.T) {
	for yamlType, want := range map[string]string{
		"sqlserver:datetime":     "datetime(3)",
		"sqlserver:tinyint":      "tinyint unsigned",
		"sqlserver:money":        "decimal(19,4)",
		"sqlserver:nchar(10)":    "char(10)",
		"sqlserver:varchar(50)":  "varchar(50)",
		"sqlserver:varchar(max)": "longtext",
		"sqlserver:xml":          "longtext",
		"datetime(7)":            "datetime(6)",
		"time(3)":                "time(3)",
		"sqlserver:geography":    "geometry",
		"sqlserver:rowversion":   "binary(8)",
	} {
		if got, err := sqlType(yamlType); err != nil || got != want {
			t.Errorf("sqlType(%q) = %q, %v; want %q", yamlType, got, err, want)
		}
	}
	for _, bad := range []string{"sqlserver:hierarchyid", "sqlserver:sql_variant", "sqlserver:datetimeoffset(7)"} {
		if _, err := sqlType(bad); err == nil {
			t.Errorf("sqlType(%q): want an error", bad)
		}
	}
}

func TestRewrite(t *testing.T) {
	for in, want := range map[string]string{
		"([a]>(0) AND len([a])<(5))":  "(`a`>(0) AND char_length(`a`)<(5))",
		"(newid())":                   "(uuid())",
		"`a` > 0 AND length(`a`) < 5": "`a` > 0 AND length(`a`) < 5",
		"[note]<>N'[x]'":              "`note`<>N'[x]'",
	} {
		if got := rewrite(in); got != want {
			t.Errorf("rewrite(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{
		"(CONVERT([datetime2](3),getutcdate()))":          "(CAST(utc_timestamp() AS datetime(3)))",
		"convert(datetime2(7), [a]) > convert(int,[b])":   "CAST(`a` AS datetime(6)) > CAST(`b` AS signed)",
		"CONVERT(varchar(10),[a],120)":                    "CONVERT(varchar(10),`a`,120)",
		"CONVERT([geography],[a])":                        "CONVERT(`geography`,`a`)",
		"CONVERT(int,CONVERT(varchar(10),[a]))":           "CAST(CAST(`a` AS char(10)) AS signed)",
		"CONVERT(varchar(10),[a],120) + CONVERT(int,[b])": "CONVERT(varchar(10),`a`,120) + CAST(`b` AS signed)",
	} {
		if got := rewrite(in); got != want {
			t.Errorf("rewrite(%q) = %q, want %q", in, got, want)
		}
	}
	if got := defaultSQL("'{00000000-0000-0000-0000-000000000000}'", "char(36)"); got != "'00000000-0000-0000-0000-000000000000'" {
		t.Errorf("uuid default: %q", got)
	}
	if got := defaultSQL("(sysutcdatetime())", "datetime(6)"); got != "(utc_timestamp())" {
		t.Errorf("default: %q", got)
	}
}

func TestIdentityWithoutKey(t *testing.T) {
	tbl := model.Table{Name: "T",
		Columns:    []model.Column{{Name: "id", Type: "int", Identity: &model.Identity{Seed: "1", Increment: "1"}}, {Name: "code", Type: "int"}},
		PrimaryKey: &model.Key{Columns: []string{"code"}},
	}
	script, warnings := CreateScript([]model.Table{tbl})
	if !strings.Contains(script, "    KEY (`id`)") || len(warnings) != 1 {
		t.Errorf("script:\n%s\nwarnings: %q", script, warnings)
	}
	tbl.PrimaryKey.Columns = []string{"id"}
	if script, _ := CreateScript([]model.Table{tbl}); strings.Contains(script, "    KEY (`id`)") {
		t.Errorf("the primary key starts with id, yet:\n%s", script)
	}
}

func TestConversionWarnings(t *testing.T) {
	tables := []model.Table{
		{Schema: "sales", Name: "A", Columns: []model.Column{{Name: "x", Type: "sqlserver:xml"}, {Name: "at", Type: "datetime(7)"}}},
		{Schema: "sales", Name: "B", Columns: []model.Column{{Name: "m", Type: "sqlserver:money"}}},
		{Schema: "hr", Name: "C", Columns: []model.Column{{Name: "id", Type: "int"}}},
	}
	_, warnings := CreateScript(tables)
	got := strings.Join(warnings, "\n")
	for _, want := range []string{
		"schema sales: MySQL has no schemas; its 2 tables are created in the current database",
		"schema hr: MySQL has no schemas; its table is created in the current database",
		"sales.A: column x: sqlserver:xml becomes longtext: MySQL does not check that the text is XML",
		"sales.A: column at: datetime(7) keeps 6 digits of a second on MySQL",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("want %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "column m") || strings.Count(got, "has no schemas") != 2 {
		t.Errorf("warnings:\n%s", got)
	}
}

func TestForeignKeyAcrossSchemas(t *testing.T) {
	fk := model.ForeignKey{Columns: []string{"a"}, RefSchema: "dbo", RefTable: "U", RefColumns: []string{"id"}}
	if got := fkSQL(model.Table{Schema: "sales", Name: "T"}, fk); !strings.Contains(got, "REFERENCES `U` (`id`)") {
		t.Errorf("from another engine: %s", got)
	}
	if got := fkSQL(model.Table{Name: "T"}, fk); !strings.Contains(got, "REFERENCES `dbo`.`U` (`id`)") {
		t.Errorf("another MySQL database: %s", got)
	}
}
