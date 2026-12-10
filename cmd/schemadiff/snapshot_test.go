package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/amffz9/schemadiff/internal/engine/sqlserver"
	mssql "github.com/microsoft/go-mssqldb"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata")

func TestParseArgs(t *testing.T) {
	fs := flag.NewFlagSet("t", flag.ContinueOnError)
	out := fs.String("out", "", "")
	var dbs stringList
	fs.Var(&dbs, "db", "")
	pos, err := parseArgs(fs, []string{"dev", "--out", "snap", "--db", "Sales", "--db=Inventory"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(pos, []string{"dev"}) || *out != "snap" || !reflect.DeepEqual([]string(dbs), []string{"Sales", "Inventory"}) {
		t.Errorf("pos %v, out %q, dbs %v", pos, *out, dbs)
	}
}

func TestChooseDatabases(t *testing.T) {
	access := []sqlserver.Database{
		{Name: "master", Access: true, ViewDefinition: true},
		{Name: "Sales_Prod", Access: true, ViewDefinition: true},
		{Name: "Inventory", Access: true, ViewDefinition: false},
		{Name: "Orders", Access: false},
	}
	names := map[string]string{"Sales": "Sales_Prod"}

	got, err := chooseDatabases(nil, []string{"Sales"}, access, names)
	if err != nil || !reflect.DeepEqual(got, []string{"Sales"}) {
		t.Errorf("scope Sales: %v, %v", got, err)
	}
	if _, err := chooseDatabases([]string{"Inventory"}, nil, access, names); err == nil || !strings.Contains(err.Error(), "VIEW DEFINITION") {
		t.Errorf("Inventory without VIEW DEFINITION: err = %v", err)
	}
	if _, err := chooseDatabases([]string{"Orders", "Nope"}, nil, access, names); err == nil ||
		!strings.Contains(err.Error(), "Orders (no access)") || !strings.Contains(err.Error(), "Nope (no such database)") {
		t.Errorf("Orders and Nope: err = %v", err)
	}
	// With nothing named, every user database the login can enter, by its usual name; the one
	// without VIEW DEFINITION then stops the snapshot rather than being read partly.
	if _, err := chooseDatabases(nil, nil, access, names); err == nil || !strings.Contains(err.Error(), "Inventory") {
		t.Errorf("every database: err = %v", err)
	}
}

// TestSnapshotCommand runs schemadiff snapshot against the test server and compares every file
// it writes with testdata/snapshot.
func TestSnapshotCommand(t *testing.T) {
	dsn := os.Getenv("SCHEMADIFF_TEST_SQLSERVER")
	if dsn == "" {
		t.Skip("SCHEMADIFF_TEST_SQLSERVER is not set")
	}
	golden, err := filepath.Abs("testdata/snapshot")
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlserver", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ctx := context.Background()
	for _, s := range []string{
		"DROP DATABASE IF EXISTS SnapTest",
		"CREATE DATABASE SnapTest",
		"EXEC SnapTest.sys.sp_executesql N'CREATE SCHEMA sales'",
		`EXEC SnapTest.sys.sp_executesql N'CREATE TABLE dbo.Customers (
			id int IDENTITY PRIMARY KEY,
			code nvarchar(20) NOT NULL UNIQUE,
			name nvarchar(100) NOT NULL DEFAULT (N''new''),
			created datetime2(3) NOT NULL DEFAULT (sysdatetime()))'`,
		`EXEC SnapTest.sys.sp_executesql N'CREATE TABLE sales.Orders (
			id bigint IDENTITY(1000,1) CONSTRAINT PK_Orders PRIMARY KEY,
			customer_id int NOT NULL REFERENCES dbo.Customers (id),
			total numeric(19,4) NOT NULL CHECK (total >= 0),
			placed date NOT NULL,
			INDEX IX_Orders_placed (placed DESC) INCLUDE (total))'`,
	} {
		if err := execRetry(ctx, db, s); err != nil {
			t.Fatalf("%v\n%s", err, s)
		}
	}
	t.Cleanup(func() { dropDatabase(t, db, "SnapTest") })

	// A project folder whose config takes the connection string from the test variable, and
	// an empty config folder, so the user's own logins are not read.
	project := t.TempDir()
	cfg := "connections:\n  test:\n    engine: sqlserver\n    dsn_env: SCHEMADIFF_TEST_SQLSERVER\n" +
		"  copy:\n    engine: sqlserver\n    dsn_env: SCHEMADIFF_TEST_SQLSERVER\n    database_names: {SnapTest: SnapCopy}\n"
	if err := os.WriteFile(filepath.Join(project, "schemadiff.yaml"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Chdir(project)

	var stdout, stderr bytes.Buffer
	if code := run([]string{"snapshot", "test", "--out", "snap", "--db", "SnapTest"}, &stdout, &stderr); code != exitOK {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "Wrote 2 tables from 1 databases") {
		t.Errorf("message: %q", stderr.String())
	}

	// What snapshot writes, check reads without a problem.
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"check", "snap"}, &stdout, &stderr); code != exitOK || stdout.Len() > 0 {
		t.Errorf("check of the snapshot: exit %d\n%s%s", code, stdout.String(), stderr.String())
	}

	// A snapshot matches the database it was taken from.
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"diff", "snap", "test"}, &stdout, &stderr); code != exitOK {
		t.Errorf("diff of the snapshot with its database: exit %d\n%s%s", code, stdout.String(), stderr.String())
	}

	// The CREATE script for the snapshot, run in a new database, gives the same structure.
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"sql", "snap"}, &stdout, &stderr); code != exitOK {
		t.Fatalf("sql: exit %d\n%s", code, stderr.String())
	}
	script := stdout.String()
	for _, s := range []string{"DROP DATABASE IF EXISTS SnapCopy", "CREATE DATABASE SnapCopy"} {
		if err := execRetry(ctx, db, s); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { dropDatabase(t, db, "SnapCopy") })
	if _, err := db.ExecContext(ctx, "EXEC SnapCopy.sys.sp_executesql @p1", script); err != nil {
		t.Fatalf("running the CREATE script: %v\n%s", err, script)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"diff", "snap", "copy"}, &stdout, &stderr); code != exitOK {
		t.Errorf("diff of the snapshot with the database its script made: exit %d\n%s%s\nscript:\n%s",
			code, stdout.String(), stderr.String(), script)
	}

	// A hand-written schema that declares one table, with bare types and the design's
	// spellings, matches too; the other table is skipped.
	written := filepath.Join(project, "schema")
	for name, content := range map[string]string{
		"_schema.yaml": "format: 1\nengines: [sqlserver]\n",
		"SnapTest/dbo/Customers.yaml": "table: Customers\ncolumns:\n  id: int pk identity\n" +
			"  code: string not null unique\n  name: string(100) not null default 'new'\n" +
			"  created: datetime not null default now\n",
	} {
		os.MkdirAll(filepath.Dir(filepath.Join(written, name)), 0o755)
		if err := os.WriteFile(filepath.Join(written, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"diff", "schema", "test"}, &stdout, &stderr); code != exitOK ||
		!strings.Contains(stderr.String(), "1 tables are not in schema") {
		t.Errorf("diff of the written schema: exit %d\n%s%s", code, stdout.String(), stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"diff", "test", "schema"}, &stdout, &stderr); code != exitOK ||
		!strings.Contains(stderr.String(), "1 tables are not in schema") {
		t.Errorf("diff with the written schema second: exit %d\n%s%s", code, stdout.String(), stderr.String())
	}

	// A change to the database shows up.
	if err := execRetry(ctx, db, "EXEC SnapTest.sys.sp_executesql N'ALTER TABLE sales.Orders ADD note nvarchar(50) NULL'"); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	code := run([]string{"diff", "snap", "test"}, &stdout, &stderr)
	if want := "SnapTest.sales.Orders: column note only in test: string(50)"; code != exitFound || !strings.Contains(stdout.String(), want) {
		t.Errorf("diff after adding a column: exit %d, want %q in:\n%s%s", code, want, stdout.String(), stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"diff", "snap", "test", "--table", "customers"}, &stdout, &stderr); code != exitOK {
		t.Errorf("diff narrowed to Customers: exit %d\n%s%s", code, stdout.String(), stderr.String())
	}

	// The ALTER script for the copy, run there, brings it in line with the changed database.
	for _, stmt := range []string{"CREATE INDEX IX_Orders_note ON sales.Orders (note)", "ALTER TABLE sales.Orders ADD memo nvarchar(20) NULL"} {
		if err := execRetry(ctx, db, "EXEC SnapTest.sys.sp_executesql N'"+stmt+"'"); err != nil {
			t.Fatal(err)
		}
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"sql", "test", "copy", "--db", "SnapTest"}, &stdout, &stderr); code != exitOK {
		t.Fatalf("sql test copy: exit %d\n%s", code, stderr.String())
	}
	alter := stdout.String()
	if !strings.Contains(alter, "ALTER TABLE [sales].[Orders] ADD [note] nvarchar(50) NULL") ||
		!strings.Contains(alter, "CREATE NONCLUSTERED INDEX [IX_Orders_note]") || strings.Contains(alter, "CREATE TABLE") {
		t.Errorf("ALTER script:\n%s", alter)
	}
	if _, err := db.ExecContext(ctx, "EXEC SnapCopy.sys.sp_executesql @p1", alter); err != nil {
		t.Fatalf("running the ALTER script: %v\n%s", err, alter)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"diff", "test", "copy", "--db", "SnapTest"}, &stdout, &stderr); code != exitOK {
		t.Errorf("diff after the ALTER script: exit %d\n%s%s", code, stdout.String(), stderr.String())
	}

	// A wider column is changed in place.
	if err := execRetry(ctx, db, "EXEC SnapTest.sys.sp_executesql N'ALTER TABLE sales.Orders ALTER COLUMN memo nvarchar(80) NULL'"); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	run([]string{"sql", "test", "copy", "--db", "SnapTest"}, &stdout, &stderr)
	widen := stdout.String()
	if want := "ALTER TABLE [sales].[Orders] ALTER COLUMN [memo] nvarchar(80) NULL;"; !strings.Contains(widen, want) || strings.Contains(widen, "manual") {
		t.Fatalf("want only %q in:\n%s%s", want, widen, stderr.String())
	}
	if _, err := db.ExecContext(ctx, "EXEC SnapCopy.sys.sp_executesql @p1", widen); err != nil {
		t.Fatalf("running the script: %v\n%s", err, widen)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"diff", "test", "copy", "--db", "SnapTest"}, &stdout, &stderr); code != exitOK {
		t.Errorf("diff after widening: exit %d\n%s%s", code, stdout.String(), stderr.String())
	}

	// New constraints are added.
	for _, stmt := range []string{
		"ALTER TABLE sales.Orders ADD CONSTRAINT CK_Orders_memo CHECK (memo <> N''x'')",
		"ALTER TABLE sales.Orders ADD CONSTRAINT UQ_Orders_memo UNIQUE (memo)",
	} {
		if err := execRetry(ctx, db, "EXEC SnapTest.sys.sp_executesql N'"+stmt+"'"); err != nil {
			t.Fatalf("%v\n%s", err, stmt)
		}
	}
	stdout.Reset()
	stderr.Reset()
	run([]string{"sql", "test", "copy", "--db", "SnapTest"}, &stdout, &stderr)
	constraints := stdout.String()
	if !strings.Contains(constraints, "ADD CONSTRAINT [UQ_Orders_memo] UNIQUE") ||
		!strings.Contains(constraints, "ADD CONSTRAINT [CK_Orders_memo] CHECK") || strings.Contains(constraints, "manual") {
		t.Fatalf("constraint script:\n%s%s", constraints, stderr.String())
	}
	if _, err := db.ExecContext(ctx, "EXEC SnapCopy.sys.sp_executesql @p1", constraints); err != nil {
		t.Fatalf("running the script: %v\n%s", err, constraints)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"diff", "test", "copy", "--db", "SnapTest"}, &stdout, &stderr); code != exitOK {
		t.Errorf("diff after adding constraints: exit %d\n%s%s", code, stdout.String(), stderr.String())
	}

	// A changed index is rebuilt in place.
	if err := execRetry(ctx, db, "EXEC SnapTest.sys.sp_executesql N'CREATE INDEX IX_Orders_note ON sales.Orders (note, memo) WITH (DROP_EXISTING = ON)'"); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	run([]string{"sql", "test", "copy", "--db", "SnapTest"}, &stdout, &stderr)
	rebuild := stdout.String()
	if !strings.Contains(rebuild, "([note], [memo]) WITH (DROP_EXISTING = ON);") || strings.Contains(rebuild, "manual") {
		t.Fatalf("index script:\n%s%s", rebuild, stderr.String())
	}
	if _, err := db.ExecContext(ctx, "EXEC SnapCopy.sys.sp_executesql @p1", rebuild); err != nil {
		t.Fatalf("running the script: %v\n%s", err, rebuild)
	}

	// Renamed indexes and constraints are renamed in place.
	for _, stmt := range []string{
		"EXEC sp_rename N''sales.Orders.IX_Orders_note'', N''IX_Orders_note_memo'', N''INDEX''",
		"EXEC sp_rename N''sales.CK_Orders_memo'', N''CK_Orders_memo_set'', N''OBJECT''",
	} {
		if err := execRetry(ctx, db, "EXEC SnapTest.sys.sp_executesql N'"+stmt+"'"); err != nil {
			t.Fatalf("%v\n%s", err, stmt)
		}
	}
	stdout.Reset()
	stderr.Reset()
	run([]string{"sql", "test", "copy", "--db", "SnapTest"}, &stdout, &stderr)
	renames := stdout.String()
	if !strings.Contains(renames, "N'IX_Orders_note_memo', N'INDEX'") || !strings.Contains(renames, "N'CK_Orders_memo_set', N'OBJECT'") ||
		strings.Contains(renames, "manual") {
		t.Fatalf("rename script:\n%s%s", renames, stderr.String())
	}
	if _, err := db.ExecContext(ctx, "EXEC SnapCopy.sys.sp_executesql @p1", renames); err != nil {
		t.Fatalf("running the script: %v\n%s", err, renames)
	}

	// A default is added, then changed: the script drops the old one by the name SQL Server gave it.
	for i, def := range []string{"N''none''", "N''n/a''"} {
		if i > 0 {
			if err := execRetry(ctx, db, "EXEC SnapTest.sys.sp_executesql N'DECLARE @n sysname = (SELECT name FROM sys.default_constraints "+
				"WHERE parent_object_id = OBJECT_ID(''sales.Orders'')); EXEC(''ALTER TABLE sales.Orders DROP CONSTRAINT '' + @n)'"); err != nil {
				t.Fatal(err)
			}
		}
		if err := execRetry(ctx, db, "EXEC SnapTest.sys.sp_executesql N'ALTER TABLE sales.Orders ADD DEFAULT "+def+" FOR memo'"); err != nil {
			t.Fatal(err)
		}
		stdout.Reset()
		stderr.Reset()
		run([]string{"sql", "test", "copy", "--db", "SnapTest"}, &stdout, &stderr)
		script := stdout.String()
		if !strings.Contains(script, "ADD DEFAULT") || strings.Contains(script, "manual") {
			t.Fatalf("default script:\n%s%s", script, stderr.String())
		}
		if _, err := db.ExecContext(ctx, "EXEC SnapCopy.sys.sp_executesql @p1", script); err != nil {
			t.Fatalf("running the script: %v\n%s", err, script)
		}
		stdout.Reset()
		stderr.Reset()
		if code := run([]string{"diff", "test", "copy", "--db", "SnapTest"}, &stdout, &stderr); code != exitOK {
			t.Errorf("diff after setting a default: exit %d\n%s%s", code, stdout.String(), stderr.String())
		}
	}

	if *update {
		os.RemoveAll(golden)
	}
	err = filepath.WalkDir("snap", func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() == "_schema.yaml" {
			return err // the manifest holds the time and server version, which change
		}
		got, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel("snap", path)
		want := filepath.Join(golden, rel)
		if *update {
			os.MkdirAll(filepath.Dir(want), 0o755)
			return os.WriteFile(want, got, 0o644)
		}
		w, err := os.ReadFile(want)
		if err != nil || !bytes.Equal(got, w) {
			t.Errorf("%s differs from %s (run with -update and review the diff):\n%s", rel, want, got)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// execRetry runs a statement, running it again when SQL Server picks it as a deadlock victim.
// Test packages run at the same time, and creating and dropping databases at once can deadlock.
func execRetry(ctx context.Context, db *sql.DB, query string) error {
	var err error
	// Dropping a database deadlocks with another test package listing databases at the same
	// time; SQL Server makes the drop the victim, so wait a little longer each time and retry.
	wait := 100 * time.Millisecond
	for range 10 {
		_, err = db.ExecContext(ctx, query)
		var me mssql.Error
		if !errors.As(err, &me) || me.Number != 1205 {
			return err
		}
		time.Sleep(wait)
		wait = min(2*wait, 2*time.Second)
	}
	return err
}

// dropDatabase drops a test database when the test ends, saying so if it cannot.
func dropDatabase(t *testing.T, db *sql.DB, name string) {
	if err := execRetry(context.Background(), db, "DROP DATABASE IF EXISTS "+name); err != nil {
		t.Logf("could not drop %s: %v", name, err)
	}
}

func TestCheckCommand(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"_schema.yaml":          "format: 1\nengines: [sqlserver]\n",
		"Sales/dbo/Orders.yaml": "table: Orders\ncolumns:\n  id: int pk\n  total: mony\n",
	}
	for name, content := range files {
		path := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var stdout, stderr bytes.Buffer
	code := run([]string{"check", dir}, &stdout, &stderr)
	if code != exitFound || !strings.Contains(stdout.String(), `unknown type "mony"`) {
		t.Errorf("exit %d, output %q", code, stdout.String())
	}
	if code := run([]string{"check", t.TempDir()}, &stdout, &stderr); code != exitError {
		t.Errorf("check of a folder without a manifest: exit %d, want %d", code, exitError)
	}

	// A schema for two engines warns about a type one of them lacks; --strict makes that an error.
	two := t.TempDir()
	for name, content := range map[string]string{
		"_schema.yaml":          "format: 1\nengines: [sqlserver, mysql]\n",
		"Sales/dbo/Orders.yaml": "table: Orders\ncolumns:\n  id: int pk\n  total: sqlserver:money\n",
	} {
		path := filepath.Join(two, name)
		os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	stdout.Reset()
	if code := run([]string{"check", two}, &stdout, &stderr); code != exitOK ||
		!strings.Contains(stdout.String(), "warning: column total: type sqlserver:money has no equivalent on mysql") {
		t.Errorf("exit %d, output %q", code, stdout.String())
	}
	if code := run([]string{"check", two, "--strict"}, &stdout, &stderr); code != exitFound {
		t.Errorf("--strict: exit %d, want %d", code, exitFound)
	}
	stdout.Reset()
	if code := run([]string{"check", two, "--format", "json"}, &stdout, &stderr); code != exitOK {
		t.Errorf("--format json: exit %d", code)
	}
	var report struct {
		Tables   int
		Problems []struct {
			File, Message string
			Warning       bool
		}
	}
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("%v\n%s", err, stdout.String())
	}
	if report.Tables != 1 || len(report.Problems) != 1 || !report.Problems[0].Warning ||
		report.Problems[0].File != "Sales/dbo/Orders.yaml" {
		t.Errorf("json report: %+v", report)
	}
}
