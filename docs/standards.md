# Code standards

The aim is plain Go that someone new can read from top to bottom. When a rule here gets in the
way, change the rule in this file rather than working around it.

## Checks before every commit

Anything that must happen on every commit is a git hook, not something to remember. Turn the hooks
on once in each clone:

```
git config core.hooksPath .githooks
```

`.githooks/pre-commit` then stops a commit when:

- a tracked file looks like it holds a connection string with a password (a line that must look like
  one, such as a test fixture, can carry the word `notsecret`),
- `gofmt -l .` lists a file,
- `go.mod` or `go.sum` is not tidy,
- `go vet ./...` or `go test ./...` fails.

Never skip the hook with `--no-verify`. If a check is wrong, fix the check.

The `go` line in `go.mod` is set to the Go release in use when the module is created, and is raised
on purpose, never as a side effect.

## Dependencies

- Use the standard library first.
- Add a module only when writing the code ourselves would be large or risky, and only if the module
  is maintained and its license allows an MIT release.
- Modules: the SQL Server driver, the MySQL driver, one YAML library and one TOML library, for
  credentials files. Anything else is discussed first.

## Layout

```
cmd/schemadiff/       main: reads arguments, calls packages, prints, sets the exit code
internal/model/       the shared model; imports no other internal package
internal/engine/...   one package per engine (sqlserver, mysql)
internal/...          one package per part of the design: config, YAML format, diff, report
```

- Imports point toward `model`: engines, the YAML format and the diff use `model`, and only `main`
  connects the packages to each other.
- Name a package for what it holds: short, lowercase, singular. No `util`, `common` or `helpers`.
- Code that only one package uses lives in that package.

## Writing code

- Use plain structs and functions. Add an interface only when it has two implementations, like the
  engine interface, and declare it in the package that uses it.
- No package-level mutable state and no `init` with side effects. Pass config and connections as
  arguments.
- No goroutines, generics or reflection without a measured reason.
- Output is deterministic. Sort before writing anything that comes from a map, so the same database
  gives the same snapshot every time.
- Every exported name has a doc comment. Other comments explain why, not what.

## Errors and output

- Return errors; don't panic. Add context when passing an error up:
  `fmt.Errorf("reading columns of %s: %w", table, err)`.
- Only `main` prints errors and chooses the exit code: 0 for no differences, 1 for differences, 2 for
  an error.
- Results go to stdout and messages go to stderr, so `--format json` output is always clean.
- Logins come only from the user's logins file or an environment variable the config names.
  Passwords and connection strings never appear in output, errors, logs or committed files.

## Database access

- Run `SELECT` on catalog views only. Each query is a constant in its engine package.
- Pass values as query parameters. Database and schema names that must go inside the SQL text are
  quoted with the engine's identifier quoting function, and that function has its own test.
- Every query runs with a context that has a timeout.

## Writing SQL

- Scripts are built with `internal/sqlscript`. A statement with a fixed shape is one format string,
  `s.Statement("ALTER TABLE %s ADD %s", table, column)`. A statement with optional clauses is one
  `Words(...)` call that lists its parts in SQL order, with `If(cond, text)` for each optional one.
  Don't build statements with `+=` chains.
- Names go through the engine's quote function and text inside string literals through
  `sqlscript.String`, at the point where they enter the SQL, never earlier.
- A statement too long for one line, such as a lookup that runs inside `EXEC`, is a named variable
  built from its lines, with a comment that says what each placeholder holds.
- A line left to a person starts with `sqlscript.ManualPrefix`; write it with `Script.Manual`.

## Tests

- Use the standard `testing` package with table-driven tests. No assertion library.
- Unit tests need no database. Tests that need one read their connection string from an environment
  variable (`SCHEMADIFF_TEST_SQLSERVER`, `SCHEMADIFF_TEST_MYSQL`) and skip when it is not set, so
  the pre-commit hook runs only the unit tests.
- `scripts/testdb up` starts the test SQL Server and MySQL in Docker (`compose.yaml`), and
  `scripts/testdb test` runs every test against them, keeping each run's full output in
  `tmp/test-logs` so a failure that does not repeat can still be read. Their password lives outside
  the repository, in `~/.config/schemadiff/testdb`.
- Database tests in different packages run at the same time against the same servers. Each test
  uses its own database names, and statements that can lose a deadlock (creating and dropping
  databases on SQL Server) retry.
- Snapshot and report output is checked against golden files in `testdata/`. Run
  `go test ./... -update` to rewrite them, and review the diff before committing.
- Each engine has a type test against a real instance, written before the diff code that relies on
  it.
- Examples, tests and fixtures use neutral names: `Sales`, `Inventory`, `Orders`, `Customers`, `dev`,
  `staging`, `prod`.

## Commits

- Make small commits that each leave the checks passing.
- Use a short summary line in the imperative ("Add SQL Server type test"), and a body that explains
  why when that isn't obvious.
- A change to the design goes in `docs/design.md` in the same commit as the code that depends on it.
