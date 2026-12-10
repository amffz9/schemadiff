package schemafile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amffz9/schemadiff/internal/model"
)

func makeFolder(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestReadFolderReadsASnapshot(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "snap")
	if err := WriteSnapshot(dir, testSnapshot(customers, orders, inventory)); err != nil {
		t.Fatal(err)
	}
	f, problems, err := ReadFolder(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range problems {
		t.Errorf("unexpected problem: %s", p)
	}
	if f.Manifest.Snapshot == nil || f.Manifest.Snapshot.Connection != "dev" {
		t.Errorf("manifest: %+v", f.Manifest)
	}
	if len(f.Databases) != 1 || len(f.Databases[0].Tables) != 3 {
		t.Fatalf("databases: %+v", f.Databases)
	}
	if got := f.Databases[0].Tables[2]; got.Schema != "sales" || got.Name != "Orders" {
		t.Errorf("third table is %s.%s, want sales.Orders", got.Schema, got.Name)
	}
}

func TestReadFolderProblems(t *testing.T) {
	dir := makeFolder(t, map[string]string{
		ManifestName:               "format: 1\nengines: [sqlserver]\ntypes:\n  email: string(255)\n  flag: bool not null default 0\n",
		"Sales/dbo/Customers.yaml": "table: Customers\ncolumns:\n  id: int pk\n  email: email not null\n  active: flag\n",
		"Sales/dbo/Orders.yaml": "table: Orders\ncolumns:\n  id: int pk\n  customer_id: int -> Customers.number\n" +
			"  total: mony\nindexes:\n  - IX_Orders: placed\n",
		"Sales/dbo/Old.yaml":   "table: Renamed\ncolumns:\n  id: int\n",
		"Sales/dbo/Zcopy.yaml": "table: Customers\ncolumns:\n  id: int\n",
		"Sales/dbo/Bad.yaml":   "table: Bad\ncolumns:\n  id: int primary\n",
		"stray.yaml":           "table: Stray\n",
		"Sales/dbo/Short.yml":  "table: Short\n",
		"Sales/dbo/Moved.yaml": "table: Moved\ncolumns:\n  id: int\n  a: {type: int, was: id}\n" +
			"  b: {type: int, was: old}\n  c: {type: int, was: old}\n",
	})
	f, problems, err := ReadFolder(dir)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, p := range problems {
		lines = append(lines, p.String())
	}
	all := strings.Join(lines, "\n")
	for _, want := range []string{
		`Sales/dbo/Orders.yaml: error: column total: unknown type "mony"`,
		"Sales/dbo/Moved.yaml: error: column a: was: id names a column the table still has",
		"Sales/dbo/Moved.yaml: error: columns b and c both say was: old",
		"Sales/dbo/Short.yml: warning: table files end in .yaml, so it is not read",
		"Sales/dbo/Orders.yaml: error: index IX_Orders names column placed",
		"Sales/dbo/Orders.yaml: error: a foreign key references Customers.number",
		"Sales/dbo/Old.yaml: warning: the file is named Old but holds table Renamed",
		"Sales/dbo/Zcopy.yaml: error: table Customers is also defined in Sales/dbo/Customers.yaml",
		`Sales/dbo/Bad.yaml: error: line 3: column id: unknown word "primary"`,
		"stray.yaml: warning: not at <database>/<schema>/<table>.yaml",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("missing problem %q in:\n%s", want, all)
		}
	}
	// The project types expand: email is a string, and flag brings its words.
	var customers model.Table
	for _, tbl := range f.Databases[0].Tables {
		if tbl.Name == "Customers" {
			customers = tbl
		}
	}
	if c := customers.Columns[1]; c.Type != "string(255)" || c.Nullable {
		t.Errorf("email column: %+v", c)
	}
	if c := customers.Columns[2]; c.Type != "bool" || c.Nullable || c.Default != "0" {
		t.Errorf("active column: %+v", c)
	}
}

func TestCheckType(t *testing.T) {
	good := []string{"int", "string", "string(50)", "string(max)", "decimal", "decimal(18)", "decimal(19,4)",
		"time(7)", "datetime", "binary(16)", "uuid", "sqlserver:money", "sqlserver:vector(3)", "mysql:tinytext",
		"mysql:int unsigned", "mysql:decimal(10,2) unsigned zerofill", "mysql:enum('new','paid')"}
	bad := []string{"strng(20)", "string(-1)", "decimal(a,b)", "time(10)", "oracle:number", "sqlserver:", "SQLSERVER:money"}
	for _, ty := range good {
		if err := checkType(ty, nil); err != nil {
			t.Errorf("checkType(%q) = %v, want nil", ty, err)
		}
	}
	for _, ty := range bad {
		if checkType(ty, nil) == nil {
			t.Errorf("checkType(%q) = nil, want an error", ty)
		}
	}
}
