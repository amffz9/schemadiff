# schemadiff design

## What schemadiff is

schemadiff compares the structure of databases: databases, schemas, tables, columns, indexes, keys
and constraints. It never reads rows.

- Compares any two sources: a live database, a saved snapshot, or a written schema.
- The same command works on dev, staging and live. Whoever has access to a server runs it there.
- One readable YAML format with portable types for every database type. SQL Server first, MySQL next.
- Written in Go: one executable per platform, nothing else to install.

Out of scope:

- Comparing or moving data.
- Changing a database. It can print SQL for a person to review and apply; it never runs it.
- Parsing SQL files. The first YAML comes from a snapshot of a real database.
- Containers or scratch databases.

## How it works

```
  Database                 Snapshot                 Written schema
  (dev, staging or live,   (YAML saved from a       (YAML files you edit,
   read by its engine)      database at one time)    the source of truth)
        |                        |                        |
        v                        v                        v
  +-------------------------------------------------------------------+
  | Shared model: databases, schemas, tables, columns, indexes, keys  |
  | and constraints, one shape for every engine                       |
  +-------------------------------------------------------------------+
        |                                              |
        v                                              | snapshot
  +----------------------------------------------+     v
  | Diff: compares two sources, within the scope |   Snapshot file
  | and ignore patterns                          |   (YAML of one database)
  +----------------------------------------------+
        | diff                  | sql
        v                       v
  Report                    SQL to review
  (text, or JSON)           (CREATE / ALTER, printed, never run)
```

Every source is read into the same model first, so the diff never needs to know which engine or
file format each side came from.

## Commands

Five commands; every one takes its sources the same way.

| Command | What it does | Example |
| --- | --- | --- |
| `snapshot` | Reads a database's structure and writes it as YAML | `schemadiff snapshot dev --out snapshots/dev` |
| `diff` | Compares two sources and lists what differs | `schemadiff diff schema/ dev` |
| `check` | Checks that YAML schema files are valid | `schemadiff check schema/` |
| `sql` | Prints the SQL that would make the second source match the first, for review only. With `--engine mysql` and one source, writes `CREATE` statements for another engine, warning about anything it cannot convert | `schemadiff sql schema/ dev` |
| `conntest` | Connects, then lists the server, the login, how the connection is encrypted, and each database with what the login can do in it | `schemadiff conntest dev` |

- A source is a connection name from the config, a snapshot folder or a schema folder.
- Output is readable text by default; `--format json` is for other tools.
- Exit codes are the same for every command: 0 means success with no differences, 1 means
  differences were found, 2 means an error, including missing permissions. A git hook should treat
  1 as a warning. For `check`, 1 means it found an error in the files; warnings alone leave it at 0.
- A dropped column and an added column of the same type are reported as a possible rename.

## Scope and config

A comparison covers only what you choose, so the many unused databases on a server never show up.

1. **Declared tables are compared in full:** every column, index and key. Tables the written schema
   does not declare are skipped, with a count line ("37 tables not in the schema; `--extras` lists
   them").
2. **Config scope** sets which databases and schemas count when comparing two servers, such as
   production against staging.
3. **Command-line filters** narrow one run: `--db Sales --schema dbo --table 'Order*'`.
4. **Ignore patterns** drop noise when comparing, never when taking a snapshot. Column ignores are
   tied to table patterns, so they cannot hide drift elsewhere. A pattern with a dot, such as
   `audit.*`, matches `schema.table`; one without matches the table's name. Letter case is ignored.

The tool's config, `schemadiff.yaml`:

```yaml
connections:
  dev:
    engine: sqlserver
  prod:
    engine: sqlserver
    database_names: {Sales: Sales_Prod}   # a database named differently here
scope:
  databases: [Sales, Inventory]
  exclude_schemas: [archive]
ignore:
  tables: ["sysdiagrams", "tmp_*", "*_backup"]
  columns:
    - tables: ["audit.*"]
      names: [row_version, changed_by]
```

The config holds no logins, so it can be committed with the project. Each person keeps their logins
in `logins.yaml` in their own config folder (`~/.config/schemadiff` on Linux,
`~/Library/Application Support/schemadiff` on macOS, `%AppData%\schemadiff` on Windows), one entry
per connection name:

```yaml
dev:
  engine: sqlserver                # or mysql; sqlserver is the default
  server: localhost:1435
  user: reader
  password: "..."
  encrypt: true                    # true (the default), false or strict
  trust_server_certificate: false  # true only for a server with a self-signed certificate
```

- schemadiff reads logins only from that folder, never from a project folder, so a login cannot be
  committed with a project.
- On Linux and macOS it refuses the file when other users can read it, as ssh does with its keys.
- `dsn_env: VARIABLE` on a connection in the config takes a whole connection string from that
  environment variable instead, for CI.
- Every command, `conntest` included, takes a connection name, never a connection string.

A login can take its user name and password from a file a project already keeps, such as an app's
dev database settings, instead of repeating them. `credentials` names the file, its format and where
the two values are:

```yaml
dev:
  engine: sqlserver
  server: localhost:1434
  trust_server_certificate: true
  credentials:
    file: ~/projects/app/database.ini # absolute, under ~, or beside logins.yaml
    format: ini                      # ini, toml, json, yaml, env or pattern; default: the extension
    section: sales                   # ini section, or dotted path to a table in toml, json or yaml
    user: username                   # the key that holds the user name
    password: password               # the key that holds the password
```

- Formats: `ini` (sections and `key = value`), `toml`, `json`, `yaml`, and `env` (`KEY=value` lines,
  no section). For any other format, `pattern` takes `user` and `password` as regular expressions,
  each with one group that captures the value.
- Only `logins.yaml` can point at a file, so the project config still holds no login. The server
  stays in the login, as an app's own settings often name a host only its containers can reach.
- The file is read each time a command runs. Errors name the file, section and key, never a value.
  Its permissions are the project's business and are not checked.
- A login gives its own user and password or `credentials`, not both.

## The YAML schema format

A table fits in a few lines; detail is added only where it matters. Each column is one line in the
compact form, and any column can switch to a long form.

```yaml
table: Orders
columns:
  id: int pk identity
  customer_id: int not null -> Customers.id
  status: string(20) not null default 'new'
  total: money
  created_on: datetime default now
indexes:
  - customer_id
  - status, created_on unique
```

A column line is its type, then any of these words in any order:

| Word | Meaning |
| --- | --- |
| `pk` | Primary key; implies `not null`. A key on several columns goes in `primary_key: [a, b]`. |
| `identity` | Auto-numbered, seed 1, step 1 |
| `not null` | Columns allow null unless they say this |
| `unique` | Unique constraint on this column alone |
| `default <expression>` | Default value; `now` means the engine's current date and time |
| `-> Table.column` | Foreign key; `-> schema.Table.column` for another schema |

### Portable types

Schemas use portable types by default, so the same file can describe a table on any engine. Each
engine maps them to its own types (a first draft; the type tests settle it):

| Portable type | SQL Server | MySQL |
| --- | --- | --- |
| `int`, `bigint`, `smallint` | same | same |
| `bool` | `bit` | `tinyint(1)` |
| `decimal(p,s)` | `decimal(p,s)` | `decimal(p,s)` |
| `float` | `float(53)` | `double` |
| `string(n)`, `string(max)` | `nvarchar(n)`, `nvarchar(max)` | `varchar(n)`, `longtext` (utf8mb4) |
| `date`, `time`, `datetime` | `date`, `time`, `datetime2` | `date`, `time`, `datetime(6)` |
| `binary(n)`, `binary(max)` | `varbinary(n)`, `varbinary(max)` | `varbinary(n)`, `longblob` |
| `uuid` | `uniqueidentifier` | `char(36)`, with a warning |

Lengths and precision are optional. `string(50)` must be exactly 50 characters, `string(max)` must be
unlimited, and a bare `string` matches any length, so leaving a length out never reports a change.
The same holds for `binary`, `decimal`, `datetime` and every other type with a size. When `sql` must
create a new column without a size, it uses `max` for `string` and `binary`, and the engine's
default, with a warning, for the rest.

Strings are Unicode unless they say otherwise. `string(50) 8bit` is a non-Unicode column (`varchar`
on SQL Server, a single-byte character set on MySQL), and `string(50) any` matches either. Each
engine works this out from the type plus the character set or collation: SQL Server's `n` types are
always Unicode and `varchar` is Unicode only under a `_UTF8` collation; a MySQL column's character
set decides it. MySQL's older `utf8` (`utf8mb3`) is read with a warning, since it cannot hold every
Unicode character, and new MySQL columns always use `utf8mb4`. The collation's own name (case and
accent rules) stays a separate, engine-specific property.

- **Native types** are allowed where nothing portable fits, written with the engine's name:
  `sqlserver:datetimeoffset`, `sqlserver:money`.
- **Snapshots** write the portable type whenever the native type maps back to it exactly, and the
  native type otherwise.
- **Expressions** are portable when they use only `now`, `true`, `false`, numbers, quoted strings and
  comparisons. Anything else is kept as written and counts as native.
- **Target engines:** the manifest lists every engine a schema must work on. `check` warns about each
  native type, expression or feature that has no equivalent on one of them, and `--strict` makes
  those warnings errors.

The long form, for a column that needs more:

```yaml
  code:
    type: string(20)
    nullable: false
    collation: Latin1_General_CS_AS
    check: code <> ''
```

An index line lists its columns, then optional `unique`, `clustered`, `include (a, b)` or
`where <filter>`. An index without a name is matched by its columns.

### Project types

A manifest at the root of each schema folder names its target engines and any types the project
reuses:

```yaml
# _schema.yaml at the root of a schema folder
format: 1
engines: [sqlserver, mysql]    # every engine this schema must work on
types:
  money: decimal(19,4)
  email: string(255)
  flag: bool not null default false
```

- A project type can carry words as well as a base type, as `flag` does.
- Collations are engine-specific, so a column names one only when it differs from the database
  default.
- A snapshot's manifest also records its source engine, the time it was taken and the server version.

### Rules

- Leaving something out means a definite value, never "don't care": no `default` means no default,
  and no collation means the database's default. Sizes are the one exception: a type without a
  length or precision matches any.
- Unknown keys or words are errors, so a typo cannot quietly change the meaning.
- Column order is the file's order. A different order is reported as a note and fails only with
  `--strict-order`.
- Expressions (defaults, checks, computed columns, index filters) are compared after removing outer
  brackets, spaces and letter case, so `GETDATE()` matches the `(getdate())` that SQL Server stores.
- Names the database generates, such as `DF__Orders__created__1A2B3C`, are not compared; those
  objects are matched by their columns instead.
- One file per table at `<database>/<schema>/<table>.yaml` (`<database>/<table>.yaml` for MySQL).
  The `table:` inside the file is what counts; `check` warns when the path disagrees.
- Snapshots are written in the compact form wherever nothing is lost, in a fixed order, so two
  snapshots can also be compared with plain `git diff`.

### How SQL Server types are written

Every SQL Server type has one YAML spelling, and the type test checks each row against a real
server. Where two SQL Server names are the same type, the YAML uses the standard one and a written
schema may use either: `sqlserver:numeric(10,2)` matches `decimal(10,2)`. Sizes are written as the
database reports them.

| SQL Server | YAML |
| --- | --- |
| `int`, `bigint`, `smallint` | the same |
| `bit` | `bool` |
| `decimal(p,s)`, `numeric(p,s)` | `decimal(p,s)` |
| `float`, `float(25)` to `float(53)` | `float` |
| `date` | `date` |
| `time(n)` | `time(n)` |
| `datetime2(n)` | `datetime(n)` |
| `nvarchar(n)`, `nvarchar(max)` | `string(n)`, `string(max)` |
| `sysname` | `string(128)` |
| `varchar(n)`, `varchar(max)` | `string(n) 8bit`, `string(max) 8bit` |
| `varbinary(n)`, `varbinary(max)` | `binary(n)`, `binary(max)` |
| `uniqueidentifier` | `uuid` |
| `varchar(n)` under a `_UTF8` collation | `sqlserver:varchar(n)`, since its length counts bytes, not characters |
| `char(n)`, `nchar(n)`, `binary(n)` | `sqlserver:char(n)`, `sqlserver:nchar(n)`, `sqlserver:binary(n)` |
| `tinyint` | `sqlserver:tinyint` |
| `real`, `float(1)` to `float(24)` | `sqlserver:real` |
| `money`, `smallmoney` | `sqlserver:money`, `sqlserver:smallmoney` |
| `datetime`, `smalldatetime` | `sqlserver:datetime`, `sqlserver:smalldatetime` |
| `datetimeoffset(n)` | `sqlserver:datetimeoffset(n)` |
| `rowversion`, also called `timestamp` | `sqlserver:rowversion` |
| `text`, `ntext`, `image` | `sqlserver:text`, `sqlserver:ntext`, `sqlserver:image` |
| `xml`, `json`, `sql_variant` | `sqlserver:xml`, `sqlserver:json`, `sqlserver:sql_variant` |
| `hierarchyid`, `geometry`, `geography` | `sqlserver:hierarchyid`, `sqlserver:geometry`, `sqlserver:geography` |
| `vector(n)` | `sqlserver:vector(n)` |
| An alias type, such as `dbo.Email` | its base type, with the alias listed as unsupported |

### How MySQL types are written

The same rules hold for MySQL, and its own type test checks each row against a real server (MySQL
8.4). MySQL's `unsigned` and `zerofill` are words of a `mysql:` type, as in `mysql:int unsigned`.

| MySQL | YAML |
| --- | --- |
| `int`, `bigint`, `smallint` | the same |
| `tinyint(1)`, also called `bool` | `bool` |
| `decimal(p,s)`, `numeric(p,s)` | `decimal(p,s)` |
| `double`, also called `real` | `float` |
| `date` | `date` |
| `time(n)`, `datetime(n)` | `time(n)`, `datetime(n)`; `n` is 0 when the column declares none |
| `varchar(n)` in `utf8mb4` or `utf8mb3` | `string(n)` |
| `varchar(n)` in another character set | `string(n) 8bit` |
| `longtext` | `string(max)`, or `string(max) 8bit` |
| `varbinary(n)`, `longblob` | `binary(n)`, `binary(max)` |
| An unsigned or zerofill number | `mysql:int unsigned` and the like |
| `tinyint`, `mediumint`, `float` | `mysql:tinyint`, `mysql:mediumint`, `mysql:float` |
| `char(n)`, `binary(n)` | `mysql:char(n)`, `mysql:binary(n)` |
| `text`, `tinytext`, `mediumtext`, `blob` and the other sizes | `mysql:text` and the like |
| `timestamp(n)`, `year`, `json`, `bit(n)` | `mysql:timestamp(n)`, `mysql:year`, `mysql:json`, `mysql:bit(n)` |
| `enum(...)`, `set(...)` | `mysql:enum('a','b')`, `mysql:set('a','b')`, values as declared |
| `geometry`, `point` and the other spatial types | `mysql:geometry` and the like |

### Writing for another engine

`sql --engine` writes a schema for the other engine. A portable type is written as that engine's
own. A native type becomes the closest type that holds the same values, and the script warns
whenever the conversion loses something. Tested by converting a large SQL Server schema to MySQL,
and a MySQL schema to SQL Server, then running each script on the other engine.

| SQL Server native | MySQL |
| --- | --- |
| `datetime`, `smalldatetime` | `datetime(3)`, `datetime` |
| `tinyint` | `tinyint unsigned` |
| `money`, `smallmoney` | `decimal(19,4)`, `decimal(10,4)` |
| `real` | `float` |
| `char(n)`, `nchar(n)`, `varchar(n)` | `char(n)`, `char(n)`, `varchar(n)` |
| `text`, `ntext`, `varchar(max)`, `image` | `longtext`, `longblob` |
| `xml` | `longtext`, with a warning: nothing checks it is XML |
| `geometry`, `geography` | `geometry`, with a warning: spatial functions differ, and geography measures on the earth's surface |
| `rowversion` | `binary(8)`, with a warning: MySQL does not change it when the row changes |
| `datetime(7)`, `time(7)` | 6 digits of a second, with a warning |

| MySQL native | SQL Server |
| --- | --- |
| `tinyint`, `tinyint unsigned` | `smallint`, `tinyint` |
| `int unsigned`, `bigint unsigned` | `bigint`, `decimal(20,0)` |
| `mediumint`, `year` | `int`, `smallint` |
| `float` | `real` |
| `char(n)` | `nvarchar(n)`: MySQL hands values back without padding, and a char column may reference a varchar one |
| `text` and its sizes, `blob` and its sizes | `nvarchar(max)` or `nvarchar(255)`, `varbinary(max)` or `varbinary(255)` |
| `timestamp(n)` | `datetime2(n)`, with a warning: MySQL converts time zones |
| `json` | `nvarchar(max)`, with a warning: nothing checks it is JSON |
| `bit(1)` | `bit` |
| the spatial types | `geometry`, with a warning |

The rest are left for a person: `enum`, `set` and wider `bit` on MySQL; `hierarchyid`,
`sql_variant`, `datetimeoffset` and `vector` on SQL Server. A column with such a type is written
with the reason where its type would be, so the script stops there instead of making the table
without the column.

- **Strings** longer than SQL Server's longest sized type (4000 for `nvarchar`, 8000 for `varchar`)
  become `max`.
- **Expressions** in checks, defaults and computed columns keep their meaning: identifiers quoted
  with brackets or backticks get the target's quoting, and functions the target lacks are renamed
  (`newid` and `uuid`, `getdate` and `now`, `len` and `char_length`, `isjson` and `json_valid`, and
  a few more). SQL Server's `CONVERT(type, value)` becomes MySQL's `CAST(value AS type)`. Anything
  else is written as it was, and the target engine reports it.
- **Collations** of the other engine are left out, with a warning.
- **Schemas:** MySQL has none, so the script warns once per schema, and names any two tables that
  would end up with the same name. Foreign keys between schemas reference the table by name alone.
- **Auto-increment:** MySQL needs a key that starts with an `AUTO_INCREMENT` column; when the source
  has none, the script adds one and says so.

### Snapshot details

A snapshot writes everything the reader models and stays in the compact form wherever that loses
nothing. Two tables read from the test server:

```yaml
# Sales/dbo/Customers.yaml
table: Customers
columns:
  id: int identity(1000,5) not null
  region: sqlserver:char(2) not null
  code:
    type: string(20)
    nullable: false
    collation: Latin1_General_CS_AS
    check: "[code]<>N''"
  name: string(100) not null default N'new'
  created: datetime(7) not null default sysdatetime()
primary_key: {name: PK_Customers, columns: [id]}
uniques:
  - {name: UQ_Customers_code, columns: [region, code]}
indexes:
  - UX_Customers_region_id: region, id unique
```

```yaml
# Sales/sales/Orders.yaml
table: Orders
columns:
  region: sqlserver:char(2) not null
  number: int not null
  customer_id: int -> dbo.Customers.id
  status: string(20) not null
  total: decimal(19,4) not null
  total_with_tax:
    type: decimal(22,5)
    computed: '[total]*(1.2)'
    persisted: true
primary_key: {name: PK_Orders, columns: [region, number], clustered: false}
foreign_keys:
  - {name: FK_Orders_Region, columns: [region, customer_id], references: 'dbo.Customers(region, id)', on_delete: cascade, on_update: cascade}
checks:
  - {name: CK_Orders_status, column: status, check: "[status]=N'paid' OR [status]=N'new'", disabled: true}
indexes:
  - CX_Orders: number clustered
  - IX_Orders_status: status desc, number include (customer_id, total) where [status]<>N'paid'
unsupported:
  - nonclustered columnstore index CS_Orders
```

| Topic | How a snapshot writes it |
| --- | --- |
| Sizes | Always written: `time(7)`, `decimal(18,0)`. A bare type in a written schema still matches any size. |
| Names | User-given names of keys, indexes and constraints are written; generated names are left out. `diff --ignore-names` compares keys, indexes and constraints by their definition alone. |
| Default names | Never written or compared; `ALTER` output reads them from the live database. |
| Primary key | `pk` on the column when the key is one clustered column with a generated name; otherwise a `primary_key:` line, with `clustered: false` when it is nonclustered. |
| Unique constraints | `unique` on the column when the constraint is one nonclustered column with a generated name; otherwise a `uniques:` list. |
| Foreign keys | `-> schema.Table.column` on the column when the key is one column with a generated name, no actions, and enabled; otherwise a `foreign_keys:` list. The schema is left out when it is the table's own. |
| Checks | `check:` in the column's long form when the check belongs to one column, has a generated name and is enabled; otherwise a `checks:` list. SQL Server ties a check to its column whenever it mentions only that column. |
| Indexes | A list. Each item is a line, or `name: line` when the index has a name, which on SQL Server is always. |
| Identity | `identity` for seed 1 and step 1, otherwise `identity(seed,step)`. |
| Collation | A `collate <name>` word, or `collation:` in the long form, only when it differs from the database default. |
| Computed columns | The long form, with `computed:` and `persisted: true`. |
| Expressions | As the engine stores them, minus one outer pair of brackets. |
| Unsupported | An `unsupported:` list in the table's file, so `check` and `diff` can warn about it. |
| Replacing | A snapshot folder is replaced whole, so a dropped table leaves no file behind. A folder that holds anything but a snapshot is refused. |
| File names | Characters that are not safe in a file name on every system are written as `%XX`. |
| Names in lines | In a reference or an index line, a name that is not a plain word, or is one of the line's words such as `unique`, is written in `[brackets]` with a `]` inside doubled, as SQL Server writes names: `-> [Order Items].id`. |

## Engines

Each database type is one Go package behind one interface. The diff and the output never know which
engine they are working with.

| Part | What an engine provides |
| --- | --- |
| Connect | Opens a connection and checks its permissions in each database |
| Read | Reads the system catalog into the shared model, within the scope |
| Types | Turns what the catalog stores into the YAML spelling, and back |
| SQL | Writes `CREATE` and later `ALTER` statements (needed only for the `sql` command) |

| Engine | Catalog it reads | Go driver | When |
| --- | --- | --- | --- |
| SQL Server | `sys.*` catalog views | `microsoft/go-mssqldb` | First |
| MySQL | `information_schema` | `go-sql-driver/mysql` | Second |

Both drivers are pure Go, so the executable needs no client libraries on the server.

### What the model covers

- **Columns:** type, nullability, identity seed and step, default, collation, computed definition
  and whether it is stored.
- **Keys and constraints:** primary key (clustered or not), unique constraints (kept apart from
  unique indexes), check constraints, foreign keys with their delete and update actions and whether
  they are disabled.
- **Indexes:** columns and their direction, unique, clustered, included columns, filter.
- **Anything else a reader meets** (temporal tables, columnstore or spatial indexes) is listed as
  `unsupported`, never dropped silently.

### Types take real work

Catalogs do not store types the way people write them. On SQL Server, `nvarchar(50)` is stored as
100 bytes, `nvarchar(max)` as -1, `decimal(18)` as `decimal(18,0)`, and alias types point at a base
type. MySQL 8 drops display widths such as `int(11)`.

Each engine therefore starts with a type test: every type the engine has, what its catalog reports,
and the YAML spelling. It is written before the diff, and adding an engine means one package plus
that test against a real instance.

## Access and safety

schemadiff needs a login that can see structure and nothing else, and it only ever reads.

### Logging in

- **Username and password** (a SQL Server login or a MySQL user): supported from v0.1.
- **Windows authentication** (SQL Server): an option. On Windows it can use the signed-in user. On
  Linux and macOS it needs NTLM with a `DOMAIN\user` name and password, or Kerberos with extra
  setup. The first connection test decides how much of this v0.1 includes.

### Permissions

- **SQL Server:** `VIEW DEFINITION` in each database, plus a way into each database: a user in it, or
  `CONNECT ANY DATABASE` on the server. `VIEW ANY DEFINITION` alone does not let a login into a
  database. No `SELECT`.
- **MySQL:** `REFERENCES` on each database shows every table, column, key, index and check without
  allowing row reads or writes (tested on MySQL 8.4), and `SHOW VIEW` adds view definitions. Grant it
  on the database (`GRANT REFERENCES ON db.* TO ...`), not on single tables: MySQL shows a login only
  the tables it holds some privilege on, so a narrower grant gives a snapshot with tables missing.
- **Checked first:** catalog views return nothing, not an error, when a permission is missing.
  schemadiff checks its permissions in each database before reading and stops with exit code 2 if
  they fall short, so a weak login cannot look like a clean match.
- **Read-only connection:** whatever the login may do, schemadiff makes its own connection unable to
  change anything, so a dev login with full rights is safe to use. On MySQL the session is read-only
  (`transaction_read_only`), and the server refuses every write, DDL included. SQL Server has no
  read-only session, so the connection turns on implicit transactions and opens one as it connects,
  and never commits: `CREATE`, `ALTER` and `DROP DATABASE` are refused, and anything else is undone
  when the connection closes. Both were tested. This guards against a mistake in schemadiff, which
  runs only `SELECT` on catalog views; a login that can read structure and nothing more is still the
  better choice where one can be had.
- **Read-only by design:** it runs `SELECT` on catalog views only, naming each database in the query
  rather than switching with `USE`. The `sql` command prints statements; nothing in schemadiff runs
  them.
- **Caveat:** `VIEW DEFINITION` also shows the source of views and stored procedures, including
  anything hard-coded in them.

| Where | Who runs it |
| --- | --- |
| Dev | Any developer |
| Staging, production | Only people who hold a structure-only login there |

A saved snapshot lets anyone compare against a server later without connecting to it again.

## Milestones

Each version is useful on its own. Generating `CREATE` comes before MySQL, because only generated
setup scripts stop hand-kept copies drifting.

0. **Connection test, about an hour.** Connect to each real server with the real login and run one
   catalog query. It settles authentication and TLS before any design depends on them. Done on the
   test server as `schemadiff conntest`; the runs on the real servers are next.
1. **v0.1, SQL Server snapshot.** `snapshot` in the final format, written the same way every time,
   plus the SQL Server type test. Two snapshot folders can already be compared with `git diff`.
   Done: `schemadiff snapshot`, tested end to end against the test server.
2. **v0.2, diff and written schema.** `diff` between any two sources, `check`, scope, ignore patterns
   and the permission check.
   Done: `diff`, `check`, scope, ignore patterns and the permission check.
3. **v0.3, CREATE output.** `sql` for new tables on SQL Server, so a project can generate its setup
   scripts from the YAML.
   Done: `schemadiff sql`. Tests run its script in a new database and find no differences.
4. **v0.4, MySQL.** The second engine and its type test, plus `CREATE` output for MySQL, which also
   gives conversion between engines.
   Done: the reader and its type test, so `conntest`, `snapshot`, `diff` and `check` work on MySQL.
   MySQL tables have no schema; their files sit at `<database>/<table>.yaml`. `CREATE` output for
   MySQL is done too: `sql` writes for the source's engine, or the one `--engine` names, and tests
   run its script in a new database and find no differences. Writing for another engine than the
   source's converts between them, with a warning for anything the other engine cannot hold.
5. **v0.5, ALTER output.** `sql` for changed tables. Renames are marked with `was: old_name` on the
   column. Changes that need a table rebuild are printed as `-- manual:` comments, not attempted.
   Done: for tables both sides have, `sql` writes `ADD` for new columns, foreign keys, unique
   constraints and checks and `CREATE INDEX` for new indexes, and every other difference is a
   `-- manual:` line. Nothing it writes drops or changes data. Defaults are added, changed or
   dropped too; on SQL Server the script looks up the default constraint's name when it runs, since
   a snapshot does not keep it. An index both sides name with a different definition is rebuilt in
   one statement, unless it changes between clustered and nonclustered. A key, index or constraint
   that matches but has another name is renamed in place; MySQL can rename only indexes and unique
   keys, so other renames there stay manual. Foreign keys come after every other statement, since
   one may need a table, column or key the script adds. On SQL Server each database's script runs in
   one transaction, so a statement that fails leaves nothing changed; MySQL commits each statement
   as it goes. A SQL Server script also sets the session options that filtered indexes need, as the
   classic sqlcmd leaves QUOTED_IDENTIFIER off. A column with a feature the model does not keep,
   such as MySQL's ON UPDATE, is never restated, and MySQL restates a character column only with the
   exact collation a live database reports. A column written in the long form with `was: old_name`
   is renamed (`sp_rename` on SQL Server, `RENAME COLUMN` on MySQL) before anything else is
   compared. A column whose type only widens (a longer string, a bigger decimal, `int` to `bigint`)
   or that starts allowing nulls is changed in place (a fixed-length type never widens, as that
   pads every value). On SQL Server the script drops the indexes, unique constraints, checks,
   foreign keys and default that use the column, changes it, and makes them again; MySQL keeps them
   itself. A column in the primary key, used by a computed column or referenced by a foreign key
   stays manual, as the change would reach into other tables; any other change to a column stays a
   `-- manual:` line.
6. **v0.6, public release.** GitHub repo, license, release executables for Linux, macOS and Windows.

A project can adopt it in steps: a first YAML schema from a dev snapshot, then a diff in CI or a git
hook that warns when the written schema and a database disagree.

## Decisions and open questions

Decided:

- **Tables first.** Views, procedures and triggers come later, compared by name plus a hash of their
  normalized text.
- **Portable types by default.** Native types are allowed and flagged when they cannot move to a
  target engine. Most schemas never change engine, but portability costs little: each engine needs a
  type mapping to compare anyway, and the format is the expensive part to change later. Conversion
  checks are built only for engines actually in use.
- **A project's YAML lives in its own folder** beside any SQL files. It replaces hand-kept SQL one
  database at a time, once `CREATE` output exists, and the two are never both edited by hand.
- **YAML library: `go.yaml.in/yaml/v4`.** It is the YAML organization's maintained successor to
  `gopkg.in/yaml.v3`, stable since November 2026, with no dependencies of its own. It rejects unknown
  and duplicate keys and names the line, and its `Node` type keeps keys in file order. Apache-2.0,
  with MIT for the parts ported from libyaml; both allow an MIT release. For credentials files in
  TOML, `github.com/BurntSushi/toml`: MIT, no dependencies of its own, and a full TOML parser is too
  large and risky to write ourselves.

Open:

- [ ] License for the public release. MIT is the likely choice; both drivers allow it.
- [ ] Windows authentication on Linux and macOS: NTLM only, or Kerberos too? The connection test
      decides.
- [ ] A table scope for `snapshot` and the config. `snapshot` takes only `--db`, so getting one
      table's definition from a large database (one project's GIS database holds about 900 tables,
      of which it uses about 10) means snapshotting all of it. Add `--table` to `snapshot`, and
      `scope.tables` (include patterns) to `schemadiff.yaml` for every command. Not needed yet: a
      written schema already compares only the tables it declares.
- [x] Does `REFERENCES` give MySQL a structure-only login? Answered: yes, on MySQL 8.4 (see
      Permissions).

## Later idea: switching the database with the git branch

A dev-only way to give each git branch its own table structure.

- **Dolt** already does this for MySQL: a MySQL-compatible database with git-style branches, schema
  included.
- Nothing like it is known for SQL Server.
- **Simpler first try:** one dev database per branch. A post-checkout hook clones or picks the
  branch's database and points the app config at it, with no proxy in between.
- schemadiff helps either way: it shows what differs between two branches' databases.

## Later idea: an MCP server

`schemadiff mcp` runs the same executable as an MCP server, so an AI agent can read database
structure without a shell or SQL access. It comes after v0.2, once `diff` exists, as a thin layer
over the same packages.

| Tool | What it returns |
| --- | --- |
| `list_tables` | The tables in a source, within the scope |
| `describe` | One table's columns, keys and indexes, in the YAML format |
| `diff` | The differences between two sources, as `diff --format json` gives them |
| `check` | The problems in a schema folder |
| `sql` | The SQL that `sql` prints; nothing runs it |

- Every tool only reads. None changes a database or writes a file.
- Only connections marked `mcp: true` in `schemadiff.yaml` are offered, so an agent can be kept to
  dev while the same config names production.
- Tools take a connection name, never a connection string; those still come only from environment
  variables.
- It uses the official Go MCP SDK (`github.com/modelcontextprotocol/go-sdk`), checked for upkeep
  when the work starts.
