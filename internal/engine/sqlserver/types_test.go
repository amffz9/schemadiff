package sqlserver

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func TestQuoteName(t *testing.T) {
	tests := map[string]string{
		"Sales":       "[Sales]",
		"Order Items": "[Order Items]",
		"odd]name":    "[odd]]name]",
		"[x]":         "[[x]]]",
	}
	for in, want := range tests {
		if got := quoteName(in); got != want {
			t.Errorf("quoteName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestYAMLTypeUnknown(t *testing.T) {
	if got, err := yamlType(columnType{Name: "futuretype"}); err == nil {
		t.Errorf("yamlType(futuretype) = %q, want an error", got)
	}
}

// typeCases lists every SQL Server type: how a column declares it, and how the YAML format
// spells what the catalog then reports. The type test creates one column for each.
var typeCases = []struct {
	declared string
	want     string
}{
	{"int", "int"},
	{"bigint", "bigint"},
	{"smallint", "smallint"},
	{"tinyint", "sqlserver:tinyint"},
	{"bit", "bool"},
	{"decimal(18)", "decimal(18,0)"},
	{"decimal(19,4)", "decimal(19,4)"},
	{"numeric(10,2)", "sqlserver:numeric(10,2)"},
	{"float", "float"},
	{"float(53)", "float"},
	{"float(24)", "sqlserver:real"},
	{"real", "sqlserver:real"},
	{"money", "sqlserver:money"},
	{"smallmoney", "sqlserver:smallmoney"},
	{"date", "date"},
	{"time", "time(7)"},
	{"time(0)", "time(0)"},
	{"datetime2", "datetime(7)"},
	{"datetime2(3)", "datetime(3)"},
	{"datetime", "sqlserver:datetime"},
	{"smalldatetime", "sqlserver:smalldatetime"},
	{"datetimeoffset", "sqlserver:datetimeoffset(7)"},
	{"datetimeoffset(2)", "sqlserver:datetimeoffset(2)"},
	{"char(10)", "sqlserver:char(10)"},
	{"varchar(50)", "string(50) 8bit"},
	{"varchar(max)", "string(max) 8bit"},
	{"varchar(50) COLLATE Latin1_General_100_CI_AS_SC_UTF8", "sqlserver:varchar(50)"},
	{"varchar(max) COLLATE Latin1_General_100_CI_AS_SC_UTF8", "sqlserver:varchar(max)"},
	{"nchar(10)", "sqlserver:nchar(10)"},
	{"nvarchar(50)", "string(50)"},
	{"nvarchar(4000)", "string(4000)"},
	{"nvarchar(max)", "string(max)"},
	{"text", "sqlserver:text"},
	{"ntext", "sqlserver:ntext"},
	{"binary(16)", "sqlserver:binary(16)"},
	{"varbinary(50)", "binary(50)"},
	{"varbinary(max)", "binary(max)"},
	{"image", "sqlserver:image"},
	{"uniqueidentifier", "uuid"},
	{"xml", "sqlserver:xml"},
	{"sql_variant", "sqlserver:sql_variant"},
	{"hierarchyid", "sqlserver:hierarchyid"},
	{"geometry", "sqlserver:geometry"},
	{"geography", "sqlserver:geography"},
	{"rowversion", "sqlserver:rowversion"},
	{"json", "sqlserver:json"},
	{"vector(3)", "sqlserver:vector(3)"},
	{"vector(1998)", "sqlserver:vector(1998)"},
	{"sysname", "sqlserver:sysname"},
	{"dbo.Email", "string(255)"}, // an alias type, created below
}

// TestTypes creates a table with a column of every type, reads it back from the catalog and
// checks each column's YAML spelling.
func TestTypes(t *testing.T) {
	c := testConn(t)
	ctx := context.Background()
	exec := func(query string) {
		t.Helper()
		if _, err := c.db.ExecContext(ctx, query); err != nil {
			t.Fatalf("%v\n%s", err, query)
		}
	}

	exec(`DROP DATABASE IF EXISTS TypeTest`)
	exec(`CREATE DATABASE TypeTest`)
	t.Cleanup(func() { c.db.ExecContext(context.Background(), `DROP DATABASE IF EXISTS TypeTest`) })
	exec(`EXEC TypeTest.sys.sp_executesql N'CREATE TYPE dbo.Email FROM nvarchar(255)'`)

	var cols []string
	for i, tc := range typeCases {
		cols = append(cols, fmt.Sprintf("c%d %s", i, tc.declared))
	}
	table := "CREATE TABLE dbo.AllTypes (" + strings.Join(cols, ", ") + ")"
	exec(`EXEC TypeTest.sys.sp_executesql N'` + strings.ReplaceAll(table, "'", "''") + `'`)

	got, err := c.readColumns(ctx, "TypeTest")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(typeCases) {
		t.Fatalf("read %d columns, want %d", len(got), len(typeCases))
	}
	for i, tc := range typeCases {
		col := got[i]
		if col.Name != fmt.Sprintf("c%d", i) {
			t.Fatalf("column %d is %s, want c%d: columns are out of order", i, col.Name, i)
		}
		y, err := yamlType(col.Type)
		if err != nil {
			t.Errorf("%s: %v", tc.declared, err)
			continue
		}
		if y != tc.want {
			t.Errorf("%s: got %q, want %q (catalog: %+v)", tc.declared, y, tc.want, col.Type)
		}
	}
	if alias := got[len(got)-1].Alias; alias != "dbo.Email" {
		t.Errorf("alias column: got alias %q, want dbo.Email", alias)
	}
}
