package config

import (
	"strings"
	"testing"
)

func TestSetupSteps(t *testing.T) {
	unix := setupSteps("shop", "mysql", "/home/me/My Config/logins.yaml", "darwin")
	for _, want := range []string{"shop:", "engine: mysql ", "localhost:3306", "chmod 600 '/home/me/My Config/logins.yaml'", "3. Check it:  schemadiff conntest shop"} {
		if !strings.Contains(unix, want) {
			t.Errorf("want %q in:\n%s", want, unix)
		}
	}
	if windows := setupSteps("dev", "sqlserver", `C:\logins.yaml`, "windows"); strings.Contains(windows, "chmod") || !strings.Contains(windows, "2. Check it") {
		t.Errorf("on Windows:\n%s", windows)
	}
}

// The example entry must be one LoadLogins accepts once it is pasted in.
func TestSetupExampleLoads(t *testing.T) {
	steps := SetupSteps("dev", "sqlserver", "logins.yaml")
	_, entry, _ := strings.Cut(steps, "values:\n\n")
	entry, _, _ = strings.Cut(entry, "\n\n")
	var logins map[string]Login
	if err := decode([]byte(entry), &logins); err != nil {
		t.Fatalf("%v\n%s", err, entry)
	}
	if l := logins["dev"]; l.Engine != "sqlserver" || l.Server != "localhost:1433" || l.User == "" || l.Password == "" {
		t.Errorf("read %+v", l)
	}
}

func TestMissingLoginNamesTheOthers(t *testing.T) {
	_, err := Resolve(Config{}, map[string]Login{"shop": {}, "dev": {}}, "logins.yaml", "prod")
	if err == nil || !strings.Contains(err.Error(), "has logins for: dev, shop.") {
		t.Errorf("err = %v", err)
	}
}
