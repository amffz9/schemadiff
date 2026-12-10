// Package sqlserver reads database structure from SQL Server's catalog views.
package sqlserver

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"github.com/amffz9/schemadiff/internal/engine"

	mssql "github.com/microsoft/go-mssqldb"
	"github.com/microsoft/go-mssqldb/msdsn"
)

// Conn is an open connection to one SQL Server.
type Conn struct {
	db         *sql.DB
	encryption string
}

// readOnlySQL runs on every connection as it opens. SQL Server has no read-only session, so the
// connection opens a transaction and never commits it: CREATE, ALTER and DROP DATABASE are refused
// inside one, and anything else is undone when the connection closes. With implicit transactions
// on, a stray COMMIT would only start another.
const readOnlySQL = "SET IMPLICIT_TRANSACTIONS ON; BEGIN TRANSACTION;"

// Open parses the connection string, connects and checks that the connection works. The
// connection cannot change anything, whatever the login may do.
func Open(ctx context.Context, dsn string) (*Conn, error) {
	return open(ctx, dsn, true)
}

// open is Open, with a choice for tests that must set up databases.
func open(ctx context.Context, dsn string, readOnly bool) (*Conn, error) {
	cfg, err := msdsn.Parse(dsn)
	if err != nil {
		// The driver's message can quote the connection string, password included.
		return nil, errors.New("the connection string is not valid (details hidden, as they may include the password)")
	}
	connector := mssql.NewConnectorConfig(cfg)
	if readOnly {
		connector.SessionInitSQL = readOnlySQL
	}
	db := sql.OpenDB(connector)
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("connecting to %s: %w", cfg.Host, err)
	}
	return &Conn{db: db, encryption: describeEncryption(cfg)}, nil
}

// Close closes the connection.
func (c *Conn) Close() error {
	return c.db.Close()
}

// describeEncryption says how the connection is encrypted, as the connection string set it up.
func describeEncryption(cfg msdsn.Config) string {
	var s string
	switch cfg.Encryption {
	case msdsn.EncryptionDisabled:
		return "off"
	case msdsn.EncryptionOff:
		s = "login only"
	case msdsn.EncryptionRequired:
		s = "on"
	case msdsn.EncryptionStrict:
		s = "on (strict)"
	default:
		return "unknown"
	}
	if t := cfg.TLSConfig; t != nil && t.InsecureSkipVerify && t.VerifyPeerCertificate == nil {
		s += ", server certificate not checked"
	}
	return s
}

// Server describes the server and the login a connection uses.
type Server = engine.Server

const serverQuery = `
SELECT CAST(SERVERPROPERTY('ProductVersion') AS nvarchar(128)),
       CAST(SERVERPROPERTY('Edition') AS nvarchar(128)),
       SUSER_SNAME()`

// Server reads the server's version and edition and the login's name.
func (c *Conn) Server(ctx context.Context) (Server, error) {
	s := Server{Encryption: c.encryption}
	err := c.db.QueryRowContext(ctx, serverQuery).Scan(&s.Version, &s.Edition, &s.Login)
	if err != nil {
		return Server{}, fmt.Errorf("reading server properties: %w", err)
	}
	return s, nil
}

// Database is one database on the server and what the login can do in it.
type Database = engine.Database

const databasesQuery = `
SELECT name,
       COALESCE(HAS_DBACCESS(name), 0),
       COALESCE(HAS_PERMS_BY_NAME(name, 'DATABASE', 'VIEW DEFINITION'), 0)
FROM sys.databases
ORDER BY name`

// Databases lists the databases the login can see, sorted by name.
func (c *Conn) Databases(ctx context.Context) ([]Database, error) {
	rows, err := c.db.QueryContext(ctx, databasesQuery)
	if err != nil {
		return nil, fmt.Errorf("listing databases: %w", err)
	}
	defer rows.Close()

	var dbs []Database
	for rows.Next() {
		var d Database
		if err := rows.Scan(&d.Name, &d.Access, &d.ViewDefinition); err != nil {
			return nil, fmt.Errorf("listing databases: %w", err)
		}
		dbs = append(dbs, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing databases: %w", err)
	}
	return dbs, nil
}
