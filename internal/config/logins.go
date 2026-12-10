package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
)

// Login is how one user signs in to one connection. It lives only in the user's logins file.
type Login struct {
	// Engine is used when the project config does not name the connection's engine; the
	// default is sqlserver.
	Engine   string `yaml:"engine"`
	Server   string `yaml:"server"`
	User     string `yaml:"user"`
	Password string `yaml:"password"`
	// Encrypt is "true" (the default), "false" or "strict".
	Encrypt                string `yaml:"encrypt"`
	TrustServerCertificate bool   `yaml:"trust_server_certificate"`
	// Credentials, when set, take the user name and password from another file in place of
	// User and Password.
	Credentials *Credentials `yaml:"credentials"`
}

// LoginsPath returns where the user's logins file lives: logins.yaml in the schemadiff folder of
// the user's config folder.
func LoginsPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("finding the logins file: %w", err)
	}
	return filepath.Join(dir, "schemadiff", "logins.yaml"), nil
}

// LoadLogins reads a logins file. A missing file gives no logins. On Linux and macOS the file
// is refused when anyone but its owner can read it.
func LoadLogins(path string) (map[string]Login, error) {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("%s can be read by other users; run: chmod 600 %s", path, path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var logins map[string]Login
	if err := decode(data, &logins); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	for _, name := range sortedKeys(logins) {
		l := logins[name]
		if l.Server == "" {
			return nil, fmt.Errorf("%s: login %s has no server", path, name)
		}
		if l.Engine != "" && !supported(l.Engine) {
			return nil, fmt.Errorf("%s: login %s: unknown engine %q (supported: %v)", path, name, l.Engine, Engines)
		}
		switch l.Encrypt {
		case "", "true", "false", "strict":
		default:
			return nil, fmt.Errorf("%s: login %s: encrypt must be true, false or strict, not %q", path, name, l.Encrypt)
		}
		if l.Credentials != nil {
			if l.User != "" || l.Password != "" {
				return nil, fmt.Errorf("%s: login %s: give user and password or credentials, not both", path, name)
			}
			if err := l.Credentials.check(); err != nil {
				return nil, fmt.Errorf("%s: login %s: %w", path, name, err)
			}
		}
	}
	return logins, nil
}

// Target is everything needed to connect to one named connection.
type Target struct {
	Name   string
	Engine string
	// DSN is set when the connection string came from an environment variable.
	DSN string
	// Login is set otherwise.
	Login Login
}

// Resolve finds how to connect to a named connection: the environment variable the project
// config names, or else the user's login for that name. The engine is the project config's, else
// the login's, else SQL Server.
func Resolve(cfg Config, logins map[string]Login, loginsPath, name string) (Target, error) {
	t := Target{Name: name, Engine: "sqlserver"}
	conn, inConfig := cfg.Connections[name]
	if inConfig && conn.Engine != "" {
		t.Engine = conn.Engine
	}
	if inConfig && conn.DSNEnv != "" {
		t.DSN = os.Getenv(conn.DSNEnv)
		if t.DSN == "" {
			return t, fmt.Errorf("connection %s: environment variable %s is not set", name, conn.DSNEnv)
		}
		return t, nil
	}
	login, ok := logins[name]
	if !ok {
		return t, fmt.Errorf("no login for connection %s: add one to %s", name, loginsPath)
	}
	if c := login.Credentials; c != nil {
		// Read now, not with the logins file, so one login's missing file does not stop the rest.
		user, password, err := c.load(filepath.Dir(loginsPath))
		if err != nil {
			return t, fmt.Errorf("login %s: %w", name, err)
		}
		login.User, login.Password = user, password
	}
	t.Login = login
	if !(inConfig && conn.Engine != "") && login.Engine != "" {
		t.Engine = login.Engine
	}
	return t, nil
}
