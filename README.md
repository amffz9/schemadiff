# schemadiff

Compare database structure, not data: schemas, tables, columns, indexes, keys and constraints.

schemadiff reads any two sources into one model and reports what differs:

- a live database (SQL Server first, MySQL next),
- a saved snapshot, or
- a written schema in a compact, portable YAML format.

It only ever reads the system catalog, needs a structure-only login, and never changes a database.

**Status:** design stage, no code yet. See [docs/design.md](docs/design.md).
