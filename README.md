# schemadiff

Compare database structure, not data: schemas, tables, columns, indexes, keys and constraints.

schemadiff reads any two sources into one model and reports what differs:

- a live SQL Server or MySQL database,
- a saved snapshot, or
- a written schema in a compact, portable YAML format.

It only ever reads the system catalog, makes its own connection read-only, and never changes a
database. `sql` prints the script that would bring one database in line with another, for a person
to review and run.

**Status:** `snapshot`, `diff`, `check` and `sql` work on SQL Server and MySQL, and `sql` can write
a schema from one engine for the other. See [docs/design.md](docs/design.md) for the design and
plan.

## Using it

**[docs/usage.md](docs/usage.md) is the guide:** building it, logins, the project config, every
command, writing a schema, and ways to work with it.

In short:

```
scripts/build                                # executables for each platform, in dist/
schemadiff conntest dev                      # check the login and what it can see
schemadiff snapshot dev --out snapshots/dev  # write the structure of its databases as YAML
schemadiff diff snapshots/dev dev            # what changed since the snapshot
schemadiff check schema/                     # problems in a written schema
schemadiff sql schema/ dev                   # the SQL that brings dev in line with the schema
```

`dev` is a connection named in your own `logins.yaml`, which can take its user name and password
from a settings file your project already keeps. `diff` exits 0 when nothing differs, 1 when
something does and 2 on an error.
