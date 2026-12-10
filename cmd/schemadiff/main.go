// Command schemadiff compares database structure between live databases, snapshots and a
// written YAML schema.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"text/tabwriter"
	"time"

	"github.com/amffz9/schemadiff/internal/engine/sqlserver"
)

// Exit codes, the same for every command.
const (
	exitOK    = 0
	exitError = 2
)

const usage = `Usage:
  schemadiff conntest ENV_VAR    connect to the SQL Server whose connection string is in ENV_VAR
                                 and list the databases the login can see
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return exitError
	}
	switch args[0] {
	case "conntest":
		return connTest(args[1:], stdout, stderr)
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
		return exitOK
	default:
		fmt.Fprintf(stderr, "schemadiff: unknown command %q\n\n%s", args[0], usage)
		return exitError
	}
}

// connTest connects with a connection string from an environment variable, then prints the
// server, the login and each database's access, so a login can be checked before use.
func connTest(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprint(stderr, usage)
		return exitError
	}
	dsn := os.Getenv(args[0])
	if dsn == "" {
		fmt.Fprintf(stderr, "schemadiff: environment variable %s is not set\n", args[0])
		return exitError
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := printConnTest(ctx, dsn, stdout); err != nil {
		fmt.Fprintf(stderr, "schemadiff: %v\n", err)
		return exitError
	}
	return exitOK
}

func printConnTest(ctx context.Context, dsn string, w io.Writer) error {
	c, err := sqlserver.Open(ctx, dsn)
	if err != nil {
		return err
	}
	defer c.Close()

	s, err := c.Server(ctx)
	if err != nil {
		return err
	}
	dbs, err := c.Databases(ctx)
	if err != nil {
		return err
	}

	fmt.Fprintf(w, "Server:     SQL Server %s, %s\n", s.Version, s.Edition)
	fmt.Fprintf(w, "Login:      %s\n", s.Login)
	fmt.Fprintf(w, "Encryption: %s\n\n", s.Encryption)

	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "Database\tAccess\tView definition")
	for _, d := range dbs {
		fmt.Fprintf(tw, "%s\t%s\t%s\n", d.Name, yesNo(d.Access), yesNo(d.ViewDefinition))
	}
	return tw.Flush()
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}
