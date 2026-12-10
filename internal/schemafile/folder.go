package schemafile

import (
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/amffz9/schemadiff/internal/model"
	"go.yaml.in/yaml/v4"
)

// Manifest is a schema folder's _schema.yaml.
type Manifest struct {
	Format  int               `yaml:"format"`
	Engines []string          `yaml:"engines"`
	Types   map[string]string `yaml:"types"`
	// Snapshot is set when the folder is a snapshot.
	Snapshot *SnapshotInfo `yaml:"snapshot"`
}

// SnapshotInfo records where and when a snapshot was taken.
type SnapshotInfo struct {
	Connection    string `yaml:"connection"`
	Engine        string `yaml:"engine"`
	ServerVersion string `yaml:"server_version"`
	Taken         string `yaml:"taken"`
}

// Folder is a schema or snapshot folder, read whole.
type Folder struct {
	Manifest  Manifest
	Databases []model.Database
}

// Problem is something wrong in a folder's files.
type Problem struct {
	File string
	Msg  string
	// Warning is true for a problem that does not make the folder wrong, only suspect.
	Warning bool
}

func (p Problem) String() string {
	kind := "error"
	if p.Warning {
		kind = "warning"
	}
	return fmt.Sprintf("%s: %s: %s", p.File, kind, p.Msg)
}

// ReadFolder reads a folder's manifest and every table file, at <database>/<schema>/<table>.yaml
// or, for engines without schemas, <database>/<table>.yaml. It returns every problem it finds
// rather than stopping at the first; the error is for a folder it cannot read at all.
func ReadFolder(dir string) (Folder, []Problem, error) {
	var f Folder
	var problems []Problem
	add := func(file string, warning bool, format string, args ...any) {
		problems = append(problems, Problem{File: file, Msg: fmt.Sprintf(format, args...), Warning: warning})
	}

	data, err := os.ReadFile(filepath.Join(dir, ManifestName))
	if errors.Is(err, fs.ErrNotExist) {
		return f, nil, fmt.Errorf("%s has no %s; is it a schema folder?", dir, ManifestName)
	}
	if err != nil {
		return f, nil, err
	}
	if err := yaml.Load(data, &f.Manifest, yaml.WithKnownFields()); err != nil {
		add(ManifestName, false, "%v", err)
	} else if f.Manifest.Format != FormatVersion {
		add(ManifestName, false, "format %d is not one this version reads (%d)", f.Manifest.Format, FormatVersion)
	}
	for name, def := range f.Manifest.Types {
		if err := checkType(firstType(def), nil); err != nil {
			add(ManifestName, false, "type %s: %v", name, err)
		}
	}

	dbs := map[string]*model.Database{}
	seen := map[string]string{} // database.schema.table -> file
	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		if d.IsDir() {
			if rel != "." && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if rel == ManifestName || !strings.HasSuffix(rel, ".yaml") {
			if ext := strings.ToLower(filepath.Ext(rel)); rel != ManifestName && (ext == ".yml" || ext == ".yaml") {
				add(rel, true, "table files end in .yaml, so it is not read")
			}
			return nil
		}
		parts := strings.Split(filepath.ToSlash(rel), "/")
		var db, schema string
		switch len(parts) {
		case 2:
			db = unescape(parts[0])
		case 3:
			db, schema = unescape(parts[0]), unescape(parts[1])
		default:
			add(rel, true, "not at <database>/<schema>/<table>.yaml, so it is not read")
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		t, err := readTable(data, schema, f.Manifest.Types)
		if err != nil {
			add(rel, false, "%v", err)
			return nil
		}
		if want := unescape(strings.TrimSuffix(parts[len(parts)-1], ".yaml")); want != t.Name {
			add(rel, true, "the file is named %s but holds table %s", want, t.Name)
		}
		key := db + "." + schema + "." + t.Name
		if other, ok := seen[key]; ok {
			add(rel, false, "table %s is also defined in %s", t.Name, other)
			return nil
		}
		seen[key] = rel
		if dbs[db] == nil {
			dbs[db] = &model.Database{Name: db}
		}
		dbs[db].Tables = append(dbs[db].Tables, t)
		for _, msg := range checkTable(t) {
			add(rel, false, "%s", msg)
		}
		for _, msg := range portability(t, f.Manifest.Engines) {
			add(rel, true, "%s", msg)
		}
		return nil
	})
	if err != nil {
		return f, problems, err
	}

	for _, db := range dbs {
		sort.Slice(db.Tables, func(i, j int) bool {
			a, b := db.Tables[i], db.Tables[j]
			return a.Schema+"."+a.Name < b.Schema+"."+b.Name
		})
		problems = append(problems, checkReferences(*db, seen)...)
		f.Databases = append(f.Databases, *db)
	}
	sort.Slice(f.Databases, func(i, j int) bool { return f.Databases[i].Name < f.Databases[j].Name })
	sort.SliceStable(problems, func(i, j int) bool { return problems[i].File < problems[j].File })
	return f, problems, nil
}

func unescape(s string) string {
	if u, err := url.PathUnescape(s); err == nil {
		return u
	}
	return s
}

// firstType is the type at the front of a project type's definition, such as bool in
// "bool not null default false".
func firstType(def string) string {
	if w := splitWords(def); len(w) > 0 {
		return w[0]
	}
	return ""
}

// checkTable finds what is wrong inside one table: unknown types, and keys, indexes and checks
// naming columns the table does not have.
func checkTable(t model.Table) []string {
	var msgs []string
	cols := map[string]bool{}
	for _, c := range t.Columns {
		cols[c.Name] = true
		typ, _, _ := strings.Cut(c.Type, " ")
		if err := checkType(typ, nil); err != nil {
			msgs = append(msgs, fmt.Sprintf("column %s: %v", c.Name, err))
		}
	}
	// A column can have been renamed only once, from a name no other column still has.
	was := map[string]string{}
	for _, c := range t.Columns {
		if c.Was == "" {
			continue
		}
		if cols[c.Was] {
			msgs = append(msgs, fmt.Sprintf("column %s: was: %s names a column the table still has", c.Name, c.Was))
		}
		if other, ok := was[c.Was]; ok {
			msgs = append(msgs, fmt.Sprintf("columns %s and %s both say was: %s", other, c.Name, c.Was))
		}
		was[c.Was] = c.Name
	}
	need := func(what string, names []string) {
		for _, n := range names {
			if !cols[n] {
				msgs = append(msgs, fmt.Sprintf("%s names column %s, which the table does not have", what, n))
			}
		}
	}
	if t.PrimaryKey != nil {
		need("the primary key", t.PrimaryKey.Columns)
	}
	for _, u := range t.Uniques {
		need("a unique constraint", u.Columns)
	}
	for _, fk := range t.ForeignKeys {
		need("a foreign key", fk.Columns)
	}
	for _, ck := range t.Checks {
		if ck.Column != "" {
			need("a check", []string{ck.Column})
		}
	}
	for _, ix := range t.Indexes {
		what := "index " + ix.Name
		if ix.Name == "" {
			what = "an index"
		}
		for _, c := range ix.Columns {
			need(what, []string{c.Name})
		}
		need(what, ix.Include)
	}
	return msgs
}

// checkReferences finds foreign keys that point at a table in the same folder that lacks the
// columns they name. A table outside the folder is not checked.
func checkReferences(db model.Database, files map[string]string) []Problem {
	tables := map[string]model.Table{}
	for _, t := range db.Tables {
		tables[t.Schema+"."+t.Name] = t
	}
	var problems []Problem
	for _, t := range db.Tables {
		for _, fk := range t.ForeignKeys {
			ref, ok := tables[fk.RefSchema+"."+fk.RefTable]
			if !ok {
				continue
			}
			have := map[string]bool{}
			for _, c := range ref.Columns {
				have[c.Name] = true
			}
			for _, c := range fk.RefColumns {
				if !have[c] {
					problems = append(problems, Problem{
						File: files[db.Name+"."+t.Schema+"."+t.Name],
						Msg:  fmt.Sprintf("a foreign key references %s.%s, which table %s does not have", fk.RefTable, c, fk.RefTable),
					})
				}
			}
		}
	}
	return problems
}

var (
	sizedType = regexp.MustCompile(`^(string|binary)(\((\d+|max)\))?$`)
	decimal   = regexp.MustCompile(`^decimal(\(\d+(,\d+)?\))?$`)
	timeType  = regexp.MustCompile(`^(time|datetime)(\(\d\))?$`)
	native    = regexp.MustCompile(`^[a-z]+:[a-z_0-9]+(\([^()]*\))?( unsigned)?( zerofill)?$`)
)

// checkType reports whether a type is one the format knows: a portable type, or an engine's own
// type written engine:type.
func checkType(t string, _ map[string]string) error {
	switch t {
	case "int", "bigint", "smallint", "bool", "float", "date", "uuid":
		return nil
	}
	if sizedType.MatchString(t) || decimal.MatchString(t) || timeType.MatchString(t) {
		return nil
	}
	if native.MatchString(t) {
		if engine, _, _ := strings.Cut(t, ":"); engine != "sqlserver" && engine != "mysql" {
			return fmt.Errorf("unknown engine %q in type %s", engine, t)
		}
		return nil
	}
	return fmt.Errorf("unknown type %q", t)
}
