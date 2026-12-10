package mysql

import (
	"context"
	"strings"
	"testing"

	"github.com/amffz9/schemadiff/internal/diff"
	"github.com/amffz9/schemadiff/internal/model"
)

// readTestTables create tables with every kind of key, index and constraint the model covers.
var readTestTables = []string{
	`CREATE TABLE Customers (
		id int AUTO_INCREMENT PRIMARY KEY,
		code varchar(20) NOT NULL UNIQUE,
		region char(2) NOT NULL,
		name varchar(100) NOT NULL DEFAULT 'new',
		legacy_name varchar(100) CHARACTER SET latin1 COLLATE latin1_general_ci NULL,
		active bool NOT NULL DEFAULT 1,
		created datetime(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
		CONSTRAINT UQ_Customers_region_id UNIQUE (region, id)
	)`,
	`CREATE TABLE Orders (
		id bigint NOT NULL,
		line int NOT NULL,
		customer_id int NOT NULL,
		region char(2) NOT NULL,
		status varchar(20) NOT NULL DEFAULT 'new',
		total decimal(19,4) NULL,
		tax decimal(19,4) AS (total * 0.2) STORED,
		note text NULL,
		PRIMARY KEY (id, line),
		CONSTRAINT FK_Orders_customer FOREIGN KEY (region, customer_id)
			REFERENCES Customers (region, id) ON DELETE CASCADE,
		FOREIGN KEY (customer_id) REFERENCES Customers (id),
		CONSTRAINT CK_Orders_status CHECK (status <> 'void'),
		CHECK (total >= 0),
		INDEX IX_Orders_status (status DESC, customer_id),
		INDEX IX_Orders_note (note(20))
	)`,
}

// makeDatabase creates a database and runs the statements in it.
func makeDatabase(t *testing.T, c *Conn, name string, statements ...string) {
	t.Helper()
	ctx := context.Background()
	conn, err := c.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	for _, s := range append([]string{
		"DROP DATABASE IF EXISTS " + name,
		"CREATE DATABASE " + name + " CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_ai_ci",
		"USE " + name,
	}, statements...) {
		if _, err := conn.ExecContext(ctx, s); err != nil {
			t.Fatalf("%v\n%s", err, s)
		}
	}
	t.Cleanup(func() { c.db.ExecContext(context.Background(), "DROP DATABASE IF EXISTS "+name) })
}

func TestReadDatabase(t *testing.T) {
	c := testConn(t)
	ctx := context.Background()
	makeDatabase(t, c, "ReadTest", readTestTables...)

	got, err := c.ReadDatabase(ctx, "ReadTest")
	if err != nil {
		t.Fatal(err)
	}
	unnamed := model.Name{Generated: true}
	want := model.Database{Name: "ReadTest", Tables: []model.Table{
		{Name: "Customers",
			Columns: []model.Column{
				{Name: "id", Type: "int", Identity: &model.Identity{Seed: "1", Increment: "1"}},
				{Name: "code", Type: "string(20)"},
				{Name: "region", Type: "mysql:char(2)"},
				{Name: "name", Type: "string(100)", Default: "'new'"},
				{Name: "legacy_name", Type: "string(100) 8bit", Nullable: true, Collation: "latin1_general_ci"},
				{Name: "active", Type: "bool", Default: "1"},
				{Name: "created", Type: "datetime(3)", Default: "now"},
			},
			PrimaryKey: &model.Key{Name: unnamed, Columns: []string{"id"}, Clustered: true},
			Uniques: []model.Key{
				{Name: unnamed, Columns: []string{"code"}},
				{Name: model.Name{Name: "UQ_Customers_region_id"}, Columns: []string{"region", "id"}},
			},
		},
		{Name: "Orders",
			Columns: []model.Column{
				{Name: "id", Type: "bigint"},
				{Name: "line", Type: "int"},
				{Name: "customer_id", Type: "int"},
				{Name: "region", Type: "mysql:char(2)"},
				{Name: "status", Type: "string(20)", Default: "'new'"},
				{Name: "total", Type: "decimal(19,4)", Nullable: true},
				{Name: "tax", Type: "decimal(19,4)", Nullable: true, Computed: "total * 0.2", Persisted: true},
				{Name: "note", Type: "mysql:text", Nullable: true},
			},
			PrimaryKey: &model.Key{Name: unnamed, Columns: []string{"id", "line"}, Clustered: true},
			ForeignKeys: []model.ForeignKey{
				{Name: unnamed, Columns: []string{"customer_id"}, RefTable: "Customers", RefColumns: []string{"id"},
					OnDelete: "no action", OnUpdate: "no action"},
				{Name: model.Name{Name: "FK_Orders_customer"}, Columns: []string{"region", "customer_id"},
					RefTable: "Customers", RefColumns: []string{"region", "id"}, OnDelete: "cascade", OnUpdate: "no action"},
			},
			Checks: []model.Check{
				{Name: model.Name{Name: "CK_Orders_status"}, Expression: "status <> 'void'"},
				{Name: unnamed, Expression: "total >= 0"},
			},
			Indexes: []model.Index{
				// MySQL adds an index for each foreign key that has none.
				{Name: "customer_id", Columns: []model.IndexColumn{{Name: "customer_id"}}},
				{Name: "FK_Orders_customer", Columns: []model.IndexColumn{{Name: "region"}, {Name: "customer_id"}}},
				{Name: "IX_Orders_status", Columns: []model.IndexColumn{{Name: "status", Descending: true}, {Name: "customer_id"}}},
			},
			Unsupported: []string{"prefix index IX_Orders_note"},
		},
	}}
	r := diff.Compare(want, got, diff.Options{})
	for _, d := range r.Differences {
		t.Errorf("%s: %s: want %q, got %q", d.Table, d.What, d.A, d.B)
	}
	if t.Failed() {
		t.Logf("read: %+v", got)
	}
}

// TestCreateRoundTrip creates the read test's tables, writes their CREATE script, runs it in a
// second database and checks that both read the same.
func TestCreateRoundTrip(t *testing.T) {
	c := testConn(t)
	ctx := context.Background()
	makeDatabase(t, c, "CreateSource", readTestTables...)
	src, err := c.ReadDatabase(ctx, "CreateSource")
	if err != nil {
		t.Fatal(err)
	}
	script, warnings := CreateScript(src.Tables)
	for _, w := range warnings {
		t.Errorf("warning: %s", w)
	}
	var statements []string
	for _, s := range strings.Split(script, ";\n") {
		var lines []string
		for _, line := range strings.Split(s, "\n") {
			if !strings.HasPrefix(line, "--") {
				lines = append(lines, line)
			}
		}
		if s = strings.TrimSpace(strings.Join(lines, "\n")); s != "" {
			statements = append(statements, s)
		}
	}
	makeDatabase(t, c, "CreateCopy", statements...)
	copied, err := c.ReadDatabase(ctx, "CreateCopy")
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range diff.Compare(src, copied, diff.Options{}).Differences {
		if !d.Note {
			t.Errorf("%s: %s: %q in the source, %q in the copy", d.Table, d.What, d.A, d.B)
		}
	}
	if t.Failed() {
		t.Logf("script:\n%s", script)
	}
}
