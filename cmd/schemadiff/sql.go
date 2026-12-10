package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/amffz9/schemadiff/internal/engine/mysql"
	"github.com/amffz9/schemadiff/internal/engine/sqlserver"
	"github.com/amffz9/schemadiff/internal/model"
)

// sqlCmd prints the SQL that creates a source's tables, for a person to review and run; nothing
// here runs it. With a second source, it creates only the tables that source lacks.
func sqlCmd(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("sql", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var dbs stringList
	fs.Var(&dbs, "db", "a database to read; repeat for more")
	engine := fs.String("engine", "", "the engine to write SQL for; the default is the source's")
	pos, err := parseArgs(fs, args)
	if err != nil {
		return exitError
	}
	if len(pos) < 1 || len(pos) > 2 {
		fmt.Fprint(stderr, "Usage: schemadiff sql SOURCE [TARGET] [--db NAME]... [--engine sqlserver|mysql]\n")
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
	createScript := sqlserver.CreateScript
	switch *engine {
	case "sqlserver":
	case "mysql":
		createScript = mysql.CreateScript
	default:
		fmt.Fprintf(stderr, "schemadiff: no SQL for engine %q; choose sqlserver or mysql\n", *engine)
		return exitError
	}
	if target != nil {
		narrow(chosen, from, target)
	} else {
		narrow(chosen, from)
	}
	differing := 0
	for _, name := range sortedNames(from.dbs) {
		tables := from.dbs[name].Tables
		if target != nil {
			have := map[string]bool{}
			for _, t := range target.dbs[name].Tables {
				have[t.Schema+"."+t.Name] = true
			}
			var missing []model.Table
			for _, t := range tables {
				if !have[t.Schema+"."+t.Name] {
					missing = append(missing, t)
				}
			}
			differing += len(tables) - len(missing)
			tables = missing
		}
		if len(tables) == 0 {
			continue
		}
		script, warnings := createScript(tables)
		fmt.Fprintf(stdout, "-- Database %s\n\n%s", name, script)
		for _, w := range warnings {
			fmt.Fprintf(stderr, "warning: %s.%s\n", name, w)
		}
	}
	if target != nil && differing > 0 {
		fmt.Fprintf(stderr, "Only new tables are written; ALTER for tables both sides have comes later. schemadiff diff lists what differs.\n")
	}
	return exitOK
}
