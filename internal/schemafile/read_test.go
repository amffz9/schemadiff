package schemafile

import (
	"reflect"
	"strings"
	"testing"

	"github.com/amffz9/schemadiff/internal/model"
)

// written is what a table should read back as after being written: generated names and default
// names are not written, and expressions lose their outer brackets.
func written(t model.Table) model.Table {
	name := func(n model.Name) model.Name {
		if n.Generated {
			return unnamed
		}
		return n
	}
	out := t
	out.Columns = nil
	for _, c := range t.Columns {
		c.DefaultName = model.Name{}
		c.Default, c.Computed = stripOuter(c.Default), stripOuter(c.Computed)
		out.Columns = append(out.Columns, c)
	}
	if t.PrimaryKey != nil {
		pk := *t.PrimaryKey
		pk.Name = name(pk.Name)
		out.PrimaryKey = &pk
	}
	out.Uniques, out.ForeignKeys, out.Checks, out.Indexes = nil, nil, nil, nil
	for _, u := range t.Uniques {
		u.Name = name(u.Name)
		out.Uniques = append(out.Uniques, u)
	}
	for _, fk := range t.ForeignKeys {
		fk.Name = name(fk.Name)
		out.ForeignKeys = append(out.ForeignKeys, fk)
	}
	for _, ck := range t.Checks {
		ck.Name, ck.Expression = name(ck.Name), stripOuter(ck.Expression)
		out.Checks = append(out.Checks, ck)
	}
	for _, ix := range t.Indexes {
		ix.Filter = stripOuter(ix.Filter)
		out.Indexes = append(out.Indexes, ix)
	}
	return out
}

func TestRoundTrip(t *testing.T) {
	for _, tbl := range []model.Table{customers, orders, inventory, awkward} {
		t.Run(tbl.Name, func(t *testing.T) {
			data, err := TableFile(tbl)
			if err != nil {
				t.Fatal(err)
			}
			got, err := ReadTableFile(data, tbl.Schema)
			if err != nil {
				t.Fatalf("%v\n%s", err, data)
			}
			if want := written(tbl); !reflect.DeepEqual(got, want) {
				t.Errorf("read back differently:\n got  %+v\n want %+v\nfile:\n%s", got, want, data)
			}
		})
	}
}

func TestReadTableFileErrors(t *testing.T) {
	tests := map[string]string{
		"unknown key":        "table: T\ncolums:\n  id: int\n",
		"unknown word":       "table: T\ncolumns:\n  id: int primary\n",
		"no table":           "columns:\n  id: int\n",
		"bad identity":       "table: T\ncolumns:\n  id: int identity(1)\n",
		"bad action":         "table: T\ncolumns:\n  a: int\nforeign_keys:\n  - {columns: [a], references: U(a), on_delete: explode}\n",
		"long unknown key":   "table: T\ncolumns:\n  a:\n    type: int\n    nulable: false\n",
		"bad index column":   "table: T\ncolumns:\n  a: int\nindexes:\n  - a sideways\n",
		"empty default":      "table: T\ncolumns:\n  a: int default\n",
		"fk column mismatch": "table: T\ncolumns:\n  a: int\nforeign_keys:\n  - {columns: [a], references: U(a, b)}\n",
	}
	for name, file := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := ReadTableFile([]byte(file), "dbo")
			if err == nil || !strings.HasPrefix(err.Error(), "line ") && !strings.HasPrefix(err.Error(), "yaml") {
				t.Errorf("err = %v, want an error naming its line", err)
			}
		})
	}
}

func TestReadDesignExample(t *testing.T) {
	// The example in the design, written by hand.
	file := `table: Orders
columns:
  id: int pk identity
  customer_id: int not null -> Customers.id
  status: string(20) not null default 'new'
  total: sqlserver:money
  created_on: datetime default now
indexes:
  - customer_id
  - status, created_on unique
`
	got, err := ReadTableFile([]byte(file), "dbo")
	if err != nil {
		t.Fatal(err)
	}
	if got.PrimaryKey == nil || got.PrimaryKey.Columns[0] != "id" || got.Columns[0].Nullable {
		t.Errorf("primary key: %+v", got.PrimaryKey)
	}
	if fk := got.ForeignKeys; len(fk) != 1 || fk[0].RefTable != "Customers" || fk[0].RefSchema != "dbo" {
		t.Errorf("foreign keys: %+v", fk)
	}
	if c := got.Columns[2]; c.Default != "'new'" || c.Nullable {
		t.Errorf("status: %+v", c)
	}
	if ix := got.Indexes; len(ix) != 2 || !ix[1].Unique || len(ix[1].Columns) != 2 {
		t.Errorf("indexes: %+v", ix)
	}
}

func TestReadMySQLTypeWords(t *testing.T) {
	data := "table: T\ncolumns:\n  a: mysql:int unsigned not null\n  b: \"mysql:enum('new','paid') default 'new'\"\n  c: int unsigned\n"
	_, err := ReadTableFile([]byte(data), "dbo")
	if err == nil || !strings.Contains(err.Error(), `unknown word "unsigned"`) {
		t.Errorf("unsigned after a portable type: err = %v, want unknown word", err)
	}
	tbl, err := ReadTableFile([]byte(strings.Replace(data, "  c: int unsigned\n", "", 1)), "dbo")
	if err != nil {
		t.Fatal(err)
	}
	if got := tbl.Columns[0]; got.Type != "mysql:int unsigned" || got.Nullable {
		t.Errorf("a = %+v", got)
	}
	if got := tbl.Columns[1]; got.Type != "mysql:enum('new','paid')" || got.Default != "'new'" {
		t.Errorf("b = %+v", got)
	}
}

func TestReadPrimaryKeyAndRepeats(t *testing.T) {
	tbl, err := ReadTableFile([]byte("table: T\ncolumns:\n  a: int\n  b: int\n  c: int\nprimary_key: [a, b]\n"), "dbo")
	if err != nil {
		t.Fatal(err)
	}
	if pk := tbl.PrimaryKey; pk == nil || len(pk.Columns) != 2 || !pk.Clustered {
		t.Errorf("primary key = %+v", pk)
	}
	if tbl.Columns[0].Nullable || tbl.Columns[1].Nullable || !tbl.Columns[2].Nullable {
		t.Errorf("key columns should be not null, others nullable: %+v", tbl.Columns)
	}
	for _, data := range []string{
		"table: T\ncolumns:\n  a: int\n  a: bigint\n",
		"table: T\ntable: U\ncolumns:\n  a: int\n",
		"table: T\ncolumns:\n  a: int\ncolumns:\n  b: int\n",
	} {
		if _, err := ReadTableFile([]byte(data), "dbo"); err == nil || !strings.Contains(err.Error(), "appears twice") {
			t.Errorf("err = %v, want appears twice for:\n%s", err, data)
		}
	}
}

// awkward has names that lines cannot hold as they are: spaces, dots, commas, brackets and the
// words of an index line.
var awkward = model.Table{
	Schema: "dbo", Name: "Order Items",
	Columns: []model.Column{
		{Name: "id", Type: "int"},
		{Name: "order id", Type: "int"},
		{Name: "unique", Type: "int"},
		{Name: "a,b", Type: "int", Nullable: true},
		{Name: "x]y", Type: "int", Nullable: true},
	},
	ForeignKeys: []model.ForeignKey{
		{Name: model.Name{Generated: true}, Columns: []string{"order id"}, RefSchema: "dbo", RefTable: "Orders.v2",
			RefColumns: []string{"the id"}, OnDelete: "no action", OnUpdate: "no action"},
		{Name: model.Name{Name: "FK two"}, Columns: []string{"a,b", "x]y"}, RefSchema: "my schema", RefTable: "T",
			RefColumns: []string{"c,d", "e]f"}, OnDelete: "cascade", OnUpdate: "no action"},
	},
	Indexes: []model.Index{
		{Name: "IX one", Columns: []model.IndexColumn{{Name: "order id", Descending: true}, {Name: "unique"}},
			Include: []string{"a,b", "x]y"}},
	},
}
