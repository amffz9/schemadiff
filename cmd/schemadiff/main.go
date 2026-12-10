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

	"github.com/amffz9/schemadiff/internal/config"
	"github.com/amffz9/schemadiff/internal/engine/sqlserver"
)

// Exit codes, the same for every command.
const (
	exitOK    = 0
	exitError = 2
)

const usage = `Usage:
  schemadiff conntest CONNECTION    connect and list the databases the login can see

A connection is a name from schemadiff.yaml in the current folder or from your logins file.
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

// connTest connects to a named connection, then prints the server, the login and each
// database's access, so a login can be checked before use.
func connTest(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprint(stderr, usage)
		return exitError
	}
	dsn, err := connectionString(args[0])
	if err != nil {
		fmt.Fprintf(stderr, "schemadiff: %v\n", err)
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

// connectionString finds the named connection in the project config and the user's logins.
func connectionString(name string) (string, error) {
	cfg, err := config.Load(config.FileName)
	if err != nil {
		return "", err
	}
	loginsPath, err := config.LoginsPath()
	if err != nil {
		return "", err
	}
	logins, err := config.LoadLogins(loginsPath)
	if err != nil {
		return "", err
	}
	t, err := config.Resolve(cfg, logins, loginsPath, name)
	if err != nil {
		return "", err
	}
	if t.DSN != "" {
		return t.DSN, nil
	}
	l := t.Login
	return sqlserver.ConnectionString(l.Server, l.User, l.Password, l.Encrypt, l.TrustServerCertificate), nil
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
