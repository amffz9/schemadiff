package diff

import (
	"fmt"
	"strings"
	"testing"

	"github.com/amffz9/schemadiff/internal/model"
)

func TestSameType(t *testing.T) {
	tests := []struct {
		a, b string
		want bool
	}{
		{"int", "int", true},
		{"string", "string(50)", true},
		{"string(50)", "string(50)", true},
		{"string(50)", "string(60)", false},
		{"string(max)", "string(50)", false},
		{"string(50)", "string(50) 8bit", false},
		{"decimal", "decimal(19,4)", true},
		{"sqlserver:numeric(10,2)", "decimal(10,2)", true},
		{"sqlserver:numeric(10,2)", "decimal(10,3)", false},
		{"datetime", "datetime(7)", true},
		{"int", "bigint", false},
		{"string(50) any", "string(50)", true},
		{"string(50) any", "string(50) 8bit", true},
		{"string(50) any", "string(60) 8bit", false},
		{"decimal(10)", "decimal(10,0)", true},
		{"decimal(10)", "decimal(10,2)", false},
		{"sqlserver:timestamp", "sqlserver:rowversion", true},
		{"sqlserver:sysname", "string(128)", true},
	}
	for _, tt := range tests {
		if got := sameType(tt.a, tt.b); got != tt.want {
			t.Errorf("sameType(%q, %q) = %v, want %v", tt.a, tt.b, got, tt.want)
		}
	}
}

func TestNormExpr(t *testing.T) {
	same := [][2]string{
		{"((0))", "0"},
		{"(getdate())", "now"},
		{"(sysdatetime())", "now"},
		{"(N'new')", "'new'"},
		{"([total]*(1.2))", "total * 1.2"},
		{"([status]<>N'paid')", "status <> 'paid'"},
		{"((1))", "true"},
		{"(GETDATE())", "getdate()"},
		{"CURRENT_TIMESTAMP(3)", "now"},
		{"now(6)", "now"},
	}
	for _, p := range same {
		if normExpr(p[0]) != normExpr(p[1]) {
			t.Errorf("%q and %q should match: %q vs %q", p[0], p[1], normExpr(p[0]), normExpr(p[1]))
		}
	}
	if normExpr("(N'Paid')") == normExpr("'paid'") {
		// Letter case is ignored, per the design, even inside strings.
	} else {
		t.Error("letter case should be ignored")
	}
	different := [][2]string{
		{"([flag] IN ('Y','N'))", "[flag] IN ('Y','')"},
		{"(N'N')", "''"},
		{"([code] LIKE '[ab]%')", "code LIKE 'ab%'"},
		{"'a b'", "'ab'"},
		{"'(1)'", "'1'"},
	}
	for _, p := range different {
		if normExpr(p[0]) == normExpr(p[1]) {
			t.Errorf("%q and %q should differ: both %q", p[0], p[1], normExpr(p[0]))
		}
	}
	for _, p := range [][2]string{{"(N'N')", "'N'"}, {"(N'it''s')", "'it''s'"}, {"`total` > 0", "[total]>(0)"}} {
		if normExpr(p[0]) != normExpr(p[1]) {
			t.Errorf("%q and %q should match: %q vs %q", p[0], p[1], normExpr(p[0]), normExpr(p[1]))
		}
	}
	if normExpr("((1))") == normExpr("((2))") {
		t.Error("different numbers matched")
	}
}

var live = model.Table{
	Schema: "dbo", Name: "Orders",
	Columns: []model.Column{
		{Name: "id", Type: "int", Identity: &model.Identity{Seed: "1", Increment: "1"}},
		{Name: "customer_id", Type: "int"},
		{Name: "status", Type: "string(20)", Default: "(N'new')", DefaultName: model.Name{Name: "DF_x", Generated: true}},
		{Name: "total", Type: "decimal(19,4)", Nullable: true},
		{Name: "created_on", Type: "datetime(7)", Nullable: true, Default: "(sysdatetime())"},
	},
	PrimaryKey:  &model.Key{Name: model.Name{Name: "PK__Orders__3213E83F", Generated: true}, Columns: []string{"id"}, Clustered: true},
	ForeignKeys: []model.ForeignKey{{Name: model.Name{Name: "FK__Orders__cust__1A2B", Generated: true}, Columns: []string{"customer_id"}, RefSchema: "dbo", RefTable: "Customers", RefColumns: []string{"id"}, OnDelete: "no action", OnUpdate: "no action"}},
	Indexes:     []model.Index{{Name: "IX_Orders_customer", Columns: []model.IndexColumn{{Name: "customer_id"}}}},
}

// The design's example schema, as the YAML reader gives it.
var written = model.Table{
	Schema: "dbo", Name: "Orders",
	Columns: []model.Column{
		{Name: "id", Type: "int", Identity: &model.Identity{Seed: "1", Increment: "1"}},
		{Name: "customer_id", Type: "int"},
		{Name: "status", Type: "string(20)", Default: "'new'"},
		{Name: "total", Type: "decimal", Nullable: true},
		{Name: "created_on", Type: "datetime", Nullable: true, Default: "now"},
	},
	PrimaryKey:  &model.Key{Name: model.Name{Generated: true}, Columns: []string{"id"}, Clustered: true},
	ForeignKeys: []model.ForeignKey{{Name: model.Name{Generated: true}, Columns: []string{"customer_id"}, RefSchema: "dbo", RefTable: "Customers", RefColumns: []string{"id"}, OnDelete: "no action", OnUpdate: "no action"}},
	Indexes:     []model.Index{{Name: "IX_Orders_customer", Columns: []model.IndexColumn{{Name: "customer_id"}}}},
}

func describe(r Result) string {
	var lines []string
	for _, d := range r.Differences {
		lines = append(lines, fmt.Sprintf("%s|%s|%s|%s|%v", d.Table, d.What, d.A, d.B, d.Note))
	}
	return strings.Join(lines, "\n")
}

func TestCompareMatchingSchema(t *testing.T) {
	other := model.Table{Schema: "dbo", Name: "Audit", Columns: []model.Column{{Name: "id", Type: "int"}}}
	r := Compare(model.Database{Tables: []model.Table{written}}, model.Database{Tables: []model.Table{live, other}},
		Options{DeclaredA: true})
	if len(r.Differences) != 0 {
		t.Errorf("want no differences, got:\n%s", describe(r))
	}
	if len(r.Skipped) != 1 || r.Skipped[0] != "dbo.Audit" {
		t.Errorf("skipped = %v, want [dbo.Audit]", r.Skipped)
	}
	// The same with the written schema second.
	r = Compare(model.Database{Tables: []model.Table{live, other}}, model.Database{Tables: []model.Table{written}},
		Options{DeclaredB: true})
	if len(r.Skipped) != 1 {
		t.Errorf("written schema second: skipped = %v, want [dbo.Audit]", r.Skipped)
	}
}

func TestCompareFindsDrift(t *testing.T) {
	drift := live
	drift.Columns = append([]model.Column(nil), live.Columns...)
	drift.Columns[3] = model.Column{Name: "total", Type: "decimal(18,2)", Nullable: false}
	drift.Columns[4] = model.Column{Name: "placed_on", Type: "datetime(7)", Nullable: true}
	drift.Indexes = []model.Index{{Name: "IX_Orders_cust", Columns: []model.IndexColumn{{Name: "customer_id"}}}}
	drift.PrimaryKey = &model.Key{Name: model.Name{Name: "PK_Orders"}, Columns: []string{"id"}}

	r := Compare(model.Database{Tables: []model.Table{written}}, model.Database{Tables: []model.Table{drift}}, Options{})
	got := describe(r)
	for _, want := range []string{
		"dbo.Orders|column total nullable|yes|no|false",
		"dbo.Orders|column created_on|datetime||false",
		"dbo.Orders|column placed_on||datetime(7)|false",
		"dbo.Orders|possible rename|column created_on|column placed_on|true",
		"dbo.Orders|primary key|(id) clustered||false",
		"dbo.Orders|primary key PK_Orders||(id)|false",
		"dbo.Orders|index name|IX_Orders_customer|IX_Orders_cust|false",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	// decimal matches decimal(18,2): a bare type matches any size.
	if strings.Contains(got, "column total type") {
		t.Errorf("bare decimal should match decimal(18,2):\n%s", got)
	}

	// With --ignore-names, the renamed index matches.
	r = Compare(model.Database{Tables: []model.Table{written}}, model.Database{Tables: []model.Table{drift}}, Options{IgnoreNames: true})
	if got := describe(r); strings.Contains(got, "index") {
		t.Errorf("ignore names: index should match:\n%s", got)
	}
}

func TestCompareTablesAndOrder(t *testing.T) {
	a := model.Table{Name: "T", Columns: []model.Column{{Name: "a", Type: "int"}, {Name: "b", Type: "int"}}}
	b := model.Table{Name: "T", Columns: []model.Column{{Name: "b", Type: "int"}, {Name: "a", Type: "int"}}}
	u := model.Table{Name: "U"}
	r := Compare(model.Database{Tables: []model.Table{a, u}}, model.Database{Tables: []model.Table{b}}, Options{})
	got := describe(r)
	if !strings.Contains(got, "T|column order|a, b|b, a|true") || !strings.Contains(got, "U|table|present||false") {
		t.Errorf("got:\n%s", got)
	}
	r = Compare(model.Database{Tables: []model.Table{a}}, model.Database{Tables: []model.Table{b}}, Options{StrictOrder: true})
	if got := describe(r); !strings.Contains(got, "T|column order|a, b|b, a|false") {
		t.Errorf("strict order: got:\n%s", got)
	}
}
