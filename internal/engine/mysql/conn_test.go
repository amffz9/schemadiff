package mysql

import (
	"testing"

	driver "github.com/go-sql-driver/mysql"
)

func TestConnectionString(t *testing.T) {
	tests := []struct {
		server, encrypt string
		trust           bool
		addr, tls       string
	}{
		{"db.example", "", false, "db.example:3306", "true"},
		{"db.example:3310", "true", true, "db.example:3310", "skip-verify"},
		{"localhost", "false", false, "localhost:3306", ""},
	}
	for _, tt := range tests {
		s := ConnectionString(tt.server, "app", "p@ss:w/rd", tt.encrypt, tt.trust)
		cfg, err := driver.ParseDSN(s)
		if err != nil {
			t.Fatalf("%s: %v", tt.server, err)
		}
		if cfg.Addr != tt.addr || cfg.TLSConfig != tt.tls || cfg.User != "app" || cfg.Passwd != "p@ss:w/rd" {
			t.Errorf("%s: addr %q tls %q user %q; want %q %q", tt.server, cfg.Addr, cfg.TLSConfig, cfg.User, tt.addr, tt.tls)
		}
	}
}
