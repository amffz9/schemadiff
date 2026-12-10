// Package config reads a project's schemadiff.yaml and the user's logins.yaml.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sort"

	"go.yaml.in/yaml/v4"
)

// FileName is the project config's name, looked for in the current folder.
const FileName = "schemadiff.yaml"

// Config is a project's schemadiff.yaml. It names connections but holds no logins.
type Config struct {
	Connections map[string]Connection `yaml:"connections"`
	Scope       Scope                 `yaml:"scope"`
	Ignore      Ignore                `yaml:"ignore"`
}

// Connection is one named database server.
type Connection struct {
	Engine string `yaml:"engine"`
	// DSNEnv names an environment variable holding a whole connection string, used in place
	// of the user's logins file.
	DSNEnv string `yaml:"dsn_env"`
	// DatabaseNames maps a database's usual name to its name on this server.
	DatabaseNames map[string]string `yaml:"database_names"`
}

// Scope sets which databases and schemas count when comparing.
type Scope struct {
	Databases      []string `yaml:"databases"`
	ExcludeSchemas []string `yaml:"exclude_schemas"`
}

// Ignore lists what comparisons leave out.
type Ignore struct {
	Tables  []string       `yaml:"tables"`
	Columns []ColumnIgnore `yaml:"columns"`
}

// ColumnIgnore leaves out columns by name, only in the tables that match its patterns.
type ColumnIgnore struct {
	Tables []string `yaml:"tables"`
	Names  []string `yaml:"names"`
}

// Engines lists the engines schemadiff supports.
var Engines = []string{"mysql", "sqlserver"}

// Load reads a project config. A missing file gives an empty config.
func Load(path string) (Config, error) {
	var c Config
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if err := decode(data, &c); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	for _, name := range sortedKeys(c.Connections) {
		if e := c.Connections[name].Engine; e != "" && !supported(e) {
			return c, fmt.Errorf("%s: connection %s: unknown engine %q (supported: %v)", path, name, e, Engines)
		}
	}
	return c, nil
}

// decode reads YAML strictly: unknown keys and repeated keys are errors.
func decode(data []byte, v any) error {
	if len(data) == 0 {
		return nil
	}
	return yaml.Load(data, v, yaml.WithKnownFields())
}

func supported(engine string) bool {
	for _, e := range Engines {
		if e == engine {
			return true
		}
	}
	return false
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
