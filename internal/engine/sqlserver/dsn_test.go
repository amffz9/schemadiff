package sqlserver

import (
	"testing"

	"github.com/microsoft/go-mssqldb/msdsn"
)

func TestConnectionString(t *testing.T) {
	tests := []struct {
		server, user, password, encrypt string
		trust                           bool
		host                            string
		port                            uint64
		instance                        string
		encryption                      msdsn.Encryption
	}{
		{"db.example.com", "reader", "p@ss:w/rd?#%&;=", "", false, "db.example.com", 0, "", msdsn.EncryptionRequired},
		{"db.example.com:1435", "reader", "x", "false", false, "db.example.com", 1435, "", msdsn.EncryptionOff},
		{"db.example.com,1436", "reader", "x", "strict", false, "db.example.com", 1436, "", msdsn.EncryptionStrict},
		{`db.example.com\SALES`, "reader", "x", "true", true, "db.example.com", 0, "SALES", msdsn.EncryptionRequired},
	}
	for _, tt := range tests {
		t.Run(tt.server, func(t *testing.T) {
			dsn := ConnectionString(tt.server, tt.user, tt.password, tt.encrypt, tt.trust)
			cfg, err := msdsn.Parse(dsn)
			if err != nil {
				t.Fatalf("the driver cannot parse the connection string: %v", err)
			}
			if cfg.Host != tt.host || cfg.Port != tt.port || cfg.Instance != tt.instance {
				t.Errorf("host %q port %d instance %q, want %q %d %q", cfg.Host, cfg.Port, cfg.Instance, tt.host, tt.port, tt.instance)
			}
			if cfg.User != tt.user || cfg.Password != tt.password {
				t.Errorf("user or password changed on the way: got %q", cfg.User)
			}
			if cfg.Encryption != tt.encryption {
				t.Errorf("encryption %d, want %d", cfg.Encryption, tt.encryption)
			}
			if tt.trust != (cfg.TLSConfig != nil && cfg.TLSConfig.InsecureSkipVerify) {
				t.Errorf("trust server certificate: want %v", tt.trust)
			}
		})
	}
}
