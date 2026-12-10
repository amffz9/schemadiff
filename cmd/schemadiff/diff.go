package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/amffz9/schemadiff/internal/config"
	"github.com/amffz9/schemadiff/internal/diff"
	"github.com/amffz9/schemadiff/internal/model"
	"github.com/amffz9/schemadiff/internal/schemafile"
)

// source is one side of a comparison: a folder or a live connection, read into the model.
type source struct {
	label string
	dbs   map[string]model.Database
	// written is true for a folder someone wrote, as opposed to a snapshot or a live database.
	written bool
	// engines are the engines the source is for: a connection's one, or a folder's list.
	engines []string
}

// diffCmd compares two sources and lists what differs.
func diffCmd(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("diff", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var dbs stringList
	fs.Var(&dbs, "db", "a database to compare; repeat for more")
	format := fs.String("format", "text", "text or json")
	ignoreNames := fs.Bool("ignore-names", false, "compare keys, indexes and constraints by definition alone")
	strictOrder := fs.Bool("strict-order", false, "count a different column order as a difference")
	extras := fs.Bool("extras", false, "list the tables a written schema does not declare")
	var schemas, tableFilter stringList
	fs.Var(&schemas, "schema", "compare only this schema; repeat for more")
	fs.Var(&tableFilter, "table", "compare only tables matching this pattern, such as Order*; repeat for more")
	pos, err := parseArgs(fs, args)
	if err != nil {
		return exitError
	}
	if len(pos) != 2 || (*format != "text" && *format != "json") {
		fmt.Fprint(stderr, "Usage: schemadiff diff SOURCE SOURCE [--db NAME]... [--schema NAME]... [--table PATTERN]...\n"+
			"       [--ignore-names] [--strict-order] [--extras] [--format text|json]\n")
		return exitError
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	a, b, err := loadSides(ctx, pos, dbs, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "schemadiff: %v\n", err)
		return exitError
	}
	opts := diff.Options{DeclaredA: a.written, DeclaredB: b.written, IgnoreNames: *ignoreNames, StrictOrder: *strictOrder}
	filter, err := loadFilter(schemas, tableFilter)
	if err != nil {
		fmt.Fprintf(stderr, "schemadiff: %v\n", err)
		return exitError
	}
	rows, skipped := compareSources(a, b, filter, opts)
	found := false
	for _, r := range rows {
		if !r.Note {
			found = true
		}
	}

	if *format == "json" {
		if err := writeDiffJSON(stdout, a, b, rows, skipped); err != nil {
			fmt.Fprintf(stderr, "schemadiff: %v\n", err)
			return exitError
		}
	} else {
		writeDiffText(stdout, a, b, rows)
		if len(skipped) > 0 {
			if *extras {
				for _, s := range skipped {
					fmt.Fprintf(stdout, "not in %s: %s\n", writtenLabel(a, b), s)
				}
			} else {
				fmt.Fprintf(stderr, "%s %s not in %s; --extras lists them.\n",
					count(len(skipped), "table"), pick(len(skipped), "is", "are"), writtenLabel(a, b))
			}
		}
		if !found {
			fmt.Fprintln(stderr, "No differences.")
		}
	}
	if found {
		return exitFound
	}
	return exitOK
}

// loadSides loads the two sources diff compares, narrowed to the databases asked for. Folders
// load first, so a live side reads the databases a folder has unless told otherwise.
func loadSides(ctx context.Context, pos, dbs []string, stderr io.Writer) (*source, *source, error) {
	chosen := append([]string(nil), dbs...)
	sides := make([]*source, 2)
	var err error
	for i, arg := range pos {
		if isFolder(arg) {
			if sides[i], err = loadFolder(arg, stderr); err != nil {
				return nil, nil, err
			}
			if len(dbs) == 0 {
				for name := range sides[i].dbs {
					dbs = append(dbs, name)
				}
			}
		}
	}
	for i, arg := range pos {
		if sides[i] == nil {
			if sides[i], err = loadLive(ctx, arg, dbs); err != nil {
				return nil, nil, err
			}
		}
	}
	narrow(chosen, sides[0], sides[1])
	return sides[0], sides[1], nil
}

// diffRow is one difference, with the database it is in.
type diffRow struct {
	Database string `json:"database"`
	diff.Difference
}

// compareSources compares each database the two sources have, and returns the differences and
// the tables left out because a written side does not declare them.
func compareSources(a, b *source, filter diff.Filter, opts diff.Options) (rows []diffRow, skipped []string) {
	for _, name := range sortedNames(a.dbs, b.dbs) {
		da, inA := a.dbs[name]
		db, inB := b.dbs[name]
		switch {
		case inA && inB:
			r := diff.Compare(filter.Apply(da), filter.Apply(db), opts)
			for _, d := range r.Differences {
				rows = append(rows, diffRow{name, d})
			}
			for _, s := range r.Skipped {
				skipped = append(skipped, name+": "+s)
			}
		case inA:
			rows = append(rows, diffRow{name, diff.Difference{What: "database", A: "present"}})
		default:
			rows = append(rows, diffRow{name, diff.Difference{What: "database", B: "present"}})
		}
	}
	return rows, skipped
}

// writeDiffJSON writes the differences as one JSON document.
func writeDiffJSON(w io.Writer, a, b *source, rows []diffRow, skipped []string) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	out := struct {
		A           string    `json:"a"`
		B           string    `json:"b"`
		Differences []diffRow `json:"differences"`
		Skipped     []string  `json:"skipped,omitempty"`
	}{a.label, b.label, rows, skipped}
	if out.Differences == nil {
		out.Differences = []diffRow{}
	}
	return enc.Encode(out)
}

// writeDiffText writes each difference on a line, saying which side has what.
func writeDiffText(w io.Writer, a, b *source, rows []diffRow) {
	for _, r := range rows {
		where := r.Database
		if r.Table != "" {
			where += "." + r.Table
		}
		prefix := ""
		if r.Note {
			prefix = "note: "
		}
		switch {
		case r.A == "":
			fmt.Fprintf(w, "%s%s: %s only in %s: %s\n", prefix, where, r.What, b.label, r.B)
		case r.B == "":
			fmt.Fprintf(w, "%s%s: %s only in %s: %s\n", prefix, where, r.What, a.label, r.A)
		default:
			fmt.Fprintf(w, "%s%s: %s: %s in %s, %s in %s\n", prefix, where, r.What, r.A, a.label, r.B, b.label)
		}
	}
}

func isFolder(arg string) bool {
	_, err := os.Stat(filepath.Join(arg, schemafile.ManifestName))
	return err == nil
}

// loadFolder reads a folder, refusing one with errors; warnings go to stderr.
func loadFolder(dir string, stderr io.Writer) (*source, error) {
	f, problems, err := schemafile.ReadFolder(dir)
	if err != nil {
		return nil, err
	}
	for _, p := range problems {
		if !p.Warning {
			return nil, fmt.Errorf("%s has errors; run schemadiff check %s", dir, dir)
		}
	}
	for _, p := range problems {
		fmt.Fprintf(stderr, "warning: %s: %s\n", filepath.Join(dir, p.File), p.Msg)
	}
	s := &source{label: dir, dbs: map[string]model.Database{}, written: f.Manifest.Snapshot == nil,
		engines: f.Manifest.Engines}
	for _, db := range f.Databases {
		s.dbs[db.Name] = db
	}
	return s, nil
}

// loadLive reads a connection's databases, by their usual names.
func loadLive(ctx context.Context, name string, dbs []string) (*source, error) {
	cfg, target, err := loadTarget(name)
	if err != nil {
		return nil, err
	}
	c, err := openConn(ctx, target)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	access, err := c.Databases(ctx)
	if err != nil {
		return nil, err
	}
	names := cfg.Connections[name].DatabaseNames
	wanted, err := chooseDatabases(dbs, cfg.Scope.Databases, access, names)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	s := &source{label: name, dbs: map[string]model.Database{}, engines: []string{target.Engine}}
	for _, usual := range wanted {
		db, err := c.ReadDatabase(ctx, serverName(usual, names))
		if err != nil {
			return nil, err
		}
		db.Name = usual
		s.dbs[usual] = db
	}
	return s, nil
}

func sortedNames(maps ...map[string]model.Database) []string {
	seen := map[string]bool{}
	var names []string
	for _, m := range maps {
		for k := range m {
			if !seen[k] {
				seen[k] = true
				names = append(names, k)
			}
		}
	}
	sort.Strings(names)
	return names
}

// writtenLabel names the written schema of the two sides, for messages about skipped tables.
func writtenLabel(a, b *source) string {
	if a.written {
		return a.label
	}
	return b.label
}

// narrow keeps only the databases chosen with --db, or else, when one side is a written schema,
// only the databases it declares.
func narrow(chosen []string, sides ...*source) {
	keep := map[string]bool{}
	for _, name := range chosen {
		keep[name] = true
	}
	if len(chosen) == 0 {
		for _, s := range sides {
			if s.written {
				for name := range s.dbs {
					keep[name] = true
				}
			}
		}
		if len(keep) == 0 {
			return
		}
	}
	for _, s := range sides {
		for name := range s.dbs {
			if !keep[name] {
				delete(s.dbs, name)
			}
		}
	}
}

// loadFilter builds the filter for a comparison from the project config and the run's flags.
func loadFilter(schemas, tables []string) (diff.Filter, error) {
	cfg, err := config.Load(config.FileName)
	if err != nil {
		return diff.Filter{}, err
	}
	f := diff.Filter{
		Schemas: schemas, Tables: tables,
		ExcludeSchemas: cfg.Scope.ExcludeSchemas, IgnoreTables: cfg.Ignore.Tables,
	}
	for _, c := range cfg.Ignore.Columns {
		f.IgnoreColumns = append(f.IgnoreColumns, diff.ColumnRule{Tables: c.Tables, Names: c.Names})
	}
	return f, nil
}
