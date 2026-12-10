// Package mysql reads database structure from MySQL's information_schema.
package mysql

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	driver "github.com/go-sql-driver/mysql"
)

// Conn is an open connection to one MySQL server.
type Conn struct {
	db *sql.DB
}

// Open parses the connection string, connects and checks that the connection works.
func Open(ctx context.Context, dsn string) (*Conn, error) {
	cfg, err := driver.ParseDSN(dsn)
	if err != nil {
		// The driver's message can quote the connection string, password included.
		return nil, errors.New("the connection string is not valid (details hidden, as they may include the password)")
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
