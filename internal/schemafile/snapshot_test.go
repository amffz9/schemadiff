package schemafile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/amffz9/schemadiff/internal/model"
	"go.yaml.in/yaml/v4"
)

func testSnapshot(tables ...model.Table) Snapshot {
	return Snapshot{
		Connection: "dev", Engine: "sqlserver", ServerVersion: "17.0.1000.1",
		Taken:     time.Date(2026, 12, 10, 18, 0, 0, 0, time.UTC),
		Databases: []model.Database{{Name: "Sales", Tables: tables}},
	}
}

func TestWriteSnapshot(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "snapshots", "dev")
	if err := WriteSnapshot(dir, testSnapshot(customers, orders, inventory)); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"Sales/dbo/Customers.yaml", "Sales/dbo/Inventory.yaml", "Sales/sales/Orders.yaml"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Error(err)
		}
	}
	manifest, err := os.ReadFile(filepath.Join(dir, ManifestName))
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "manifest.yaml", manifest)

	// A second snapshot replaces the first whole: a dropped table leaves no file.
	if err := WriteSnapshot(dir, testSnapshot(customers)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "Sales/sales/Orders.yaml")); !os.IsNotExist(err) {
		t.Errorf("Orders.yaml is still there after a snapshot without it: %v", err)
	}
	entries, _ := os.ReadDir(filepath.Dir(dir))
	if len(entries) != 1 {
		t.Errorf("leftover folders beside the snapshot: %v", entries)
	}
}

func TestWriteSnapshotRefusesOtherFolders(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := WriteSnapshot(dir, testSnapshot(customers))
	if err == nil || !strings.Contains(err.Error(), "does not hold a snapshot") {
		t.Fatalf("err = %v, want a refusal", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "notes.txt")); err != nil {
		t.Error("the folder's file was touched")
	}
}

func TestWriteSnapshotKeepsAddedFiles(t *testing.T) {
	for _, extra := range []string{"README.md", ".git/config", "Sales/notes.txt"} {
		dir := t.TempDir()
		if err := WriteSnapshot(dir, testSnapshot(customers)); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, filepath.FromSlash(extra))
		os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, []byte("keep me"), 0o644); err != nil {
			t.Fatal(err)
		}
		err := WriteSnapshot(dir, testSnapshot(customers))
		if err == nil || !strings.Contains(err.Error(), "would be deleted") {
			t.Errorf("%s: err = %v, want a refusal", extra, err)
		}
		if _, err := os.Stat(path); err != nil {
			t.Errorf("%s was deleted", extra)
		}
	}
}

func TestGoldenFilesParse(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.yaml")
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var v any
		if err := yaml.Load(data, &v); err != nil {
			t.Errorf("%s does not parse: %v", f, err)
		}
	}
}

func TestFileName(t *testing.T) {
	tests := map[string]string{
		"Orders":      "Orders",
		"Order Items": "Order Items",
		"a/b":         "a%2Fb",
		"x:y?":        "x%3Ay%3F",
		"50%":         "50%25",
		".hidden":     "%2Ehidden",
		"":            "%00",
	}
	for in, want := range tests {
		if got := fileName(in); got != want {
			t.Errorf("fileName(%q) = %q, want %q", in, got, want)
		}
	}
}
