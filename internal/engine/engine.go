// Package engine is what the commands need from a database engine, whichever it is.
package engine

import (
	"context"

	"github.com/amffz9/schemadiff/internal/model"
)

// Conn is an open connection to one server.
type Conn interface {
	// Server describes the server and the connection.
	Server(ctx context.Context) (Server, error)
	// Databases lists the server's databases, leaving out the engine's own.
	Databases(ctx context.Context) ([]Database, error)
	// ReadDatabase reads the structure of one database.
	ReadDatabase(ctx context.Context, database string) (model.Database, error)
	Close() error
}

// Server describes a server and the connection to it.
type Server struct {
	Version    string
	Edition    string
	Login      string
	Encryption string
}

// Database is one database on a server and what the login can do in it.
type Database struct {
	Name string
	// Access is true when the login can enter the database.
	Access bool
	// ViewDefinition is true when the login can see the structure of every object in it.
	ViewDefinition bool
}
