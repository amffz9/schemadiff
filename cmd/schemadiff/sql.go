package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/amffz9/schemadiff/internal/diff"
	"github.com/amffz9/schemadiff/internal/engine/mysql"
	"github.com/amffz9/schemadiff/internal/engine/sqlserver"
	"github.com/amffz9/schemadiff/internal/model"
	"github.com/amffz9/schemadiff/internal/sqlscript"
)

// sqlCmd prints the SQL that creates a source's tables, for a person to review and run; nothing
// here runs it. With a second source, it creates only the tables that source lacks.
func sqlCmd(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("sql", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var dbs stringList
	fs.Var(&dbs, "db", "a database to read; repeat for more")
	engine := fs.String("engine", "", "the engine to write SQL for; the default is the source's")
	var schemas, tableFilter stringList
	fs.Var(&schemas, "schema", "only this schema; repeat for more")
	fs.Var(&tableFilter, "table", "only tables matching this pattern, such as Order*; repeat for more")
	pos, err := parseArgs(fs, args)
	if err != nil {
		return exitError
	}
	if len(pos) < 1 || len(pos) > 2 {
		fmt.Fprint(stderr, "Usage: schemadiff sql SOURCE [TARGET] [--db NAME]... [--schema NAME]... [--table PATTERN]...\n"+
			"       [--engine sqlserver|mysql]\n")
		return exitError
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	chosen := append([]string(nil), dbs...)
	load := func(arg string) (*source, error) {
		if isFolder(arg) {
			s, err := loadFolder(arg, stderr)
			if err == nil && len(dbs) == 0 {
				for name := range s.dbs {
					dbs = append(dbs, name)
				}
			}
			return s, err
		}
		return loadLive(ctx, arg, dbs)
	}
	from, err := load(pos[0])
	if err != nil {
		fmt.Fprintf(stderr, "schemadiff: %v\n", err)
		return exitError
	}
	var target *source
	if len(pos) == 2 {
		if target, err = load(pos[1]); err != nil {
			fmt.Fprintf(stderr, "schemadiff: %v\n", err)
			return exitError
		}
	}

	w, err := chooseWriter(*engine, from, target, pos[len(pos)-1])
	if err != nil {
		fmt.Fprintf(stderr, "schemadiff: %v\n", err)
		return exitError
	}
	if target != nil {
		narrow(chosen, from, target)
	} else {
		narrow(chosen, from)
	}
	filter, err := loadFilter(schemas, tableFilter)
	if err != nil {
		fmt.Fprintf(stderr, "schemadiff: %v\n", err)
		return exitError
	}
	manualSteps := 0
	for _, name := range sortedNames(from.dbs) {
		script, warnings := w.database(name, from, target, filter)
		manual, statements := countLines(script)
		manualSteps += manual
		if statements {
			script = w.wrap(script)
		}
		if script != "" {
			fmt.Fprintf(stdout, "-- Database %s\n\n%s", name, script)
		}
		for _, warning := range warnings {
			fmt.Fprintf(stderr, "warning: %s.%s\n", name, warning)
		}
	}
	if manualSteps > 0 {
		fmt.Fprintf(stderr, "%s %s a person; %s the %s %s.\n", count(manualSteps, "difference"), pick(manualSteps, "needs", "need"),
			pick(manualSteps, "it is", "they are"), sqlscript.ManualPrefix, pick(manualSteps, "line", "lines"))
	}
	return exitOK
}

// scriptWriter is one engine's way of writing SQL.
type scriptWriter struct {
	create func([]model.Table) (string, []string)
	alter  func(model.Table, diff.TablePlan, []string) (string, []string)
	wrap   func(string) string
}

// chooseWriter picks the engine to write SQL for: the one asked for, else the target's, as the
// SQL is for it, else the source's. last names the source whose engine counts, for the error.
func chooseWriter(engine string, from, target *source, last string) (scriptWriter, error) {
	if engine == "" {
		engines := from.engines
		if target != nil {
			engines = target.engines
		}
		if len(engines) != 1 {
			return scriptWriter{}, fmt.Errorf("%s is for %d engines; choose one with --engine", last, len(engines))
		}
		engine = engines[0]
	}
	switch engine {
	case "sqlserver":
		return scriptWriter{sqlserver.CreateScript, sqlserver.AlterScript, sqlserver.WrapScript}, nil
	case "mysql":
		return scriptWriter{mysql.CreateScript, mysql.AlterScript, mysql.WrapScript}, nil
	}
	return scriptWriter{}, fmt.Errorf("no SQL for engine %q; choose sqlserver or mysql", engine)
}

// database writes the script for one database: ALTER for the tables the target has, CREATE for
// the rest, and the foreign keys of altered tables last, as one may reference a table, column or
// key the script adds. Without a target every table is created.
func (w scriptWriter) database(name string, from, target *source, filter diff.Filter) (string, []string) {
	var b strings.Builder
	var warnings []string
	write := func(script string, w []string) {
		b.WriteString(script)
		warnings = append(warnings, w...)
	}
	tables := filter.Apply(from.dbs[name]).Tables
	var laterKeys []func()
	if target != nil {
		var missing []model.Table
		missing, laterKeys = w.alterTables(tables, target.dbs[name], filter, from.label, target.label, write)
		tables = missing
		if !from.written {
			b.WriteString(onlyInTarget(from.dbs[name], target.dbs[name], filter, target.label))
		}
	}
	if len(tables) > 0 {
		write(w.create(tables))
	}
	for _, f := range laterKeys {
		f()
	}
	return b.String(), warnings
}

// alterTables writes the ALTER script for each table the target database has, and returns the
// tables it lacks, to be created, and the foreign keys to add once everything else is done.
func (w scriptWriter) alterTables(tables []model.Table, targetDB model.Database, filter diff.Filter, fromLabel, targetLabel string,
	write func(string, []string)) (missing []model.Table, laterKeys []func()) {
	have := map[string]model.Table{}
	for _, t := range filter.Apply(targetDB).Tables {
		have[t.Schema+"."+t.Name] = t
	}
	// Every table of the target counts here, filtered or not: a column another table's foreign
	// key references cannot simply be dropped and made again.
	referenced := referencedColumns(targetDB)
	for _, t := range tables {
		current, ok := have[t.Schema+"."+t.Name]
		if !ok {
			missing = append(missing, t)
			continue
		}
		p := diff.Plan(t, current, diff.Options{}, referenced[t.Schema+"."+t.Name])
		var manual []string
		for _, d := range p.Manual {
			manual = append(manual, describeStep(d, fromLabel, targetLabel))
		}
		keys := diff.TablePlan{AddForeignKeys: p.AddForeignKeys}
		p.AddForeignKeys = nil
		write(w.alter(t, p, manual))
		if len(keys.AddForeignKeys) > 0 {
			laterKeys = append(laterKeys, func() { write(w.alter(t, keys, nil)) })
		}
	}
	return missing, laterKeys
}

// onlyInTarget writes a manual line for each table only the target has. They are never dropped;
// a person decides.
func onlyInTarget(fromDB, targetDB model.Database, filter diff.Filter, targetLabel string) string {
	wanted := map[string]bool{}
	for _, t := range filter.Apply(fromDB).Tables {
		wanted[t.Schema+"."+t.Name] = true
	}
	var b strings.Builder
	for _, t := range filter.Apply(targetDB).Tables {
		if !wanted[t.Schema+"."+t.Name] {
			fmt.Fprintf(&b, "%s table %s only in %s\n", sqlscript.ManualPrefix, strings.TrimPrefix(t.Schema+"."+t.Name, "."), targetLabel)
		}
	}
	return b.String()
}

// countLines counts a script's manual lines, and says whether it holds any statement.
func countLines(script string) (manual int, statements bool) {
	for _, line := range strings.Split(script, "\n") {
		if strings.HasPrefix(line, sqlscript.ManualPrefix) {
			manual++
		} else if line != "" && !strings.HasPrefix(line, "--") {
			statements = true
		}
	}
	return manual, statements
}

// describeStep says what a manual step is, in the words diff uses.
func describeStep(d diff.Difference, from, to string) string {
	switch {
	case d.B == "":
		return fmt.Sprintf("%s only in %s: %s", d.What, from, d.A)
	case d.A == "":
		return fmt.Sprintf("%s only in %s: %s", d.What, to, d.B)
	}
	return fmt.Sprintf("%s: %s in %s, %s in %s", d.What, d.A, from, d.B, to)
}

// referencedColumns maps each table, by schema.table, to its columns that foreign keys in the
// database reference.
func referencedColumns(db model.Database) map[string]map[string]bool {
	out := map[string]map[string]bool{}
	for _, t := range db.Tables {
		for _, fk := range t.ForeignKeys {
			schema := fk.RefSchema
			if schema == "" {
				schema = t.Schema
			}
			key := schema + "." + fk.RefTable
			if out[key] == nil {
				out[key] = map[string]bool{}
			}
			for _, c := range fk.RefColumns {
				out[key][c] = true
			}
		}
	}
	return out
}
