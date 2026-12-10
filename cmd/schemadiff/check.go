package main

import (
	"encoding/json"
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
	format := fs.String("format", "text", "text or json")
	pos, err := parseArgs(fs, args)
	if err != nil {
		return exitError
	}
	if len(pos) != 1 || (*format != "text" && *format != "json") {
		fmt.Fprint(stderr, "Usage: schemadiff check FOLDER [--strict] [--format text|json]\n")
		return exitError
	}
	f, problems, err := schemafile.ReadFolder(pos[0])
	if err != nil {
		fmt.Fprintf(stderr, "schemadiff: %v\n", err)
		return exitError
	}
	errs := 0
	for _, p := range problems {
		if !p.Warning {
			errs++
		}
	}
	tables := 0
	for _, db := range f.Databases {
		tables += len(db.Tables)
	}
	if *format == "json" {
		type problem struct {
			File    string `json:"file"`
			Message string `json:"message"`
			Warning bool   `json:"warning,omitempty"`
		}
		out := struct {
			Folder    string    `json:"folder"`
			Databases int       `json:"databases"`
			Tables    int       `json:"tables"`
			Problems  []problem `json:"problems"`
		}{pos[0], len(f.Databases), tables, []problem{}}
		for _, p := range problems {
			out.Problems = append(out.Problems, problem{p.File, p.Msg, p.Warning})
		}
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(out); err != nil {
			fmt.Fprintf(stderr, "schemadiff: %v\n", err)
			return exitError
		}
	} else {
		for _, p := range problems {
			fmt.Fprintln(stdout, p)
		}
		fmt.Fprintf(stderr, "Checked %s in %s: %s, %s.\n", count(tables, "table"), count(len(f.Databases), "database"),
			count(errs, "error"), count(len(problems)-errs, "warning"))
	}
	if errs > 0 || (*strict && len(problems) > 0) {
		return exitFound
	}
	return exitOK
}
