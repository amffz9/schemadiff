# schemadiff

A Go command-line tool that compares database structure (schemas, tables, columns, indexes, keys,
constraints) between live databases, saved snapshots and a written YAML schema. It never reads rows
and never changes a database. The design is in `docs/design.md`.

## Working here

- Go, standard layout: `cmd/schemadiff` for the executable, `internal/...` for packages.
  Run `gofmt`, `go vet ./...` and `go test ./...` before a commit.
- Each engine is one package behind the engine interface in the design. Write an engine's type test
  before the diff code that relies on it.
- Examples, tests and fixtures use neutral names: `Sales`, `Inventory`, `Orders`, `Customers`, `dev`,
  `staging`, `prod`.
- Connection strings come from environment variables; never print or commit one.
- Commit directly to `main` unless asked for a branch.

## Where things stand

Design done; no code yet. Next steps, in order:

1. `go mod init github.com/amffz9/schemadiff`.
2. Choose the YAML library: check it is maintained and can reject unknown keys.
3. Milestone 0, the connection test: a small command that connects with a username and password and
   runs one catalog query.
4. Milestone 1: SQL Server `snapshot` and its type test.
