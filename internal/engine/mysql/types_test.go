package mysql

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// typeCases lists MySQL's types: how a column declares it, and how the YAML format spells what
// information_schema then reports. The type test creates one column for each.
var typeCases = []struct {
	declared string
	want     string
}{
	{"int", "int"},
	{"bigint", "bigint"},
	{"smallint", "smallint"},
	{"int unsigned", "mysql:int unsigned"},
	{"bigint unsigned", "mysql:bigint unsigned"},
	{"tinyint", "mysql:tinyint"},
	{"tinyint(1)", "bool"},
	{"bool", "bool"},
	{"tinyint unsigned", "mysql:tinyint unsigned"},
	{"mediumint", "mysql:mediumint"},
	{"decimal(19,4)", "decimal(19,4)"},
	{"decimal", "decimal(10,0)"},
	{"numeric(10,2)", "decimal(10,2)"},
	{"double", "float"},
	{"real", "float"},
	{"float", "mysql:float"},
	{"varchar(50)", "string(50)"},
	{"varchar(50) CHARACTER SET latin1", "string(50) 8bit"},
	{"longtext", "string(max)"},
	{"longtext CHARACTER SET latin1", "string(max) 8bit"},
	{"char(36)", "mysql:char(36)"},
	{"text", "mysql:text"},
	{"tinytext", "mysql:tinytext"},
	{"mediumtext", "mysql:mediumtext"},
	{"varbinary(16)", "binary(16)"},
	{"longblob", "binary(max)"},
	{"binary(16)", "mysql:binary(16)"},
	{"blob", "mysql:blob"},
	{"date", "date"},
	{"time", "time(0)"},
	{"time(3)", "time(3)"},
	{"datetime", "datetime(0)"},
	{"datetime(6)", "datetime(6)"},
	{"timestamp(3) NULL", "mysql:timestamp(3)"},
	{"year", "mysql:year"},
	{"json", "mysql:json"},
	{"enum('new','paid')", "mysql:enum('new','paid')"},
	{"set('a','b')", "mysql:set('a','b')"},
	{"bit(3)", "mysql:bit(3)"},
	{"geometry", "mysql:geometry"},
	{"point", "mysql:point"},
}

func testConn(t *testing.T) *Conn {
	t.Helper()
	dsn := os.Getenv("SCHEMADIFF_TEST_MYSQL")
	if dsn == "" {
		t.Skip("SCHEMADIFF_TEST_MYSQL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	// Tests set up their databases through it, so it can write; TestOpenIsReadOnly checks Open.
	c, err := open(ctx, dsn, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func TestOpenIsReadOnly(t *testing.T) {
	dsn := os.Getenv("SCHEMADIFF_TEST_MYSQL")
	if dsn == "" {
		t.Skip("SCHEMADIFF_TEST_MYSQL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	t.Cleanup(func() { dropDatabase(t, testConn(t), "ReadOnlyTest") })
	for _, s := range []string{"CREATE DATABASE ReadOnlyTest", "CREATE TABLE mysql.read_only_test (a int)"} {
		if _, err := c.db.ExecContext(ctx, s); err == nil || !strings.Contains(err.Error(), "READ ONLY") {
			t.Errorf("%s: err = %v, want a read-only refusal", s, err)
		}
	}
}

func TestOpenHidesPassword(t *testing.T) {
	const password = "Hunter2-unlikely"
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, dsn := range []string{
		"root:" + password + "@tcp(127.0.0.1:1)/?timeout=2s",
		"root:" + password + "@bogus(127.0.0.1)/x?%zz",
	} {
		_, err := Open(ctx, dsn)
		if err == nil || strings.Contains(err.Error(), password) {
			t.Errorf("Open: err = %v; want an error without the password", err)
		}
	}
}

// TestTypes creates a table with a column of every type, reads it back from information_schema
// and checks each column's YAML spelling.
func TestTypes(t *testing.T) {
	c := testConn(t)
	ctx := context.Background()
	var cols []string
	for i, tc := range typeCases {
		cols = append(cols, fmt.Sprintf("c%d %s", i, tc.declared))
	}
	for _, s := range []string{
		"DROP DATABASE IF EXISTS TypeTest",
		"CREATE DATABASE TypeTest CHARACTER SET utf8mb4",
		"CREATE TABLE TypeTest.AllTypes (" + strings.Join(cols, ", ") + ")",
	} {
		if _, err := c.db.ExecContext(ctx, s); err != nil {
			t.Fatalf("%v\n%s", err, s)
		}
	}
	t.Cleanup(func() { dropDatabase(t, c, "TypeTest") })

	got, err := c.readColumns(ctx, "TypeTest")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(typeCases) {
		t.Fatalf("read %d columns, want %d", len(got), len(typeCases))
	}
	for i, tc := range typeCases {
		y, err := yamlType(got[i].Type)
		if err != nil {
			t.Errorf("%s: %v", tc.declared, err)
			continue
		}
		if y != tc.want {
			t.Errorf("%s: got %q, want %q (catalog: %+v)", tc.declared, y, tc.want, got[i].Type)
		}
	}
}

// dropDatabase drops a test database when the test ends, saying so if it cannot.
func dropDatabase(t *testing.T, c *Conn, name string) {
	if _, err := c.db.ExecContext(context.Background(), "DROP DATABASE IF EXISTS "+name); err != nil {
		t.Logf("could not drop %s: %v", name, err)
	}
}
