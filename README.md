# schemadiff

Compare database structure, not data: schemas, tables, columns, indexes, keys and constraints.

schemadiff reads any two sources into one model and reports what differs:

- a live database (SQL Server first, MySQL next),
- a saved snapshot, or
- a written schema in a compact, portable YAML format.

It only ever reads the system catalog, needs a structure-only login, and never changes a database.

**Status:** early development. `snapshot`, `diff`, `check` and `sql` (CREATE only) work on SQL Server
and MySQL. See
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

The login needs `VIEW DEFINITION` in each database it reads, and nothing more.
