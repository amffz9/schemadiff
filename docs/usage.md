# Using schemadiff

schemadiff compares the structure of databases: schemas, tables, columns, keys, indexes and
constraints. It never reads rows and never changes a database. This guide covers setting it up, each
command, the schema format and the usual ways to work with it. The reasons behind each choice are in
[design.md](design.md).

## Contents

- [Building it](#building-it)
- [Sources](#sources)
- [Logins](#logins)
- [The project config](#the-project-config)
- [Commands](#commands)
- [Writing a schema](#writing-a-schema)
- [Ways to work](#ways-to-work)
- [Exit codes](#exit-codes)
- [When something goes wrong](#when-something-goes-wrong)

## Building it

It needs Go 1.27 or later.

```
scripts/build          # an executable for Linux, macOS and Windows, in dist/
go build ./cmd/schemadiff   # or just one for this machine
```

Copy the executable anywhere on your `PATH`. `schemadiff version` prints its version, and
`schemadiff help` lists the commands.

## Sources

Every command reads one or two sources, and each can be any of three kinds:

| Source | Written as | What it is |
| --- | --- | --- |
| A live database server | a connection name, such as `dev` | read through the server's catalog, with a login from your logins file |
| A snapshot | a folder, such as `snapshots/dev` | what `snapshot` wrote: every table of a server, as YAML |
| A written schema | a folder, such as `schema/` | YAML a person keeps, describing what the database should be |

A folder that holds a `_schema.yaml` is read as a folder; any other name is a connection.

A snapshot and a written schema look alike. The difference is that a written schema declares what
it covers. Tables a database has but the written schema leaves out are reported apart, not as
differences (see `--extras`). A snapshot is a full record, so anything missing from it is a
difference.

## Logins

Logins live in one file of your own, outside every project, so no project ever holds a password:

| System | File |
| --- | --- |
| Linux | `~/.config/schemadiff/logins.yaml` |
| macOS | `~/Library/Application Support/schemadiff/logins.yaml` |
| Windows | `%AppData%\schemadiff\logins.yaml` |

On Linux and macOS, schemadiff refuses the file if anyone but you can read it: `chmod 600` it.

```yaml
dev:
  server: localhost:1433
  user: reader
  password: "..."
shop:
  engine: mysql                 # the default is sqlserver
  server: localhost:3306
  user: reader
  password: "..."
legacy:
  server: db.example.test,1433
  user: reader
  password: "..."
  encrypt: "true"               # "true" (the default), "false" or "strict"
  trust_server_certificate: true   # for a server with a self-signed certificate
```

Each top-level name is a connection name, which you pass to the commands. `schemadiff conntest` with
no name lists them or, when there are none yet, prints the steps to add the first.

### Taking the login from a file the project already has

A project often keeps its own database settings: an ini, toml, json, yaml or env file. A login can
read the user name and password from that file instead of copying them. The server stays in
`logins.yaml`:

```yaml
app:
  server: localhost:1433
  credentials:
    file: ~/projects/app/config/database.ini   # absolute, under ~, or relative to logins.yaml's folder
    section: sales        # an ini section; for toml, json and yaml a dotted path such as db.main
    user: username        # the key that holds the user name
    password: password    # the key that holds the password
```

The format comes from the file's extension; set `format:` when the extension does not say it.
Formats:

| Format | Sections | `user` and `password` are |
| --- | --- | --- |
| `ini` | `[section]` | key names |
| `toml`, `json`, `yaml` | a dotted path to a table or object; empty for the top level | key names |
| `env` | none | variable names, as in `DB_USER=...` |
| `pattern` | none | regular expressions, each with one group that captures the value |

The `pattern` format reads files that are none of the others, such as a PHP or XML settings file:

```yaml
site:
  engine: mysql
  server: localhost:3306
  credentials:
    file: ~/projects/site/settings.php
    format: pattern
    user: "'db_user'\\s*=>\\s*'([^']*)'"
    password: "'db_password'\\s*=>\\s*'([^']*)'"
```

A login has either `user` and `password` or `credentials`, never both. Errors name the file and the
key, never a value.

### What the login needs

Any login works; schemadiff only reads. It also makes its own connection read-only, so even a login
with full rights cannot change anything through it:

- **MySQL:** the session is read-only, and the server refuses every write, DDL included.
- **SQL Server:** the connection opens a transaction as it connects and never commits it, so any
  change is undone, and `CREATE`, `ALTER` and `DROP DATABASE` are refused.

Where you can choose, a login that sees structure and nothing more is still the better choice:

- **SQL Server:** `VIEW DEFINITION` in each database, plus a user in each database or `CONNECT ANY
  DATABASE` on the server.
- **MySQL:** `REFERENCES` on each database (`GRANT REFERENCES ON db.* TO ...`), plus `SHOW VIEW`.

schemadiff checks its rights in each database before reading, and stops with exit code 2 if they
fall short. A catalog shows nothing, rather than raising an error, when rights are missing, so a
weak login would otherwise look like an empty database.

## The project config

A project can keep a `schemadiff.yaml` in the folder you run schemadiff from. It holds no logins.
Everything in it is optional:

```yaml
connections:
  dev:
    engine: sqlserver
  ci:
    engine: mysql
    dsn_env: SCHEMADIFF_CI_DSN       # a whole connection string from this environment variable
  staging:
    database_names:                  # usual name: the name on this server
      Sales: Sales_Staging

scope:
  databases: [Sales, Billing]        # what to read when --db is not given
  exclude_schemas: [audit, tmp*]

ignore:
  tables: [schema_migrations, dbo.sysdiagrams, "*_old"]   # quote a pattern that starts with *
  columns:
    - tables: [Orders, Invoices]
      names: [row_version]
```

- **`connections`** sets a connection's engine, or takes its whole connection string from an
  environment variable (`dsn_env`, handy in CI), in place of the logins file. `database_names` lets
  one database have different names on different servers: commands use the usual name, and
  snapshots record it.
- **`scope`** sets which databases and schemas count. `--db` on the command line wins over
  `scope.databases`; without either, every database the login can enter is read, apart from system
  databases.
- **`ignore`** leaves tables, or some tables' columns, out of every comparison.

Patterns take `*`, `?` and `[...]`, and ignore letter case. A table pattern with a dot matches
`schema.table`; one without matches the table's name in any schema.

## Commands

The examples use `dev` and `shop` as connection names, and `schema/` and `snapshots/` as folders.

### conntest: check a login

```
schemadiff conntest dev
```

Connects, and prints the server's version, the login and whether the connection is encrypted, then
each database with whether the login can enter it and read its structure. Run it first for each new
login.

### snapshot: record a server's structure

```
schemadiff snapshot dev --out snapshots/dev
schemadiff snapshot dev --out snapshots/dev --db Sales --db Billing
```

Writes each database as a folder of YAML files, one per table: `<database>/<schema>/<table>.yaml`,
or `<database>/<table>.yaml` on MySQL. A `_schema.yaml` at the top records the engine, the server
version and when the snapshot was taken. The files come out in a fixed order, so two snapshots kept
in git can also be compared with `git diff`.

### diff: compare two sources

```
schemadiff diff snapshots/dev dev        # what changed on dev since the snapshot
schemadiff diff schema/ dev              # does dev match the written schema?
schemadiff diff dev shop --db Sales      # two servers
schemadiff diff schema/ dev --table 'Order*' --schema sales
```

Each difference is one line, naming the database and table, what differs, and each side's value:

```
Sales.dbo.Orders: column note only in dev: string(50)
Sales.dbo.Customers: column name type: string(100) in schema/, string(120) in dev
note: Sales.dbo.Orders: column order: id, total, status in schema/, id, status, total in dev
```

A line that starts with `note:` is reported but does not count as a difference.

| Option | Effect |
| --- | --- |
| `--db NAME` | only this database; repeat for more |
| `--schema NAME` | only this schema; repeat for more |
| `--table PATTERN` | only tables matching the pattern; repeat for more |
| `--ignore-names` | compare keys, indexes and constraints by what they are, not by name |
| `--strict-order` | count a different column order as a difference, not a note |
| `--extras` | list the tables a written schema does not declare, instead of only counting them |
| `--format json` | one JSON document, for another program |

Names the database made up, such as `DF__Orders__status__1A2B3C`, are never compared. Those
objects are matched by their columns.

### check: find problems in a written schema

```
schemadiff check schema/
schemadiff check schema/ --strict --format json
```

Reads a schema folder the way `diff` and `sql` will and lists every problem: unknown words, bad
types, keys and indexes that name a column the table lacks, foreign keys to columns that do not
exist, a file whose path disagrees with its `table:`, a table defined twice, and a `was:` rename
that names a column still there or that two columns share. When `_schema.yaml` names more than one engine, it
also warns about each type and expression that will not carry over to one of them. `--strict` turns
those warnings into errors.

### sql: write the SQL that makes one source match another

```
schemadiff sql schema/ dev > change.sql          # bring dev in line with the schema
schemadiff sql snapshots/prod dev --db Sales     # make dev look like a production snapshot
schemadiff sql schema/                           # CREATE every table, for a new database
schemadiff sql snapshots/dev --engine mysql      # the same tables, written for MySQL
```

`sql SOURCE TARGET` prints a script that turns TARGET into SOURCE. Nothing runs it: you read it,
then run it with your usual tools. It writes for TARGET's engine; with no TARGET, for SOURCE's, and
`--engine` chooses another. It takes `--db`, `--schema` and `--table` like `diff`.

The script makes only changes that keep every row:

- creates missing tables, and adds missing columns, indexes, foreign keys, unique constraints and
  checks;
- sets, changes or drops defaults;
- renames a column the written schema marks with `was: old_name`, and renames keys, indexes and
  constraints whose definition matches;
- rebuilds an index whose definition changed;
- widens a column: a longer string, a bigger number, or allowing nulls. On SQL Server the script
  drops the indexes, constraints and default that use the column first, and makes them again
  after.

Everything else, anything that drops, narrows or might lose data, becomes a `-- manual:` line
saying what a person has to decide. Tables only in TARGET are never dropped. Warnings, such as a
type the target engine lacks, go to the error output; the summary at the end counts the manual
lines.

On SQL Server the script runs in one transaction with the session options that indexes and
computed columns need, so it can be run with `sqlcmd` as it is. MySQL cannot undo DDL, so read the
script before running it there.

Writing for another engine converts types and expressions, and warns about whatever the other engine
cannot hold. The full list is in [design.md](design.md#writing-for-another-engine).

## Writing a schema

A written schema is a folder, laid out like a snapshot, with a `_schema.yaml` at the top:

```yaml
# schema/_schema.yaml
format: 1
engines: [sqlserver]           # every engine the schema must work on
types:                         # optional names for types the project repeats
  money: decimal(19,4)
  flag: bool not null default false
```

Each table is one file. A column is one line: its type, then any words that apply.

```yaml
# schema/Sales/dbo/Orders.yaml
table: Orders
columns:
  id: int pk identity
  customer_id: int not null -> Customers.id
  status: string(20) not null default 'new'
  total: money
  paid: flag
  created_on: datetime default now
indexes:
  - customer_id
  - status, created_on unique
```

| Word | Meaning |
| --- | --- |
| `pk` | primary key, which also means `not null`; for a key on several columns, `primary_key: [a, b]` |
| `identity` | numbered automatically from 1, by 1; `identity(1000,5)` sets both |
| `not null` | columns allow nulls unless they say this |
| `unique` | a unique constraint on this column alone |
| `default <expression>` | `now` stands for the current date and time on any engine |
| `-> Table.column` | a foreign key; `-> schema.Table.column` for another schema |
| `collate <name>` | a collation other than the database's |

A column that needs more takes the long form:

```yaml
  code:
    type: string(20)
    nullable: false
    collation: Latin1_General_CS_AS
    check: code <> ''
  full_name:
    was: name                  # renamed: sql writes a rename, not a drop and an add
    type: string(100)
```

Types are portable unless they name an engine:

| Type | SQL Server | MySQL |
| --- | --- | --- |
| `int`, `bigint`, `smallint` | the same | the same |
| `bool` | `bit` | `tinyint(1)` |
| `decimal(p,s)` | `decimal(p,s)` | `decimal(p,s)` |
| `float` | `float` | `double` |
| `string(n)`, `string(max)` | `nvarchar(n)`, `nvarchar(max)` | `varchar(n)`, `longtext`, in utf8mb4 |
| `string(n) 8bit` | `varchar(n)` | `varchar(n)` in a single-byte character set |
| `date`, `time(n)`, `datetime(n)` | `date`, `time(n)`, `datetime2(n)` | `date`, `time(n)`, `datetime(n)` |
| `binary(n)`, `binary(max)` | `varbinary(n)`, `varbinary(max)` | `varbinary(n)`, `longblob` |
| `uuid` | `uniqueidentifier` | `char(36)` |
| `sqlserver:money`, `mysql:int unsigned`, ... | one engine's own type | |

A type without a size matches any size, so `string` never reports a length change. Leaving
anything else out means a definite value: no `default` means no default. Words schemadiff does not
know are errors, so a typo cannot quietly change the meaning. The format in full, including keys,
indexes, checks and computed columns, is in [design.md](design.md#the-yaml-schema-format).

## Ways to work

### Start keeping a schema for an existing database

1. Take a snapshot of a database that is right: `schemadiff snapshot dev --out schema`.
2. In `schema/_schema.yaml`, delete the `snapshot:` section, so the folder counts as written. Then
   list in `engines:` every engine the schema must work on.
3. `schemadiff check schema/`, and fix what it reports.
4. Commit the folder. From now on, change the YAML first, and let `sql schema/ dev` write the
   change for each database.

To bring in one database at a time, snapshot with `--db`. Tables the written schema does not
declare are only counted, so nothing else gets in the way.

### Make a change

1. Edit the table's YAML: add a column, widen a type, add an index.
2. `schemadiff check schema/`
3. `schemadiff sql schema/ dev > change.sql`, then read the script and its `-- manual:` lines.
4. Run the script on dev, then `schemadiff diff schema/ dev` should report no differences.
5. Commit the YAML and keep the script with the release, for the other servers.

### Compare servers you cannot reach

The person who can reach a server runs `schemadiff snapshot NAME --out snapshot-NAME` there, and
passes the folder on. It holds structure only, no rows. Every command takes the folder in place of
the connection:

```
schemadiff diff snapshot-prod dev
schemadiff sql snapshot-prod dev > catch-up.sql
```

### In CI or a git hook

`diff` and `check` exit with 1 when they find something, so a job can fail on drift:

```sh
#!/bin/sh
set -e
schemadiff check schema/ --strict
schemadiff diff schema/ ci --format json > schema-diff.json   # exits 1 if the database drifted
```

Give the CI job its connection string through `dsn_env`, so it needs no logins file.

## Exit codes

| Code | Meaning |
| --- | --- |
| 0 | the sources match, or the command did its work |
| 1 | `diff` found a difference, or `check` found a problem |
| 2 | an error: bad arguments, no login, a connection that failed, rights that fall short |

`sql` exits 0 even when it writes manual lines; the error output says how many there are.

## When something goes wrong

| Message | What to do |
| --- | --- |
| `no login for connection X` | follow the steps it prints, which add `X` to your logins file, or give `X` a `dsn_env` in `schemadiff.yaml` |
| `there is no folder X` | check the path and the folder you are in; `snapshot` makes a new one |
| `logins.yaml can be read by other users` | `chmod 600` it |
| `the login cannot read the structure of: X` | grant the rights under [What the login needs](#what-the-login-needs), or leave X out with `--db` or `scope:` |
| `the login can enter no user databases` | the login has no way into any database; see the same section |
| `X is for 2 engines; choose one with --engine` | the folder's `_schema.yaml` lists two engines, so `sql` cannot tell which to write for |
| `N tables are not in schema/` | the database has tables the written schema does not declare; `--extras` lists them, and `ignore:` leaves them out for good |
