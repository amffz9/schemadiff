package main

import (
	"flag"
	"fmt"
	"io"

	"github.com/amffz9/schemadiff/internal/schemafile"
)

// exitFound means a command found differences or problems.
const exitFound = 1

// check reads a schema or snapshot folder and lists every problem in its files. It exits 1 when
// it finds an error, or with --strict any warning; otherwise warnings leave it at 0.
func check(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	fs.SetOutput(stderr)
	strict := fs.Bool("strict", false, "count warnings, such as types one target engine lacks, as errors")
	pos, err := parseArgs(fs, args)
	if err != nil {
		return exitError
	}
	if len(pos) != 1 {
		fmt.Fprint(stderr, "Usage: schemadiff check FOLDER [--strict]\n")
		return exitError
	}
	f, problems, err := schemafile.ReadFolder(pos[0])
	if err != nil {
		fmt.Fprintf(stderr, "schemadiff: %v\n", err)
		return exitError
	}
	errs := 0
	for _, p := range problems {
		fmt.Fprintln(stdout, p)
		if !p.Warning {
			errs++
		}
	}
	tables := 0
	for _, db := range f.Databases {
		tables += len(db.Tables)
	}
	fmt.Fprintf(stderr, "Checked %d tables in %d databases: %d errors, %d warnings.\n",
		tables, len(f.Databases), errs, len(problems)-errs)
	if errs > 0 || (*strict && len(problems) > 0) {
		return exitFound
	}
	return exitOK
}
