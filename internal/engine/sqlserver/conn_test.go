package sqlserver

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/amffz9/schemadiff/internal/model"
	mssql "github.com/microsoft/go-mssqldb"
)

// testConn connects to the test server, or skips the test when none is set up.
// Start one with scripts/testdb up and run the tests with scripts/testdb run go test ./...
func testConn(t *testing.T) *Conn {
	t.Helper()
	dsn := os.Getenv("SCHEMADIFF_TEST_SQLSERVER")
	if dsn == "" {
		t.Skip("SCHEMADIFF_TEST_SQLSERVER is not set")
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
	admin := testConn(t)
	dsn := os.Getenv("SCHEMADIFF_TEST_SQLSERVER")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		admin.db.ExecContext(context.Background(), "DROP DATABASE IF EXISTS ReadOnlyTest; DROP TABLE IF EXISTS tempdb.dbo.read_only_test")
	})
	if _, err := c.db.ExecContext(ctx, "CREATE DATABASE ReadOnlyTest"); err == nil {
		t.Error("CREATE DATABASE succeeded on a read-only connection")
	}
	// A table can be made, but it is gone once the connection closes.
	if _, err := c.db.ExecContext(ctx, "CREATE TABLE tempdb.dbo.read_only_test (a int)"); err != nil {
		t.Fatal(err)
	}
	c.Close()
	var left int
	if err := admin.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM tempdb.sys.tables WHERE name = 'read_only_test'").Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != 0 {
		t.Error("a table made on a read-only connection outlived it")
	}
}

func TestOpenHidesPassword(t *testing.T) {
	const password = "Hunter2-unlikely"
	tests := []struct {
		name string
		dsn  string
	}{
		{"bad URL", "sqlserver://sa:" + password + "@local host:%zz"},                             // notsecret
		{"bad option", "server=localhost;user id=sa;password=" + password + ";encrypt=maybe"},     // notsecret
		{"nothing listening", "sqlserver://sa:" + password + "@127.0.0.1:1?connection+timeout=2"}, // notsecret
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			c, err := Open(ctx, tt.dsn)
			if err == nil {
				c.Close()
				t.Fatal("Open succeeded, want an error")
			}
			if strings.Contains(err.Error(), password) {
				t.Errorf("error shows the password: %v", err)
			}
		})
	}
}

func TestServerAndDatabases(t *testing.T) {
	c := testConn(t)
	ctx := context.Background()

	s, err := c.Server(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if s.Version == "" || s.Login == "" {
		t.Errorf("Server() = %+v, want a version and a login", s)
	}

	dbs, err := c.Databases(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var master *Database
	for i := range dbs {
		if dbs[i].Name == "master" {
			master = &dbs[i]
		}
	}
	if master == nil || !master.Access || !master.ViewDefinition {
		t.Errorf("Databases() = %+v, want master with access and VIEW DEFINITION", dbs)
	}
}

// testDatabase creates a fresh database on the test server, runs each statement in it, and
// returns what ReadDatabase reads from it. The database is dropped when the test ends.
func testDatabase(t *testing.T, c *Conn, name string, statements ...string) model.Database {
	t.Helper()
	ctx := context.Background()
	exec := func(query string, args ...any) {
		t.Helper()
		if err := execRetry(ctx, c.db, query, args...); err != nil {
			t.Fatalf("%v\n%s", err, query)
		}
	}
	drop := "DROP DATABASE IF EXISTS " + quoteName(name)
	exec(drop)
	exec("CREATE DATABASE " + quoteName(name))
	t.Cleanup(func() {
		if err := execRetry(context.Background(), c.db, drop); err != nil {
			t.Logf("could not drop %s: %v", name, err)
		}
	})
	for _, s := range statements {
		// Each statement runs in its own batch inside the database, as CREATE TYPE must
		// come before the table that uses it.
		exec("EXEC "+quoteName(name)+".sys.sp_executesql @p1", s)
	}

	db, err := c.ReadDatabase(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	return db
}

// execRetry runs a statement, running it again when SQL Server picks it as a deadlock victim.
// Test packages run at the same time, and creating and dropping databases at once can deadlock.
func execRetry(ctx context.Context, db *sql.DB, query string, args ...any) error {
	var err error
	// Dropping a database deadlocks with another test package listing databases at the same
	// time; SQL Server makes the drop the victim, so wait a little longer each time and retry.
	wait := 100 * time.Millisecond
	for range 10 {
		_, err = db.ExecContext(ctx, query, args...)
		var me mssql.Error
		if !errors.As(err, &me) || me.Number != 1205 {
			return err
		}
		time.Sleep(wait)
		wait = min(2*wait, 2*time.Second)
	}
	return err
}
