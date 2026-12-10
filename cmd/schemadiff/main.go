// Command schemadiff compares database structure between live databases, snapshots and a
// written YAML schema.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/amffz9/schemadiff/internal/config"
	"github.com/amffz9/schemadiff/internal/engine"
	"github.com/amffz9/schemadiff/internal/engine/mysql"
	"github.com/amffz9/schemadiff/internal/engine/sqlserver"
	"github.com/amffz9/schemadiff/internal/schemafile"
)

// version is set by scripts/build.
var version = "dev"

// Exit codes, the same for every command.
const (
	exitOK    = 0
	exitError = 2
)

const usage = `Usage:
  schemadiff snapshot CONNECTION --out DIR [--db NAME]...
                                    write the structure of a connection's databases as YAML
  schemadiff diff SOURCE SOURCE     list what differs; a source is a connection or a folder
                                    [--db NAME]... [--schema NAME]... [--table PATTERN]...
                                    [--ignore-names] [--strict-order] [--extras] [--format text|json]
  schemadiff sql SOURCE [TARGET]    print SQL that brings TARGET in line, or CREATEs everything
                                    [--db NAME]... [--schema NAME]... [--table PATTERN]...
                                    [--engine sqlserver|mysql]
  schemadiff check FOLDER [--strict] [--format text|json]
                                    list problems in a schema or snapshot folder's files
  schemadiff conntest CONNECTION    connect and list the databases the login can see; without a
                                    connection, list them or say how to set one up
  schemadiff version                print the version

Exit codes: 0 nothing differs, 1 differences or problems found, 2 an error.
A connection is a name from schemadiff.yaml in the current folder or from your logins file.
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintf(stderr, "%s\n", usage)
		connections(stderr)
		return exitError
	}
	switch args[0] {
	case "snapshot":
		return snapshot(args[1:], stdout, stderr)
	case "diff":
		return diffCmd(args[1:], stdout, stderr)
	case "check":
		return check(args[1:], stdout, stderr)
	case "sql":
		return sqlCmd(args[1:], stdout, stderr)
	case "conntest":
		return connTest(args[1:], stdout, stderr)
	case "version", "--version":
		fmt.Fprintln(stdout, "schemadiff", version)
		return exitOK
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
	if len(args) == 0 {
		return connections(stderr)
	}
	if len(args) != 1 {
		fmt.Fprint(stderr, usage)
		return exitError
	}
	_, target, err := loadTarget(args[0])
	if err != nil {
		fmt.Fprintf(stderr, "schemadiff: %v\n", err)
		return exitError
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := printConnTest(ctx, target, stdout); err != nil {
		fmt.Fprintf(stderr, "schemadiff: %v\n", err)
		return exitError
	}
	return exitOK
}

// connections lists the connections there are to use or, when there are none, says how to set up
// the first. It returns exitError, as it runs where a command was not given a connection.
func connections(w io.Writer) int {
	cfg, logins, loginsPath, err := loadSetup()
	if err != nil {
		fmt.Fprintf(w, "schemadiff: %v\n", err)
		return exitError
	}
	if names := config.Names(cfg, logins); len(names) > 0 {
		fmt.Fprintf(w, "Connections: %s\nCheck one with: schemadiff conntest NAME\n", strings.Join(names, ", "))
		return exitError
	}
	fmt.Fprintf(w, "No connections are set up yet; only folders can be read. %s\n", config.SetupSteps("dev", "sqlserver", loginsPath))
	return exitError
}

// loadSetup reads the project config and the user's logins, and says where the logins live.
func loadSetup() (config.Config, map[string]config.Login, string, error) {
	cfg, err := config.Load(config.FileName)
	if err != nil {
		return cfg, nil, "", err
	}
	loginsPath, err := config.LoginsPath()
	if err != nil {
		return cfg, nil, "", err
	}
	logins, err := config.LoadLogins(loginsPath)
	return cfg, logins, loginsPath, err
}

// notFolder explains a source that is meant as a folder but is not a schema folder, or returns
// nil when the name could be a connection.
func notFolder(name string) error {
	info, err := os.Stat(name)
	switch {
	case err == nil && info.IsDir():
		return fmt.Errorf("%s is a folder but has no %s, so it is not a schema or snapshot folder", name, schemafile.ManifestName)
	case strings.ContainsAny(name, `/\`):
		return fmt.Errorf("there is no folder %s; snapshot makes one, or check the folder you are in", name)
	}
	return nil
}

// loadTarget reads the project config and the user's logins, and finds the named connection.
func loadTarget(name string) (config.Config, config.Target, error) {
	cfg, logins, loginsPath, err := loadSetup()
	if err != nil {
		return cfg, config.Target{}, err
	}
	if !slices.Contains(config.Names(cfg, logins), name) {
		if err := notFolder(name); err != nil {
			return cfg, config.Target{}, err
		}
	}
	t, err := config.Resolve(cfg, logins, loginsPath, name)
	return cfg, t, err
}

// dsn is the connection string for a target.
func dsn(t config.Target) string {
	if t.DSN != "" {
		return t.DSN
	}
	l := t.Login
	if t.Engine == "mysql" {
		return mysql.ConnectionString(l.Server, l.User, l.Password, l.Encrypt, l.TrustServerCertificate)
	}
	return sqlserver.ConnectionString(l.Server, l.User, l.Password, l.Encrypt, l.TrustServerCertificate)
}

// openConn connects to a target with its engine's package.
func openConn(ctx context.Context, t config.Target) (engine.Conn, error) {
	if t.Engine == "mysql" {
		c, err := mysql.Open(ctx, dsn(t))
		if err != nil {
			return nil, certificateHint(err, t)
		}
		return c, nil
	}
	c, err := sqlserver.Open(ctx, dsn(t))
	if err != nil {
		return nil, certificateHint(err, t)
	}
	return c, nil
}

// certificateHint adds what to do when a connection failed because the server's certificate could
// not be checked, as with the self-signed one a dev server makes for itself.
func certificateHint(err error, t config.Target) error {
	if t.DSN != "" || !strings.Contains(err.Error(), "failed to verify certificate") {
		return err
	}
	return fmt.Errorf("%w\n\nIf this server uses a self-signed certificate and you trust the network to it, add this to\n"+
		"login %s in your logins file:\n\n    trust_server_certificate: true", err, t.Name)
}

// productNames are the engines' names as people know them.
var productNames = map[string]string{"mysql": "MySQL", "sqlserver": "SQL Server"}

func printConnTest(ctx context.Context, target config.Target, w io.Writer) error {
	c, err := openConn(ctx, target)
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

	fmt.Fprintf(w, "Server:     %s %s, %s\n", productNames[target.Engine], s.Version, s.Edition)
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

// count writes a number with a noun, singular for one: 1 table, 2 tables.
func count(n int, noun string) string {
	return fmt.Sprintf("%d %s", n, pick(n, noun, noun+"s"))
}

// pick chooses the singular word for one and the plural for any other number.
func pick(n int, one, other string) string {
	if n == 1 {
		return one
	}
	return other
}
