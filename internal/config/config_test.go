package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func write(t *testing.T, name, content string, perm os.FileMode) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), perm); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoad(t *testing.T) {
	path := write(t, FileName, `
connections:
  dev:
    engine: sqlserver
  ci:
    engine: sqlserver
    dsn_env: SCHEMADIFF_CI
  prod:
    engine: sqlserver
    database_names: {Sales: Sales_Prod}
scope:
  databases: [Sales, Inventory]
  exclude_schemas: [archive]
ignore:
  tables: ["sysdiagrams", "tmp_*", "*_backup"]
  columns:
    - tables: ["audit.*"]
      names: [row_version, changed_by]
`, 0o644)
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Connections["prod"].DatabaseNames["Sales"]; got != "Sales_Prod" {
		t.Errorf("prod database name for Sales = %q", got)
	}
	if got := cfg.Ignore.Columns[0].Names; len(got) != 2 {
		t.Errorf("ignored columns = %v", got)
	}
}

func TestLoadErrors(t *testing.T) {
	tests := map[string]string{
		"unknown key":    "connections:\n  dev:\n    engin: sqlserver\n",
		"repeated key":   "connections:\n  dev:\n    engine: sqlserver\n  dev:\n    engine: sqlserver\n",
		"unknown engine": "connections:\n  dev:\n    engine: oracle\n",
	}
	for name, content := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := Load(write(t, FileName, content, 0o644)); err == nil {
				t.Error("Load succeeded, want an error")
			}
		})
	}
}

func TestLoadMissing(t *testing.T) {
	cfg, err := Load(filepath.Join(t.TempDir(), FileName))
	if err != nil || len(cfg.Connections) != 0 {
		t.Errorf("Load of a missing file = %+v, %v; want an empty config", cfg, err)
	}
}

const loginsFile = `
dev:
  server: localhost:1435
  user: reader
  password: "s3cret"
  trust_server_certificate: true
`

func TestLoadLogins(t *testing.T) {
	logins, err := LoadLogins(write(t, "logins.yaml", loginsFile, 0o600))
	if err != nil {
		t.Fatal(err)
	}
	if l := logins["dev"]; l.Server != "localhost:1435" || l.User != "reader" || !l.TrustServerCertificate {
		t.Errorf("dev login = %+v", l)
	}
}

func TestLoadLoginsRefusesReadableFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("file modes do not apply on Windows")
	}
	_, err := LoadLogins(write(t, "logins.yaml", loginsFile, 0o644))
	if err == nil || !strings.Contains(err.Error(), "chmod 600") {
		t.Errorf("LoadLogins of a readable file: err = %v, want a chmod hint", err)
	}
}

func TestLoadLoginsErrors(t *testing.T) {
	tests := map[string]string{
		"no server":   "dev:\n  user: reader\n",
		"bad encrypt": "dev:\n  server: localhost\n  encrypt: maybe\n",
		"unknown key": "dev:\n  server: localhost\n  pasword: x\n",
	}
	for name, content := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := LoadLogins(write(t, "logins.yaml", content, 0o600))
			if err == nil {
				t.Fatal("LoadLogins succeeded, want an error")
			}
			if strings.Contains(err.Error(), "s3cret") {
				t.Errorf("error shows the password: %v", err)
			}
		})
	}
}

func TestResolve(t *testing.T) {
	cfg := Config{Connections: map[string]Connection{"ci": {Engine: "sqlserver", DSNEnv: "SCHEMADIFF_TEST_CI_DSN"}}}
	logins := map[string]Login{"dev": {Server: "localhost"}, "shop": {Engine: "mysql", Server: "localhost"}}
	if tg, err := Resolve(cfg, logins, "logins.yaml", "shop"); err != nil || tg.Engine != "mysql" {
		t.Errorf("shop: %+v, %v", tg, err)
	}

	if tg, err := Resolve(cfg, logins, "logins.yaml", "dev"); err != nil || tg.Login.Server != "localhost" || tg.Engine != "sqlserver" {
		t.Errorf("dev: %+v, %v", tg, err)
	}
	if _, err := Resolve(cfg, logins, "logins.yaml", "prod"); err == nil || !strings.Contains(err.Error(), "logins.yaml") {
		t.Errorf("prod with no login: err = %v, want one naming the logins file", err)
	}
	if _, err := Resolve(cfg, logins, "logins.yaml", "ci"); err == nil {
		t.Error("ci with its variable unset: want an error")
	}
	t.Setenv("SCHEMADIFF_TEST_CI_DSN", "sqlserver://ci-host")
	if tg, err := Resolve(cfg, logins, "logins.yaml", "ci"); err != nil || tg.DSN != "sqlserver://ci-host" {
		t.Errorf("ci: %+v, %v", tg, err)
	}
}
