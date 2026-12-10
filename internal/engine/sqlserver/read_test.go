package sqlserver

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/amffz9/schemadiff/internal/diff"
	"github.com/amffz9/schemadiff/internal/model"
)

// readTestStatements create tables with every kind of key, index and constraint the model
// covers, plus some it does not.
var readTestStatements = []string{
	"CREATE SCHEMA sales",
	`CREATE TABLE dbo.Customers (
		id int IDENTITY(1000, 5) CONSTRAINT PK_Customers PRIMARY KEY,
		region char(2) NOT NULL,
		code nvarchar(20) COLLATE Latin1_General_CS_AS NOT NULL,
		name nvarchar(100) NOT NULL CONSTRAINT DF_Customers_name DEFAULT (N'new'),
		created datetime2 NOT NULL DEFAULT (sysdatetime()),
		CONSTRAINT UQ_Customers_code UNIQUE (region, code),
		CHECK (code <> N'')
	)`,
	"CREATE UNIQUE INDEX UX_Customers_region_id ON dbo.Customers (region, id)",
	`CREATE TABLE sales.Orders (
		region char(2) NOT NULL,
		number int NOT NULL,
		customer_id int NULL REFERENCES dbo.Customers (id),
		status nvarchar(20) NOT NULL CONSTRAINT CK_Orders_status CHECK (status IN (N'new', N'paid')),
		total decimal(19,4) NOT NULL,
		total_with_tax AS (total * 1.2) PERSISTED,
		CONSTRAINT PK_Orders PRIMARY KEY NONCLUSTERED (region, number),
		CONSTRAINT FK_Orders_Region FOREIGN KEY (region, customer_id)
			REFERENCES dbo.Customers (region, id) ON DELETE CASCADE ON UPDATE CASCADE
	)`,
	"CREATE INDEX IX_Orders_status ON sales.Orders (status DESC, number) INCLUDE (total, customer_id) WHERE status <> N'paid'",
	"CREATE CLUSTERED INDEX CX_Orders ON sales.Orders (number)",
	"CREATE NONCLUSTERED COLUMNSTORE INDEX CS_Orders ON sales.Orders (total)",
	"ALTER TABLE sales.Orders NOCHECK CONSTRAINT CK_Orders_status",
}

// TestReadDatabase creates tables with every kind of key, index and constraint the model covers,
// plus some it does not, and checks what the reader makes of them.
func TestReadDatabase(t *testing.T) {
	c := testConn(t)
	db := testDatabase(t, c, "ReadTest", readTestStatements...)

	// Generated names differ on every run, so they are compared only as being generated.
	for i := range db.Tables {
		blankGenerated(&db.Tables[i])
	}
	generated := model.Name{Generated: true}

	want := model.Database{Name: "ReadTest", Tables: []model.Table{
		{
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
			// SQL Server ties a check to its column when it mentions only that one, wherever it
			// was declared.
			Checks: []model.Check{{Name: generated, Column: "code", Expression: "([code]<>N'')"}},
		},
		{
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
		},
	}}

	for i := range want.Tables {
		if i >= len(db.Tables) {
			t.Fatalf("read %d tables, want %d", len(db.Tables), len(want.Tables))
		}
		got, w := db.Tables[i], want.Tables[i]
		if !reflect.DeepEqual(got, w) {
			t.Errorf("table %s.%s differs:\n%s", w.Schema, w.Name, differences(got, w))
		}
	}
	if len(db.Tables) != len(want.Tables) {
		t.Errorf("read %d tables, want %d", len(db.Tables), len(want.Tables))
	}
}

func blankGenerated(t *model.Table) {
	blank := func(n *model.Name) {
		if n.Generated {
			n.Name = ""
		}
	}
	for i := range t.Columns {
		blank(&t.Columns[i].DefaultName)
	}
	if t.PrimaryKey != nil {
		blank(&t.PrimaryKey.Name)
	}
	for i := range t.Uniques {
		blank(&t.Uniques[i].Name)
	}
	for i := range t.ForeignKeys {
		blank(&t.ForeignKeys[i].Name)
	}
	for i := range t.Checks {
		blank(&t.Checks[i].Name)
	}
}

// differences lists the fields of two tables that differ, one per line.
func differences(got, want model.Table) string {
	var s string
	g, w := reflect.ValueOf(got), reflect.ValueOf(want)
	for i := 0; i < g.NumField(); i++ {
		if !reflect.DeepEqual(g.Field(i).Interface(), w.Field(i).Interface()) {
			s += fmt.Sprintf("  %s:\n    got  %+v\n    want %+v\n", g.Type().Field(i).Name, g.Field(i).Interface(), w.Field(i).Interface())
		}
	}
	return s
}

// TestCreateRoundTrip creates the read test's tables, writes their CREATE script, runs it in a
// second database and checks that both read the same.
func TestCreateRoundTrip(t *testing.T) {
	c := testConn(t)
	src := testDatabase(t, c, "CreateSource", readTestStatements...)
	script, warnings := CreateScript(src.Tables)
	for _, w := range warnings {
		t.Errorf("warning: %s", w)
	}
	copied := testDatabase(t, c, "CreateCopy", script)
	r := diff.Compare(src, copied, diff.Options{})
	for _, d := range r.Differences {
		if !d.Note {
			t.Errorf("%s: %s: %q in the source, %q in the copy", d.Table, d.What, d.A, d.B)
		}
	}
	if t.Failed() {
		t.Logf("script:\n%s", script)
	}
}
