package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const secret = "s3cret-value"

func TestCredentialFormats(t *testing.T) {
	tests := []struct {
		name, file, content string
		c                   Credentials
	}{
		{"ini", "app.ini", `
; dev settings
[other]
username = wrong
[sales]
dsn      = "server=db;database=Sales"
username = reader
password = "` + secret + `" ; quoted
`, Credentials{Section: "sales", User: "username", Password: "password"}},
		{"ini top", "app.ini", "username = reader\npassword = " + secret + " ; a comment\n[x]\npassword = no\n",
			Credentials{User: "username", Password: "password"}},
		{"toml", "app.toml", `
[database.sales]
user = "reader"
password = '` + secret + `'
port = 1433
`, Credentials{Section: "database.sales", User: "user", Password: "password"}},
		{"json", "app.json", `{"db": {"sales": {"login": "reader", "pass": "` + secret + `"}}}`,
			Credentials{Section: "db.sales", User: "login", Password: "pass"}},
		{"yaml", "app.yml", "sales:\n  user: reader\n  password: " + secret + "\n",
			Credentials{Section: "sales", User: "user", Password: "password"}},
		{"env", ".env.dev", "# dev\nexport DB_USER=reader\nDB_PASS='" + secret + "'\n",
			Credentials{User: "DB_USER", Password: "DB_PASS"}},
		{"pattern", "app.conf", "connect reader/" + secret + "@db\n",
			Credentials{Format: "pattern", User: `connect (\w+)/`, Password: `/([^@\s]+)@`}},
		{"format given", "settings", "[sales]\nusername=reader\npassword=" + secret + "\n",
			Credentials{Format: "ini", Section: "sales", User: "username", Password: "password"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, tt.file), []byte(tt.content), 0o644); err != nil {
				t.Fatal(err)
			}
			c := tt.c
			c.File = tt.file // relative to the logins file's folder
			user, password, err := c.load(dir)
			if err != nil {
				t.Fatal(err)
			}
			if user != "reader" || password != secret {
				t.Errorf("got %q, %q", user, password)
			}
		})
	}
}

func TestCredentialErrors(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("app.ini", "[sales]\nusername = reader\npassword = "+secret+"\n")
	write("bad.json", `{"password": "`+secret+`"`)
	write("app.conf", "password="+secret+"\n")
	tests := map[string]struct {
		c    Credentials
		want string
	}{
		"no section":      {Credentials{File: "app.ini", Section: "hr", User: "username", Password: "password"}, "no section [hr]"},
		"no key":          {Credentials{File: "app.ini", Section: "sales", User: "user", Password: "password"}, "no key user in sales"},
		"bad json":        {Credentials{File: "bad.json", User: "user", Password: "password"}, "not valid json"},
		"unknown format":  {Credentials{File: "app.conf", User: "u", Password: "p"}, "cannot tell the format"},
		"no match":        {Credentials{File: "app.conf", Format: "pattern", User: `user=(\S+)`, Password: `password=(\S+)`}, "matches nothing"}, // notsecret: patterns, not passwords
		"two groups":      {Credentials{File: "app.conf", Format: "pattern", User: `(u)(s)`, Password: `password=(\S+)`}, "exactly one group"},   // notsecret: patterns, not passwords
		"missing file":    {Credentials{File: "gone.ini", User: "u", Password: "p"}, "reading credentials"},
		"env section":     {Credentials{File: ".env", Section: "x", User: "u", Password: "p"}, "no sections"},
		"no password key": {Credentials{File: "app.ini", User: "u"}, "both user and password"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			_, _, err := tt.c.load(dir)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want one with %q", err, tt.want)
			}
			if strings.Contains(err.Error(), secret) {
				t.Errorf("error shows the password: %v", err)
			}
		})
	}
}

func TestLoginWithCredentials(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "app.ini"), []byte("[sales]\nusername = reader\npassword = "+secret+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	logins := filepath.Join(dir, "logins.yaml")
	content := "dev:\n  server: localhost\n  credentials:\n    file: app.ini\n    section: sales\n    user: username\n    password: password\n" +
		"broken:\n  server: localhost\n  credentials:\n    file: gone.ini\n    user: username\n    password: password\n"
	if err := os.WriteFile(logins, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadLogins(logins)
	if err != nil {
		t.Fatal(err)
	}
	tg, err := Resolve(Config{}, loaded, logins, "dev")
	if err != nil || tg.Login.User != "reader" || tg.Login.Password != secret {
		t.Errorf("dev: user %q, err %v", tg.Login.User, err)
	}
	// One login's missing file stops only that login.
	if _, err := Resolve(Config{}, loaded, logins, "broken"); err == nil || !strings.Contains(err.Error(), "login broken") {
		t.Errorf("broken: err = %v", err)
	}

	both := "dev:\n  server: localhost\n  user: reader\n  credentials:\n    file: app.ini\n    user: username\n    password: password\n"
	if err := os.WriteFile(logins, []byte(both), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadLogins(logins); err == nil || !strings.Contains(err.Error(), "not both") {
		t.Errorf("user and credentials together: err = %v", err)
	}
}
