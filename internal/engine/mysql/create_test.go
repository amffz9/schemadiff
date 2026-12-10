package mysql

import "testing"

func TestDefaultSQL(t *testing.T) {
	tests := []struct{ expr, typ, want string }{
		{"now", "datetime(3)", "CURRENT_TIMESTAMP(3)"},
		{"getdate()", "datetime", "CURRENT_TIMESTAMP"},
		{"sysdatetime()", "datetime(6)", "CURRENT_TIMESTAMP(6)"},
		{"'new'", "varchar(20)", "'new'"},
		{"0", "int", "0"},
		{"true", "tinyint(1)", "1"},
		{"uuid()", "char(36)", "(uuid())"},
	}
	for _, tt := range tests {
		if got := defaultSQL(tt.expr, tt.typ); got != tt.want {
			t.Errorf("defaultSQL(%q, %q) = %q, want %q", tt.expr, tt.typ, got, tt.want)
		}
	}
}
