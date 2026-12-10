package sqlserver

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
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
	c, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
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
