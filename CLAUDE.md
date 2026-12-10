# schemadiff

A Go command-line tool that compares database structure (schemas, tables, columns, indexes, keys,
constraints) between live databases, saved snapshots and a written YAML schema. It never reads rows
and never changes a database.

- Design: `docs/design.md`. Its Milestones and Open questions sections hold the plan and progress.
- Code standards: `docs/standards.md`. Its pre-commit hook runs the checks; never skip it with
  `--no-verify`.
- Commit directly to `main` unless asked for a branch.
