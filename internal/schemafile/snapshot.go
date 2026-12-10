package schemafile

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/amffz9/schemadiff/internal/model"
	"go.yaml.in/yaml/v4"
)

// ManifestName is the manifest's file name at the root of a schema folder.
const ManifestName = "_schema.yaml"

// FormatVersion is the version of the format that this package writes.
const FormatVersion = 1

// Snapshot is the structure of some databases on one server, as read at one time.
type Snapshot struct {
	Connection    string
	Engine        string
	ServerVersion string
	Taken         time.Time
	Databases     []model.Database
}

// WriteSnapshot writes a snapshot to dir: a manifest, then one file per table at
// <database>/<schema>/<table>.yaml. dir must not exist, be empty, or hold an earlier snapshot,
// which is replaced whole, so tables dropped since then leave no file behind.
func WriteSnapshot(dir string, s Snapshot) error {
	if err := checkReplaceable(dir); err != nil {
		return err
	}
	parent, base := filepath.Dir(dir), filepath.Base(dir)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(parent, base+".new-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp) // left only if something failed

	if err := writeFiles(tmp, s); err != nil {
		return err
	}

	if _, err := os.Stat(dir); err == nil {
		old, err := os.MkdirTemp(parent, base+".old-")
		if err != nil {
			return err
		}
		if err := os.Remove(old); err != nil {
			return err
		}
		if err := os.Rename(dir, old); err != nil {
			return err
		}
		defer os.RemoveAll(old)
	}
	return os.Rename(tmp, dir)
}

// checkReplaceable refuses a folder that holds anything but an earlier snapshot.
func checkReplaceable(dir string) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) || (err == nil && len(entries) == 0) {
		return nil
	}
	if err != nil {
		return err
	}
	data, err := os.ReadFile(filepath.Join(dir, ManifestName))
	if err == nil {
		var m struct {
			Snapshot *struct{} `yaml:"snapshot"`
		}
		if yaml.Load(data, &m) == nil && m.Snapshot != nil {
			return onlySnapshotFiles(dir)
		}
	}
	return fmt.Errorf("%s is not empty and does not hold a snapshot; choose another folder", dir)
}

// onlySnapshotFiles refuses a snapshot folder that someone has added other files to, since
// replacing the snapshot would delete them.
func onlySnapshotFiles(dir string) error {
	return filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		switch {
		case rel == "." || rel == ManifestName:
			return nil
		case d.IsDir() && !strings.HasPrefix(d.Name(), "."):
			return nil
		case d.Type().IsRegular() && strings.HasSuffix(d.Name(), ".yaml") && strings.Contains(rel, string(filepath.Separator)):
			return nil
		}
		return fmt.Errorf("%s holds %s, which is not part of a snapshot and would be deleted; move it or choose another folder", dir, rel)
	})
}

func writeFiles(dir string, s Snapshot) error {
	manifest, err := manifestFile(s)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, ManifestName), manifest, 0o644); err != nil {
		return err
	}
	for _, db := range s.Databases {
		for _, t := range db.Tables {
			// Engines without schemas, such as MySQL, put tables straight in the database's folder.
			path := filepath.Join(dir, fileName(db.Name), fileName(t.Name)+".yaml")
			if t.Schema != "" {
				path = filepath.Join(dir, fileName(db.Name), fileName(t.Schema), fileName(t.Name)+".yaml")
			}
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return err
			}
			data, err := TableFile(t)
			if err != nil {
				return fmt.Errorf("writing %s.%s: %w", t.Schema, t.Name, err)
			}
			// O_EXCL catches two tables whose names differ only in letter case on a
			// file system that ignores case.
			f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
			if err != nil {
				return fmt.Errorf("writing %s.%s: %w", t.Schema, t.Name, err)
			}
			_, err = f.Write(data)
			if cerr := f.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return err
			}
		}
	}
	return nil
}

func manifestFile(s Snapshot) ([]byte, error) {
	root := mapping()
	add(root, "format", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: fmt.Sprint(FormatVersion)})
	add(root, "engines", flowList([]string{s.Engine}))
	snap := mapping()
	add(snap, "connection", str(s.Connection))
	add(snap, "engine", str(s.Engine))
	add(snap, "server_version", str(s.ServerVersion))
	add(snap, "taken", str(s.Taken.UTC().Format(time.RFC3339)))
	add(root, "snapshot", snap)
	return dump(root)
}

// fileName makes a database, schema or table name safe as a file or folder name on every
// system, by writing awkward characters as %XX.
func fileName(name string) string {
	var b strings.Builder
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c < 0x20 || c == 0x7f || strings.IndexByte(`<>:"/\|?*%`, c) >= 0 || (i == 0 && c == '.') {
			fmt.Fprintf(&b, "%%%02X", c)
			continue
		}
		b.WriteByte(c)
	}
	if b.Len() == 0 {
		return "%00"
	}
	return b.String()
}
