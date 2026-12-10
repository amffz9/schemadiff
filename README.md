# schemadiff

Compare database structure, not data: schemas, tables, columns, indexes, keys and constraints.

schemadiff reads any two sources into one model and reports what differs:

- a live database (SQL Server first, MySQL next),
- a saved snapshot, or
- a written schema in a compact, portable YAML format.

It only ever reads the system catalog, needs a structure-only login, and never changes a database.

**Status:** early development. `snapshot`, `diff`, `check` and `sql` work on SQL Server and MySQL;
`sql` writes CREATE and the safe kinds of ALTER. See
[docs/design.md](docs/design.md).

## Using it

Build it with `scripts/build`, which writes an executable for each platform to `dist/`.

Put your logins in `logins.yaml` in your config folder (`~/.config/schemadiff` on Linux,
`~/Library/Application Support/schemadiff` on macOS, `%AppData%\schemadiff` on Windows), and make it
readable only by you (`chmod 600`):

```yaml
dev:
  server: localhost:1433
  user: reader
  password: "..."
shop:
  engine: mysql        # the default is sqlserver
  server: localhost:3306
  user: reader
  password: "..."
```

A login can instead take its user name and password from a file your project already keeps, in
ini, toml, json, yaml or env format, or found with a regular expression; see `credentials` in
[the design](docs/design.md). The server stays in the login:

```yaml
app:
  server: localhost:1433
  credentials:
    file: ~/projects/app/database.ini
    section: sales
    user: username       # the keys that hold the two values
    password: password
```

Whatever the login may do, schemadiff's own connection is read-only: MySQL refuses any change in the
session, and on SQL Server everything runs inside a transaction that is never committed.

Then:

```
schemadiff conntest dev                      # check the login and what it can see
schemadiff snapshot dev --out snapshots/dev  # write the structure of its databases as YAML
schemadiff diff snapshots/dev dev            # what changed since the snapshot
schemadiff check schema/                     # problems in a written schema
schemadiff sql schema/ dev                   # CREATE statements for the tables dev lacks
```

`diff` exits 0 when nothing differs, 1 when something does and 2 on an error, so a script or CI job
can act on it. Useful options:

- `--format json` for a report another program reads.
- `--ignore-names` to compare keys, indexes and constraints by definition alone.
- `--strict-order` to count a different column order as a difference rather than a note.
- `--db`, `--schema` and `--table` to narrow one run; `ignore:` in `schemadiff.yaml` to leave noise
  out every time.
- `--extras` to list the tables a written schema does not declare.

`check FOLDER` reads a schema folder the way `diff` and `sql` will and lists every problem. When the
manifest names more than one engine, it warns about types and expressions that would not carry over;
`--strict` makes those warnings fail the check, and `--format json` reports them for another tool.

`sql SOURCE TARGET` prints SQL that brings TARGET in line with SOURCE; nothing runs it. It creates
missing tables, adds missing columns, indexes, foreign keys, unique constraints and checks, sets defaults, renames a column a written schema marks with
`was: old_name`, and widens a column (a longer string, a bigger number, allowing nulls) when nothing
depends on it. Everything else, including anything that drops or narrows, is left as a
`-- manual:` line for a person to handle. It writes for SQL Server or MySQL.

The login needs `VIEW DEFINITION` in each database it reads, and nothing more.
