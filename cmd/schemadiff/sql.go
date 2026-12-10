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

	if *engine == "" {
		// The target's engine, as the SQL is for it, else the source's.
		engines := from.engines
		if target != nil {
			engines = target.engines
		}
		if len(engines) != 1 {
			fmt.Fprintf(stderr, "schemadiff: %s is for %d engines; choose one with --engine\n", pos[len(pos)-1], len(engines))
			return exitError
		}
		*engine = engines[0]
	}
	createScript, alterScript, wrapScript := sqlserver.CreateScript, sqlserver.AlterScript, sqlserver.WrapScript
	switch *engine {
	case "sqlserver":
	case "mysql":
		createScript, alterScript, wrapScript = mysql.CreateScript, mysql.AlterScript, mysql.WrapScript
	default:
		fmt.Fprintf(stderr, "schemadiff: no SQL for engine %q; choose sqlserver or mysql\n", *engine)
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
		tables := filter.Apply(from.dbs[name]).Tables
		var b strings.Builder
		var warnings []string
		// Foreign keys of tables that exist come after everything else, as one may reference a
		// table, column or key the script adds.
		var laterKeys []func()
		if target != nil {
			have := map[string]model.Table{}
			for _, t := range filter.Apply(target.dbs[name]).Tables {
				have[t.Schema+"."+t.Name] = t
			}
			// Every table of the target counts here, filtered or not: a column another table's
			// foreign key references cannot simply be dropped and made again.
			referenced := referencedColumns(target.dbs[name])
			var missing []model.Table
			for _, t := range tables {
				current, ok := have[t.Schema+"."+t.Name]
				if !ok {
					missing = append(missing, t)
					continue
				}
				p := diff.Plan(t, current, diff.Options{}, referenced[t.Schema+"."+t.Name])
				var manual []string
				for _, d := range p.Manual {
					manual = append(manual, describeStep(d, from.label, target.label))
				}
				keys := diff.TablePlan{AddForeignKeys: p.AddForeignKeys}
				p.AddForeignKeys = nil
				script, w := alterScript(t, p, manual)
				b.WriteString(script)
				warnings = append(warnings, w...)
				if len(keys.AddForeignKeys) > 0 {
					laterKeys = append(laterKeys, func() {
						script, w := alterScript(t, keys, nil)
						b.WriteString(script)
						warnings = append(warnings, w...)
					})
				}
			}
			tables = missing
			if !from.written {
				// Tables only the target has are never dropped; a person decides.
				wanted := map[string]bool{}
				for _, t := range filter.Apply(from.dbs[name]).Tables {
					wanted[t.Schema+"."+t.Name] = true
				}
				for _, t := range filter.Apply(target.dbs[name]).Tables {
					if !wanted[t.Schema+"."+t.Name] {
						fmt.Fprintf(&b, "%s table %s only in %s\n", sqlscript.ManualPrefix, strings.TrimPrefix(t.Schema+"."+t.Name, "."), target.label)
					}
				}
			}
		}
		if len(tables) > 0 {
			script, w := createScript(tables)
			b.WriteString(script)
			warnings = append(warnings, w...)
		}
		for _, f := range laterKeys {
			f()
		}
		script := b.String()
		statements := false
		for _, line := range strings.Split(script, "\n") {
			if strings.HasPrefix(line, sqlscript.ManualPrefix) {
				manualSteps++
			} else if line != "" && !strings.HasPrefix(line, "--") {
				statements = true
			}
		}
		if statements {
			script = wrapScript(script)
		}
		if script != "" {
			fmt.Fprintf(stdout, "-- Database %s\n\n%s", name, script)
		}
		for _, w := range warnings {
			fmt.Fprintf(stderr, "warning: %s.%s\n", name, w)
		}
	}
	if manualSteps > 0 {
		fmt.Fprintf(stderr, "%s %s a person; %s the %s %s.\n", count(manualSteps, "difference"), pick(manualSteps, "needs", "need"),
			pick(manualSteps, "it is", "they are"), sqlscript.ManualPrefix, pick(manualSteps, "line", "lines"))
	}
	return exitOK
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
