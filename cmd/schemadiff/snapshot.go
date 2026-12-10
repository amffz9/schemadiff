package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/amffz9/schemadiff/internal/engine/sqlserver"
	"github.com/amffz9/schemadiff/internal/schemafile"
)

// systemDatabases are left out when a snapshot takes every database.
var systemDatabases = map[string]bool{"master": true, "model": true, "msdb": true, "tempdb": true}

// snapshot reads the structure of a connection's databases and writes it as YAML.
func snapshot(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("snapshot", flag.ContinueOnError)
	fs.SetOutput(stderr)
	out := fs.String("out", "", "folder to write the snapshot to (required)")
	var dbs stringList
	fs.Var(&dbs, "db", "a database to read; repeat for more (default: the config's scope, or every database)")
	pos, err := parseArgs(fs, args)
	if err != nil {
		return exitError
	}
	if len(pos) != 1 || *out == "" {
		fmt.Fprint(stderr, "Usage: schemadiff snapshot CONNECTION --out DIR [--db NAME]...\n")
		return exitError
	}
	name := pos[0]

	cfg, target, err := loadTarget(name)
	if err != nil {
		fmt.Fprintf(stderr, "schemadiff: %v\n", err)
		return exitError
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	c, err := openConn(ctx, target)
	if err != nil {
		fmt.Fprintf(stderr, "schemadiff: %v\n", err)
		return exitError
	}
	defer c.Close()

	server, err := c.Server(ctx)
	if err != nil {
		fmt.Fprintf(stderr, "schemadiff: %v\n", err)
		return exitError
	}
	access, err := c.Databases(ctx)
	if err != nil {
		fmt.Fprintf(stderr, "schemadiff: %v\n", err)
		return exitError
	}

	names := cfg.Connections[name].DatabaseNames
	wanted, err := chooseDatabases(dbs, cfg.Scope.Databases, access, names)
	if err != nil {
		fmt.Fprintf(stderr, "schemadiff: %v\n", err)
		return exitError
	}

	snap := schemafile.Snapshot{
		Connection: name, Engine: target.Engine, ServerVersion: server.Version, Taken: time.Now(),
	}
	tables, unsupported := 0, 0
	for _, usual := range wanted {
		db, err := c.ReadDatabase(ctx, serverName(usual, names))
		if err != nil {
			fmt.Fprintf(stderr, "schemadiff: %v\n", err)
			return exitError
		}
		db.Name = usual
		for _, t := range db.Tables {
			if len(t.Unsupported) > 0 {
				unsupported++
			}
		}
		tables += len(db.Tables)
		snap.Databases = append(snap.Databases, db)
	}

	if err := schemafile.WriteSnapshot(*out, snap); err != nil {
		fmt.Fprintf(stderr, "schemadiff: %v\n", err)
		return exitError
	}
	fmt.Fprintf(stderr, "Wrote %s from %s to %s.\n", count(tables, "table"), count(len(snap.Databases), "database"), *out)
	if unsupported > 0 {
		fmt.Fprintf(stderr, "%s %s features schemadiff does not compare; %s under unsupported.\n",
			count(unsupported, "table"), pick(unsupported, "uses", "use"), pick(unsupported, "its file lists them", "their files list them"))
	}
	return exitOK
}

// chooseDatabases decides which databases to read, by their usual names: those given with --db,
// else the config's scope, else every database the login can enter. Each must be one the login
// can enter and see the structure of, since the catalog hides what a login cannot see rather than
// failing, and a partial read would look like a clean one.
func chooseDatabases(flagDBs, scope []string, access []sqlserver.Database, names map[string]string) ([]string, error) {
	byName := map[string]sqlserver.Database{}
	for _, d := range access {
		byName[d.Name] = d
	}

	wanted := flagDBs
	if len(wanted) == 0 {
		wanted = scope
	}
	if len(wanted) == 0 {
		usual := map[string]string{}
		for u, s := range names {
			usual[s] = u
		}
		for _, d := range access {
			if d.Access && !systemDatabases[d.Name] {
				u := d.Name
				if n, ok := usual[d.Name]; ok {
					u = n
				}
				wanted = append(wanted, u)
			}
		}
		if len(wanted) == 0 {
			return nil, fmt.Errorf("the login can enter no user databases")
		}
	}

	var missing []string
	for _, u := range wanted {
		d, ok := byName[serverName(u, names)]
		switch {
		case !ok:
			missing = append(missing, serverName(u, names)+" (no such database)")
		case !d.Access:
			missing = append(missing, d.Name+" (no access)")
		case !d.ViewDefinition:
			missing = append(missing, d.Name+" (no VIEW DEFINITION)")
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("the login cannot read the structure of: %s", strings.Join(missing, ", "))
	}
	sort.Strings(wanted)
	return wanted, nil
}

// serverName is a database's name on this server, which config can map from its usual name.
func serverName(usual string, names map[string]string) string {
	if n, ok := names[usual]; ok {
		return n
	}
	return usual
}

// stringList is a flag that can be given more than once.
type stringList []string

func (s *stringList) String() string     { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error { *s = append(*s, v); return nil }

// parseArgs parses flags wherever they appear among the arguments, which the flag package alone
// does not: it stops at the first argument that is not a flag. It returns the other arguments.
func parseArgs(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		args = fs.Args()
		if len(args) == 0 {
			return pos, nil
		}
		pos = append(pos, args[0])
		args = args[1:]
	}
}
