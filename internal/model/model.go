// Package model is the shape every source is read into: a database's tables with their
// columns, keys, indexes and constraints, the same for every engine.
package model

// Database is the structure of one database.
type Database struct {
	Name string
	// Tables are sorted by schema, then name.
	Tables []Table
}

// Table is one table and everything defined on it.
type Table struct {
	// Schema is empty on engines without schemas, such as MySQL.
	Schema string
	Name   string
	// Columns are in table order.
	Columns []Column
	// PrimaryKey is nil when the table has none.
	PrimaryKey  *Key
	Uniques     []Key
	Indexes     []Index
	ForeignKeys []ForeignKey
	Checks      []Check
	// Unsupported lists what the reader met on this table but does not model, such as
	// "temporal table" or "columnstore index CCI_Orders", so nothing is dropped silently.
	Unsupported []string
}

// Column is one column of a table.
type Column struct {
	Name string
	// Type is the YAML spelling: a portable type such as string(50), or an engine's own type
	// such as sqlserver:money.
	Type     string
	Nullable bool
	// Identity is nil when the column is not auto-numbered.
	Identity *Identity
	// Default is the default's expression as the engine stores it, or empty for none.
	Default     string
	DefaultName Name
	// Collation is empty when the column uses the database's default.
	Collation string
	// Computed is the expression of a computed column, or empty.
	Computed  string
	Persisted bool
	// NativeCollation is the collation a live database reports for a string column, default or
	// not, so that a statement restating the column keeps it. It is not written or compared.
	NativeCollation string
	// Was is the column's earlier name, which a written schema gives so that sql renames the column
	// rather than adding a new one. It is not compared.
	Was string
}

// Identity is an auto-numbered column's first value and step.
type Identity struct {
	Seed      string
	Increment string
}

// Name is the name of a key, index or constraint.
type Name struct {
	Name string
	// Generated is true when the database made the name up, such as DF__Orders__status__1A2B3C.
	// Generated names are not compared.
	Generated bool
}

// Key is a primary key or a unique constraint.
type Key struct {
	Name      Name
	Columns   []string
	Clustered bool
}

// Index is an index that is not a key.
type Index struct {
	Name      string
	Columns   []IndexColumn
	Unique    bool
	Clustered bool
	// Include lists the included columns, sorted, since their order does not matter.
	Include []string
	// Filter is the filter's expression as the engine stores it, or empty.
	Filter string
}

// IndexColumn is one key column of an index.
type IndexColumn struct {
	Name       string
	Descending bool
}

// ForeignKey is a foreign key from this table's columns to another table's.
type ForeignKey struct {
	Name       Name
	Columns    []string
	RefSchema  string
	RefTable   string
	RefColumns []string
	// OnDelete and OnUpdate are "no action", "cascade", "set null" or "set default".
	OnDelete string
	OnUpdate string
	Disabled bool
}

// Check is a check constraint.
type Check struct {
	Name Name
	// Column is set when the check belongs to one column.
	Column     string
	Expression string
	Disabled   bool
}
