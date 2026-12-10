package schemafile

import (
	"strings"
	"testing"

	"github.com/amffz9/schemadiff/internal/model"
)

func TestPortableExpr(t *testing.T) {
	cols := map[string]bool{"total": true, "status": true, "qty": true}
	for e, want := range map[string]bool{
		"total >= 0":                         true,
		"status <> 'void' AND qty > 0":       true,
		"total * 1.2":                        true,
		"now":                                true,
		"'it''s'":                            true,
		"status IN ('new', 'paid')":          true,
		"getdate()":                          false,
		"N'new'":                             false,
		"[total] >= 0":                       false,
		"len(status) > 0":                    false,
		"other_column > 0":                   false,
		"CURRENT_TIMESTAMP":                  false,
		"status IS NOT NULL OR total = 0.50": true,
	} {
		if got := portableExpr(e, cols); got != want {
			t.Errorf("portableExpr(%q) = %v, want %v", e, got, want)
		}
	}
}

func TestPortability(t *testing.T) {
	tbl := model.Table{Name: "Orders",
		Columns: []model.Column{
			{Name: "id", Type: "int"},
			{Name: "total", Type: "sqlserver:money", Default: "0"},
			{Name: "placed", Type: "datetime", Default: "getdate()"},
		},
		Checks:  []model.Check{{Expression: "total >= 0"}},
		Indexes: []model.Index{{Name: "IX_placed", Columns: []model.IndexColumn{{Name: "placed"}}, Include: []string{"total"}, Filter: "total > 0"}},
	}
	if msgs := portability(tbl, []string{"sqlserver"}); len(msgs) != 0 {
		t.Errorf("one engine: want no warnings, got %v", msgs)
	}
	got := strings.Join(portability(tbl, []string{"sqlserver", "mysql"}), "\n")
	for _, want := range []string{
		"column total: type sqlserver:money has no equivalent on mysql",
		"column placed: default getdate() is written for one engine",
		"index IX_placed has a filter, which MySQL does not have",
		"index IX_placed has included columns, which MySQL does not have",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "check") || strings.Contains(got, "filter total > 0 is written") {
		t.Errorf("portable expressions were flagged:\n%s", got)
	}
}
