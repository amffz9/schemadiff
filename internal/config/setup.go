package config

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
)

// defaultPorts are the ports an example login shows.
var defaultPorts = map[string]string{"mysql": "3306", "sqlserver": "1433"}

// Names lists every connection the project config or the logins file names, sorted.
func Names(cfg Config, logins map[string]Login) []string {
	all := map[string]bool{}
	for name := range cfg.Connections {
		all[name] = true
	}
	for name := range logins {
		all[name] = true
	}
	return sortedKeys(all)
}

// SetupSteps tells a person how to add a login for a connection: the file, an entry to fill in,
// and how to check it.
func SetupSteps(name, engine, loginsPath string) string {
	return setupSteps(name, engine, loginsPath, runtime.GOOS)
}

func setupSteps(name, engine, loginsPath, goos string) string {
	steps := []string{
		fmt.Sprintf(`Put this in %s (create the folder %s if it is missing), with your own values:

       %s:
         engine: %s%s
         server: localhost:%s
         user: YOUR_USER
         password: "YOUR_PASSWORD"

     To use a settings file that already holds the user name and password, replace the
     user and password lines with credentials: (the usage guide shows how, under Logins).`,
			loginsPath, filepath.Dir(loginsPath), name, engine, otherEngine(engine), defaultPorts[engine]),
	}
	if goos != "windows" {
		steps = append(steps, "Make it readable only by you:  "+chmod(loginsPath))
	}
	steps = append(steps, "Check it:  schemadiff conntest "+name)

	var b strings.Builder
	b.WriteString("To finish setting up:\n")
	for i, step := range steps {
		fmt.Fprintf(&b, "\n  %d. %s\n", i+1, step)
	}
	return strings.TrimRight(b.String(), "\n")
}

// otherEngine is a comment naming the engine an example could use instead.
func otherEngine(engine string) string {
	if engine == "mysql" {
		return "          # or sqlserver"
	}
	return "      # or mysql"
}

// chmod is the command that makes the logins file private, quoted as the macOS path has a space.
func chmod(path string) string {
	return "chmod 600 '" + path + "'"
}

// noLogin says a connection has no login, which ones there are, and how to add it.
func noLogin(name, engine, loginsPath string, logins map[string]Login) error {
	have := loginsPath + " has no logins yet."
	if len(logins) > 0 {
		have = fmt.Sprintf("%s has logins for: %s.", loginsPath, strings.Join(sortedKeys(logins), ", "))
	}
	return fmt.Errorf("no login for connection %s. %s\n\n%s", name, have, SetupSteps(name, engine, loginsPath))
}

// noDSN says the environment variable a connection reads is not set, and what it should hold.
func noDSN(name, engine, variable string) error {
	example := "sqlserver://USER:PASSWORD@SERVER:1433" // notsecret: placeholders
	if engine == "mysql" {
		example = "USER:PASSWORD@tcp(SERVER:3306)/"
	}
	return fmt.Errorf("connection %s: environment variable %s is not set\n\n"+
		"%s tells schemadiff to read this connection from it. Set it to a connection string such as\n"+
		"  %s\nor remove dsn_env there to use your logins file", name, variable, FileName, example)
}
