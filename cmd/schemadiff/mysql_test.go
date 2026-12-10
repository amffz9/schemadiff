package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
)

// TestMySQLCommands takes a snapshot of a MySQL database, checks it, compares it with the
// database, then changes the database and compares again.
func TestMySQLCommands(t *testing.T) {
	dsn := os.Getenv("SCHEMADIFF_TEST_MYSQL")
	if dsn == "" {
		t.Skip("SCHEMADIFF_TEST_MYSQL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for _, s := range []string{
		"DROP DATABASE IF EXISTS ShopTest",
		"CREATE DATABASE ShopTest CHARACTER SET utf8mb4",
		`CREATE TABLE ShopTest.Customers (id int AUTO_INCREMENT PRIMARY KEY, code varchar(20) NOT NULL UNIQUE,
			name varchar(100) NOT NULL DEFAULT 'new', points int unsigned NOT NULL DEFAULT 0,
			note varchar(50) CHARACTER SET cp1251 NOT NULL)`,
		`CREATE TABLE ShopTest.Orders (id bigint AUTO_INCREMENT PRIMARY KEY, customer_id int NOT NULL,
			status enum('new','paid') NOT NULL DEFAULT 'new', placed datetime(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
			FOREIGN KEY (customer_id) REFERENCES Customers (id), CHECK (status <> 'void'))`,
	} {
		if _, err := db.ExecContext(ctx, s); err != nil {
			t.Fatalf("%v\n%s", err, s)
		}
	}
	t.Cleanup(func() {
		if _, err := db.ExecContext(context.Background(), "DROP DATABASE IF EXISTS ShopTest"); err != nil {
			t.Logf("could not drop ShopTest: %v", err)
		}
	})

	project := t.TempDir()
	t.Chdir(project)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	// The scope keeps out databases that other packages' tests create on the same server meanwhile.
	cfg := "connections:\n  shop:\n    engine: mysql\n    dsn_env: SCHEMADIFF_TEST_MYSQL\nscope:\n  databases: [ShopTest]\n"
	if err := os.WriteFile("schemadiff.yaml", []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	runOK := func(want int, args ...string) string {
		t.Helper()
		stdout.Reset()
		stderr.Reset()
		if code := run(args, &stdout, &stderr); code != want {
			t.Fatalf("%v: exit %d, want %d\n%s%s", args, code, want, stdout.String(), stderr.String())
		}
		return stdout.String()
	}
	if out := runOK(exitOK, "conntest", "shop"); !strings.Contains(out, "MySQL") || !strings.Contains(out, "ShopTest") {
		t.Errorf("conntest:\n%s", out)
	}
	runOK(exitOK, "snapshot", "shop", "--out", "snap", "--db", "ShopTest")
	orders, err := os.ReadFile(filepath.Join("snap", "ShopTest", "Orders.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"id: bigint pk identity", "-> Customers.id", "status: mysql:enum('new','paid') not null default 'new'", "default CURRENT_TIMESTAMP(3)"} {
		if !strings.Contains(string(orders), want) {
			t.Errorf("Orders.yaml lacks %q:\n%s", want, orders)
		}
	}
	runOK(exitOK, "check", "snap")
	if out := runOK(exitOK, "sql", "snap", "--table", "orders"); !strings.Contains(out, "CREATE TABLE `Orders`") ||
		strings.Contains(out, "CREATE TABLE `Customers`") {
		t.Errorf("sql narrowed to Orders:\n%s", out)
	}
	if out := runOK(exitOK, "sql", "snap"); !strings.Contains(out, "CREATE TABLE `Orders`") ||
		!strings.Contains(out, "`points` int unsigned NOT NULL DEFAULT 0") {
		t.Errorf("sql for the MySQL snapshot:\n%s", out)
	}
	runOK(exitOK, "diff", "snap", "shop")

	if _, err := db.ExecContext(ctx, "ALTER TABLE ShopTest.Customers MODIFY name varchar(120) NOT NULL DEFAULT 'new'"); err != nil {
		t.Fatal(err)
	}
	out := runOK(exitFound, "diff", "snap", "shop")
	if want := "ShopTest.Customers: column name type: string(100) in snap, string(120) in shop"; !strings.Contains(out, want) {
		t.Errorf("want %q in:\n%s", want, out)
	}
	// Widening a column of a snapshot is left to a person: only a live database gives its
	// character set, which MODIFY COLUMN must restate.
	if out := runOK(exitOK, "sql", "shop", "snap"); !strings.Contains(out,
		"-- manual: Customers: change column name: restating it needs its character set") {
		t.Errorf("sql shop snap:\n%s", out)
	}
	if out := runOK(exitOK, "sql", "snap", "shop", "--table", "orders"); out != "" {
		t.Errorf("Orders matches, so no SQL is due:\n%s", out)
	}
	if out := runOK(exitOK, "sql", "snap", "shop", "--table", "c*"); strings.Contains(out, "table") {
		t.Errorf("no table is only in shop:\n%s", out)
	}
	if _, err := db.ExecContext(ctx, "CREATE TABLE ShopTest.Extra (id int PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	if out := runOK(exitOK, "sql", "snap", "shop"); !strings.Contains(out, "-- manual: table Extra only in shop") {
		t.Errorf("want the extra table listed:\n%s", out)
	}
	if _, err := db.ExecContext(ctx, "DROP TABLE ShopTest.Extra"); err != nil {
		t.Fatal(err)
	}
	var report struct {
		A, B        string
		Differences []struct{ Database, Table, What, A, B string }
	}
	if err := json.Unmarshal([]byte(runOK(exitFound, "diff", "snap", "shop", "--format", "json")), &report); err != nil {
		t.Fatal(err)
	}
	if len(report.Differences) != 1 || report.A != "snap" || report.B != "shop" {
		t.Fatalf("json report: %+v", report)
	}
	if d := report.Differences[0]; d.Database != "ShopTest" || d.Table != "Customers" || d.What != "column name type" ||
		d.A != "string(100)" || d.B != "string(120)" {
		t.Errorf("json difference: %+v", d)
	}

	// A written schema that renames a column: sql writes the rename, and once it has run the
	// schema matches.
	for name, content := range map[string]string{
		"schema/_schema.yaml": "format: 1\nengines: [mysql]\n",
		"schema/ShopTest/Customers.yaml": "table: Customers\ncolumns:\n  id: int pk identity\n" +
			"  code: string(20) not null unique\n  full_name:\n    type: string(120)\n    nullable: false\n" +
			"    default: \"'new'\"\n    was: name\n  points: mysql:int unsigned not null default 0\n" +
			"  note: string(50) 8bit not null collate cp1251_general_ci\n",
	} {
		os.MkdirAll(filepath.Dir(name), 0o755)
		if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	rename := runOK(exitOK, "sql", "schema", "shop")
	if want := "ALTER TABLE `Customers` RENAME COLUMN `name` TO `full_name`;"; !strings.Contains(rename, want) || strings.Contains(rename, "manual") {
		t.Errorf("want only %q in:\n%s", want, rename)
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	for _, stmt := range []string{"USE ShopTest", strings.TrimSuffix(strings.TrimSpace(strings.SplitN(rename, "\n", 3)[2]), ";")} {
		if _, err := conn.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("%v\n%s", err, stmt)
		}
	}
	runOK(exitOK, "diff", "schema", "shop")

	// Defaults change in place: a new literal, then a current-time default dropped and restored.
	// Each round rewrites a schema file, runs the generated statements and expects a match.
	snapOrders, err := os.ReadFile(filepath.Join("snap", "ShopTest", "Orders.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	customers, err := os.ReadFile(filepath.Join("schema", "ShopTest", "Customers.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, round := range []struct{ file, from, to, want string }{
		{"Customers.yaml", "points: mysql:int unsigned not null default 0", "points: mysql:int unsigned not null default 5",
			"ALTER COLUMN `points` SET DEFAULT 5"},
		// A column with a unique key on it is widened in place; MySQL keeps the key.
		{"Customers.yaml", "code: string(20) not null unique", "code: string(40) not null unique",
			"MODIFY COLUMN `code` varchar(40) COLLATE utf8mb4_0900_ai_ci NOT NULL"},
		// Widening keeps the column's character set, which the type alone does not say.
		{"Customers.yaml", "note: string(50) 8bit not null collate", "note: string(80) 8bit collate",
			"MODIFY COLUMN `note` varchar(80) COLLATE cp1251_general_ci NULL"},
		{"Orders.yaml", "placed: datetime(3) not null default CURRENT_TIMESTAMP(3)", "placed: datetime(3) not null",
			"ALTER COLUMN `placed` DROP DEFAULT"},
		{"Orders.yaml", "placed: datetime(3) not null default CURRENT_TIMESTAMP(3)", "placed: datetime(3) not null default now",
			"MODIFY COLUMN `placed` datetime(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3)"},
		// The index a foreign key needs is rebuilt in one statement.
		{"Orders.yaml", "- customer_id: customer_id\n", "- customer_id: customer_id, status\n",
			"DROP INDEX `customer_id`, ADD INDEX `customer_id` (`customer_id`, `status`)"},
		{"Orders.yaml", "- customer_id: customer_id\n", "- IX_Orders_customer: customer_id, status\n",
			"RENAME INDEX `customer_id` TO `IX_Orders_customer`"},
	} {
		base := customers
		if round.file == "Orders.yaml" {
			base = snapOrders
		}
		if !strings.Contains(string(base), round.from) {
			t.Fatalf("%s lacks %q:\n%s", round.file, round.from, base)
		}
		content := strings.Replace(string(base), round.from, round.to, 1)
		if round.file == "Customers.yaml" {
			// Customers rounds build on one another; a later one would otherwise narrow a column
			// an earlier one widened.
			customers = []byte(content)
		}
		if err := os.WriteFile(filepath.Join("schema", "ShopTest", round.file), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		script := runOK(exitOK, "sql", "schema", "shop")
		if !strings.Contains(script, round.want) || strings.Contains(script, "manual") {
			t.Fatalf("want only %q in:\n%s", round.want, script)
		}
		for _, stmt := range strings.Split(script, ";\n") {
			var lines []string
			for _, line := range strings.Split(stmt, "\n") {
				if !strings.HasPrefix(line, "--") {
					lines = append(lines, line)
				}
			}
			if stmt = strings.TrimSpace(strings.Join(lines, "\n")); stmt != "" {
				if _, err := conn.ExecContext(ctx, stmt); err != nil {
					t.Fatalf("%v\n%s", err, stmt)
				}
			}
		}
		if out := runOK(exitOK, "diff", "schema", "shop"); out != "" {
			t.Errorf("after %q:\n%s", round.want, out)
		}
	}
}
