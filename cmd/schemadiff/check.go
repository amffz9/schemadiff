package main

import (
	"fmt"
	"io"

	"github.com/amffz9/schemadiff/internal/schemafile"
)

// exitFound means a command found differences or problems.
const exitFound = 1

// check reads a schema or snapshot folder and lists every problem in its files. It exits 1 when
// it finds an error; warnings alone leave it at 0.
func check(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprint(stderr, "Usage: schemadiff check FOLDER\n")
		return exitError
	}
	f, problems, err := schemafile.ReadFolder(args[0])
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
	if errs > 0 {
		return exitFound
	}
	return exitOK
}
