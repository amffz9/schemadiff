package main

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/amffz9/schemadiff/internal/config"
)

// TestMissingSetup runs commands as on a machine where nothing is set up.
func TestMissingSetup(t *testing.T) {
	home := t.TempDir()
	for _, v := range []string{"HOME", "XDG_CONFIG_HOME", "AppData"} {
		t.Setenv(v, home)
	}
	t.Chdir(t.TempDir())
	if err := os.Mkdir("empty", 0o755); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ args, want string }{
		{"", "No connections are set up yet"},
		{"conntest", "No connections are set up yet"},
		{"conntest dev", "has no logins yet"},
		{"snapshot dev --out snap", "To finish setting up"},
		{"diff schema/ dev", "there is no folder schema/"},
		{"sql empty", "has no _schema.yaml"},
	} {
		var stdout, stderr bytes.Buffer
		if code := run(strings.Fields(c.args), &stdout, &stderr); code != exitError || !strings.Contains(stderr.String(), c.want) {
			t.Errorf("schemadiff %s: exit %d, want %q in:\n%s", c.args, code, c.want, stderr.String())
		}
	}
}

func TestCertificateHint(t *testing.T) {
	bad := errors.New("tls: failed to verify certificate: x509: unknown authority")
	if got := certificateHint(bad, config.Target{Name: "dev"}); !errors.Is(got, bad) || !strings.Contains(got.Error(), "trust_server_certificate: true") {
		t.Errorf("got %v", got)
	}
	if other := errors.New("connection refused"); certificateHint(other, config.Target{Name: "dev"}) != other {
		t.Error("another error gained the hint")
	}
}
