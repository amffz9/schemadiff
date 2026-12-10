package schemafile

import (
	"flag"
	"os"
	"path/filepath"
	"testing"

	"github.com/amffz9/schemadiff/internal/model"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata")

// golden compares got with testdata/name, or rewrites the file with -update.
func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run go test ./... -update to create it)", err)
	}
	if string(got) != string(want) {
		t.Errorf("%s differs; run go test ./... -update and review the diff\ngot:\n%s", path, got)
	}
}

var generated = model.Name{Name: "DF__made__up__1A2B", Generated: true}

// The tables the SQL Server reader test reads, as the model holds them.
var customers = model.Table{
	Schema: "dbo", Name: "Customers",
	Columns: []model.Column{
		{Name: "id", Type: "int", Identity: &model.Identity{Seed: "1000", Increment: "5"}},
		{Name: "region", Type: "sqlserver:char(2)"},
		{Name: "code", Type: "string(20)", Collation: "Latin1_General_CS_AS"},
		{Name: "name", Type: "string(100)", Default: "(N'new')", DefaultName: model.Name{Name: "DF_Customers_name"}},
		{Name: "created", Type: "datetime(7)", Default: "(sysdatetime())", DefaultName: generated},
	},
	PrimaryKey: &model.Key{Name: model.Name{Name: "PK_Customers"}, Columns: []string{"id"}, Clustered: true},
	Uniques:    []model.Key{{Name: model.Name{Name: "UQ_Customers_code"}, Columns: []string{"region", "code"}}},
	Indexes: []model.Index{{
		Name: "UX_Customers_region_id", Unique: true,
		Columns: []model.IndexColumn{{Name: "region"}, {Name: "id"}},
	}},
	Checks: []model.Check{{Name: generated, Column: "code", Expression: "([code]<>N'')"}},
}

var orders = model.Table{
	Schema: "sales", Name: "Orders",
	Columns: []model.Column{
		{Name: "region", Type: "sqlserver:char(2)"},
		{Name: "number", Type: "int"},
		{Name: "customer_id", Type: "int", Nullable: true},
		{Name: "status", Type: "string(20)"},
		{Name: "total", Type: "decimal(19,4)"},
		{Name: "total_with_tax", Type: "decimal(22,5)", Nullable: true, Computed: "([total]*(1.2))", Persisted: true},
	},
	PrimaryKey: &model.Key{Name: model.Name{Name: "PK_Orders"}, Columns: []string{"region", "number"}},
	Indexes: []model.Index{
		{Name: "CX_Orders", Clustered: true, Columns: []model.IndexColumn{{Name: "number"}}},
		{
			Name: "IX_Orders_status", Columns: []model.IndexColumn{{Name: "status", Descending: true}, {Name: "number"}},
			Include: []string{"customer_id", "total"}, Filter: "([status]<>N'paid')",
		},
	},
	ForeignKeys: []model.ForeignKey{
		{Name: generated, Columns: []string{"customer_id"}, RefSchema: "dbo", RefTable: "Customers",
			RefColumns: []string{"id"}, OnDelete: "no action", OnUpdate: "no action"},
		{Name: model.Name{Name: "FK_Orders_Region"}, Columns: []string{"region", "customer_id"}, RefSchema: "dbo",
			RefTable: "Customers", RefColumns: []string{"region", "id"}, OnDelete: "cascade", OnUpdate: "cascade"},
	},
	Checks: []model.Check{{
		Name: model.Name{Name: "CK_Orders_status"}, Column: "status", Disabled: true,
		Expression: "([status]=N'paid' OR [status]=N'new')",
	}},
	Unsupported: []string{"nonclustered columnstore index CS_Orders"},
}

// A table where everything fits on the column lines.
var inventory = model.Table{
	Schema: "dbo", Name: "Inventory",
	Columns: []model.Column{
		{Name: "id", Type: "int", Identity: &model.Identity{Seed: "1", Increment: "1"}},
		{Name: "sku", Type: "string(40)"},
		{Name: "customer_id", Type: "int", Nullable: true},
		{Name: "count", Type: "int", Default: "((0))", DefaultName: generated},
		{Name: "note", Type: "string(max) 8bit", Nullable: true, Default: "('a: b # c')", DefaultName: generated},
	},
	PrimaryKey:  &model.Key{Name: generated, Columns: []string{"id"}, Clustered: true},
	Uniques:     []model.Key{{Name: generated, Columns: []string{"sku"}}},
	ForeignKeys: []model.ForeignKey{{Name: generated, Columns: []string{"customer_id"}, RefSchema: "dbo", RefTable: "Customers", RefColumns: []string{"id"}, OnDelete: "no action", OnUpdate: "no action"}},
}

func TestTableFile(t *testing.T) {
	for _, tbl := range []model.Table{customers, orders, inventory} {
		t.Run(tbl.Name, func(t *testing.T) {
			got, err := TableFile(tbl)
			if err != nil {
				t.Fatal(err)
			}
			golden(t, tbl.Schema+"."+tbl.Name+".yaml", got)
		})
	}
}

func TestStripOuter(t *testing.T) {
	tests := map[string]string{
		"(getdate())":      "getdate()",
		"((0))":            "(0)",
		"(N'new')":         "N'new'",
		"([a]+(1))":        "[a]+(1)",
		"([a])+([b])":      "([a])+([b])",
		"(N')(')":          "N')('",
		"([odd)name]>(0))": "[odd)name]>(0)",
		"plain":            "plain",
		"":                 "",
	}
	for in, want := range tests {
		if got := stripOuter(in); got != want {
			t.Errorf("stripOuter(%q) = %q, want %q", in, got, want)
		}
	}
}
