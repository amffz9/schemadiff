// Package mysql reads database structure from MySQL's information_schema.
package mysql

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/amffz9/schemadiff/internal/engine"
	driver "github.com/go-sql-driver/mysql"
)

// Conn is an open connection to one MySQL server.
type Conn struct {
	db *sql.DB
}

// Open parses the connection string, connects and checks that the connection works. The session
// is read-only, so the server refuses any change, DDL included, whatever the login may do.
func Open(ctx context.Context, dsn string) (*Conn, error) {
	return open(ctx, dsn, true)
}

// open is Open, with a choice for tests that must set up databases.
func open(ctx context.Context, dsn string, readOnly bool) (*Conn, error) {
	cfg, err := driver.ParseDSN(dsn)
	if err != nil {
		// The driver's message can quote the connection string, password included.
		return nil, errors.New("the connection string is not valid (details hidden, as they may include the password)")
	}
	if readOnly {
		if cfg.Params == nil {
			cfg.Params = map[string]string{}
		}
		// The driver sets each parameter on every connection it opens.
		cfg.Params["transaction_read_only"] = "1"
	}
	connector, err := driver.NewConnector(cfg)
	if err != nil {
		return nil, errors.New("the connection string is not valid (details hidden, as they may include the password)")
	}
	db := sql.OpenDB(connector)
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("connecting to %s: %w", cfg.Addr, err)
	}
	return &Conn{db: db}, nil
}

// Close closes the connection.
func (c *Conn) Close() error {
	return c.db.Close()
}

// Server describes the server and the connection.
func (c *Conn) Server(ctx context.Context) (engine.Server, error) {
	var s engine.Server
	err := c.db.QueryRowContext(ctx, "SELECT VERSION(), @@version_comment, CURRENT_USER()").
		Scan(&s.Version, &s.Edition, &s.Login)
	if err != nil {
		return s, fmt.Errorf("reading the server's version: %w", err)
	}
	var name, cipher string
	if err := c.db.QueryRowContext(ctx, "SHOW SESSION STATUS LIKE 'Ssl_cipher'").Scan(&name, &cipher); err != nil {
		return s, fmt.Errorf("reading the connection's encryption: %w", err)
	}
	s.Encryption = "off"
	if cipher != "" {
		s.Encryption = "on, " + cipher
	}
	return s, nil
}

// Databases lists the databases the login can see, leaving out MySQL's own. MySQL shows a login
// only the databases and objects it has some privilege on, and their structure with them.
func (c *Conn) Databases(ctx context.Context) ([]engine.Database, error) {
	rows, err := c.db.QueryContext(ctx, `
SELECT SCHEMA_NAME FROM information_schema.SCHEMATA
WHERE SCHEMA_NAME NOT IN ('mysql', 'information_schema', 'performance_schema', 'sys')
ORDER BY SCHEMA_NAME`)
	if err != nil {
		return nil, fmt.Errorf("listing databases: %w", err)
	}
	defer rows.Close()
	var dbs []engine.Database
	for rows.Next() {
		d := engine.Database{Access: true, ViewDefinition: true}
		if err := rows.Scan(&d.Name); err != nil {
			return nil, fmt.Errorf("listing databases: %w", err)
		}
		dbs = append(dbs, d)
	}
	return dbs, rows.Err()
}

// ConnectionString builds a connection string from a login. The server is host or host:port;
// encrypt is "true" (the default), "false" or "strict", and trust skips checking the server's
// certificate.
func ConnectionString(server, user, password, encrypt string, trust bool) string {
	cfg := driver.NewConfig()
	cfg.User, cfg.Passwd, cfg.Net, cfg.Addr = user, password, "tcp", server
	if !strings.Contains(server, ":") {
		cfg.Addr = server + ":3306"
	}
	switch {
	case encrypt == "false":
	case trust:
		cfg.TLSConfig = "skip-verify"
	default:
		cfg.TLSConfig = "true"
	}
	return cfg.FormatDSN()
}
