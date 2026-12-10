package mysql

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/amffz9/schemadiff/internal/diff"
	"github.com/amffz9/schemadiff/internal/model"
)

// CreateScript returns the SQL that creates the tables in the current database: a CREATE TABLE
// for each, with its keys, checks and indexes, then every foreign key once all the tables exist.
// Warnings name what MySQL cannot hold and each choice it had to make.
func CreateScript(tables []model.Table) (string, []string) {
	var b strings.Builder
	var warnings []string
	warn := func(t model.Table, format string, args ...any) {
		warnings = append(warnings, tableLabel(t)+": "+fmt.Sprintf(format, args...))
	}
	for _, t := range tables {
		if t.Schema != "" {
			warn(t, "MySQL has no schemas; the table is created in the current database")
		}
		for _, u := range t.Unsupported {
			fmt.Fprintf(&b, "-- %s: not created: %s\n", tableLabel(t), u)
		}
		var lines []string
		for _, c := range t.Columns {
			line, err := columnSQL(c)
			if err != nil {
				warn(t, "column %s: %v", c.Name, err)
				line = fmt.Sprintf("%s /* %v */", quote(c.Name), err)
			}
			if c.Collation != "" && c.Collation != strings.ToLower(c.Collation) {
				warn(t, "column %s: collation %s is not a MySQL collation; left out", c.Name, c.Collation)
			}
			lines = append(lines, line)
		}
		if pk := t.PrimaryKey; pk != nil {
			lines = append(lines, "PRIMARY KEY "+columnList(pk.Columns))
		}
		for _, u := range t.Uniques {
			lines = append(lines, constraint(u.Name)+"UNIQUE "+columnList(u.Columns))
		}
		for _, ck := range t.Checks {
			line := constraint(ck.Name) + "CHECK (" + ck.Expression + ")"
			if ck.Disabled {
				line += " NOT ENFORCED"
			}
			lines = append(lines, line)
		}
		for _, ix := range t.Indexes {
			if ix.Filter != "" {
				warn(t, "index %s has a filter, which MySQL does not have; left out", ix.Name)
				continue
			}
			if len(ix.Include) > 0 {
				warn(t, "index %s: MySQL has no included columns; created without them", ix.Name)
			}
			var cols []string
			for _, c := range ix.Columns {
				if c.Descending {
					cols = append(cols, quote(c.Name)+" DESC")
				} else {
					cols = append(cols, quote(c.Name))
				}
			}
			kind := "INDEX "
			if ix.Unique {
				kind = "UNIQUE INDEX "
			}
			name := ""
			if ix.Name != "" {
				name = quote(ix.Name) + " "
			}
			lines = append(lines, kind+name+"("+strings.Join(cols, ", ")+")")
		}
		fmt.Fprintf(&b, "CREATE TABLE %s (\n    %s\n);\n\n", quote(t.Name), strings.Join(lines, ",\n    "))
	}
	for _, t := range tables {
		for _, fk := range t.ForeignKeys {
			if fk.Disabled {
				warn(t, "MySQL cannot disable one foreign key; it is created enabled")
			}
			stmt := fkSQL(t, fk)
			b.WriteString(stmt + ";\n")
		}
	}
	return b.String(), warnings
}

func tableLabel(t model.Table) string {
	if t.Schema == "" {
		return t.Name
	}
	return t.Schema + "." + t.Name
}

func quote(name string) string {
	return "`" + strings.ReplaceAll(name, "`", "``") + "`"
}

func columnList(cols []string) string {
	var q []string
	for _, c := range cols {
		q = append(q, quote(c))
	}
	return "(" + strings.Join(q, ", ") + ")"
}

// constraint names a constraint, unless its name was generated: MySQL then makes a new one.
func constraint(n model.Name) string {
	if n.Name == "" || n.Generated {
		return ""
	}
	return "CONSTRAINT " + quote(n.Name) + " "
}

// modifySQL restates a column that exists for MODIFY COLUMN. MODIFY replaces the whole definition,
// so a character column keeps its exact collation, which only a live database reports.
func modifySQL(c model.Column) (string, error) {
	typ, err := sqlType(c.Type)
	if err != nil {
		return "", err
	}
	textual := false
	for _, w := range []string{"char", "text", "enum", "set("} {
		if strings.Contains(typ, w) {
			textual = true
		}
	}
	if !textual {
		return columnSQL(c)
	}
	if c.NativeCollation == "" {
		return "", fmt.Errorf("restating it needs its character set, which only a live database gives; compare against one")
	}
	// A collation names its character set, so COLLATE alone keeps both.
	bare, _, _ := strings.Cut(typ, " CHARACTER SET ")
	return columnLine(c, typ, bare+" COLLATE "+c.NativeCollation), nil
}

func columnSQL(c model.Column) (string, error) {
	typ, err := sqlType(c.Type)
	if err != nil {
		return "", err
	}
	spelled := typ
	if c.Collation != "" && c.Collation == strings.ToLower(c.Collation) {
		spelled += " COLLATE " + c.Collation
	}
	return columnLine(c, typ, spelled), nil
}

// columnLine writes a column's definition, with its type spelled out as given.
func columnLine(c model.Column, typ, spelled string) string {
	s := quote(c.Name) + " " + spelled
	if c.Computed != "" {
		s += " AS (" + c.Computed + ")"
		if c.Persisted {
			s += " STORED"
		} else {
			s += " VIRTUAL"
		}
	}
	if c.Nullable {
		s += " NULL"
	} else {
		s += " NOT NULL"
	}
	if c.Identity != nil {
		s += " AUTO_INCREMENT"
	}
	if c.Default != "" && c.Computed == "" {
		s += " DEFAULT " + defaultSQL(c.Default, typ)
	}
	return s
}

var literal = regexp.MustCompile(`^('([^']|'')*'|-?[0-9.]+|null)$`)

// defaultSQL turns a default into MySQL's: now becomes CURRENT_TIMESTAMP at the column's
// precision, true and false become 1 and 0, and any other expression is put in brackets, as
// MySQL requires.
func defaultSQL(expr, typ string) string {
	e := strings.TrimSpace(expr)
	lower := strings.ToLower(strings.Trim(e, "()"))
	if lower == "getdate" || lower == "sysdatetime" || lower == "sysdatetimeoffset" || lower == "now" {
		lower = "now"
	}
	switch lower {
	case "now":
		if open := strings.Index(typ, "("); open > 0 {
			return "CURRENT_TIMESTAMP" + typ[open:]
		}
		return "CURRENT_TIMESTAMP"
	case "true":
		return "1"
	case "false":
		return "0"
	}
	if literal.MatchString(strings.ToLower(e)) || strings.HasPrefix(strings.ToUpper(e), "CURRENT_TIMESTAMP") {
		return e
	}
	return "(" + e + ")"
}

var typeRE = regexp.MustCompile(`^([a-z_0-9]+:)?([a-z_0-9]+)(\(([^()]*)\))?(.*)$`)

// sqlType is the MySQL type for a YAML type: the reverse of yamlType.
func sqlType(yamlType string) (string, error) {
	if rest, ok := strings.CutPrefix(yamlType, nativePrefix); ok {
		return rest, nil
	}
	m := typeRE.FindStringSubmatch(yamlType)
	if m == nil {
		return "", fmt.Errorf("unknown type %q", yamlType)
	}
	if m[1] != "" {
		return "", fmt.Errorf("%s has no MySQL type", yamlType)
	}
	name, sized, size, word := m[2], m[3] != "", m[4], strings.TrimSpace(m[5])
	orDefault := func(sqlName, def string) string {
		if sized {
			return sqlName + "(" + size + ")"
		}
		return sqlName + def
	}
	charset := ""
	if word == "8bit" {
		charset = " CHARACTER SET latin1"
	}
	switch name {
	case "int", "bigint", "smallint", "date":
		return name, nil
	case "bool":
		return "tinyint(1)", nil
	case "uuid":
		return "char(36)", nil
	case "float":
		return "double", nil
	case "decimal":
		return orDefault("decimal", "(10,0)"), nil
	case "time":
		return orDefault("time", ""), nil
	case "datetime":
		return orDefault("datetime", ""), nil
	case "string":
		if !sized || size == "max" {
			return "longtext" + charset, nil
		}
		return "varchar(" + size + ")" + charset, nil
	case "binary":
		if !sized || size == "max" {
			return "longblob", nil
		}
		return "varbinary(" + size + ")", nil
	}
	return "", fmt.Errorf("unknown type %q", yamlType)
}

// AlterScript writes the steps that bring an existing table in line: renames, ADD COLUMN for new
// columns and CREATE INDEX for new indexes, then a -- manual: comment for each difference left to
// a person.
func AlterScript(t model.Table, p diff.TablePlan, manual []string) (string, []string) {
	var b strings.Builder
	var warnings []string
	renames, addColumns, alterColumns, addIndexes, addForeignKeys := p.Renames, p.AddColumns, p.AlterColumns, p.AddIndexes, p.AddForeignKeys
	for _, r := range renames {
		fmt.Fprintf(&b, "ALTER TABLE %s RENAME COLUMN %s TO %s;\n", quote(t.Name), quote(r[0]), quote(r[1]))
	}
	for _, r := range p.RenameObjects {
		switch r.Kind {
		case "index", "unique":
			fmt.Fprintf(&b, "ALTER TABLE %s RENAME INDEX %s TO %s;\n", quote(t.Name), quote(r.From), quote(r.To))
		default:
			fmt.Fprintf(&b, "-- manual: %s: rename %s %s to %s; MySQL cannot rename one in place\n", tableLabel(t), r.Kind, r.From, r.To)
		}
	}
	for _, c := range addColumns {
		line, err := columnSQL(c)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("%s: column %s: %v", tableLabel(t), c.Name, err))
			fmt.Fprintf(&b, "-- manual: %s: add column %s: %v\n", tableLabel(t), c.Name, err)
			continue
		}
		fmt.Fprintf(&b, "ALTER TABLE %s ADD COLUMN %s;\n", quote(t.Name), line)
	}
	for _, c := range alterColumns {
		line, err := modifySQL(c)
		if err != nil {
			fmt.Fprintf(&b, "-- manual: %s: change column %s: %v\n", tableLabel(t), c.Name, err)
			continue
		}
		fmt.Fprintf(&b, "ALTER TABLE %s MODIFY COLUMN %s;\n", quote(t.Name), line)
	}
	for _, c := range p.SetDefaults {
		if c.Default == "" {
			fmt.Fprintf(&b, "ALTER TABLE %s ALTER COLUMN %s DROP DEFAULT;\n", quote(t.Name), quote(c.Name))
			continue
		}
		typ, _ := sqlType(c.Type)
		def := defaultSQL(c.Default, typ)
		if strings.HasPrefix(def, "CURRENT_TIMESTAMP") {
			// SET DEFAULT does not take the current time; restate the column, as it is now, with
			// the new default.
			line, err := modifySQL(c)
			if err != nil {
				fmt.Fprintf(&b, "-- manual: %s: set the default of %s: %v\n", tableLabel(t), c.Name, err)
				continue
			}
			fmt.Fprintf(&b, "ALTER TABLE %s MODIFY COLUMN %s;\n", quote(t.Name), line)
			continue
		}
		fmt.Fprintf(&b, "ALTER TABLE %s ALTER COLUMN %s SET DEFAULT %s;\n", quote(t.Name), quote(c.Name), def)
	}
	for _, ix := range addIndexes {
		if ix.Filter != "" {
			fmt.Fprintf(&b, "-- manual: %s: index %s has a filter, which MySQL does not have\n", tableLabel(t), ix.Name)
			continue
		}
		fmt.Fprintf(&b, "ALTER TABLE %s ADD %s;\n", quote(t.Name), indexDef(ix))
	}
	for _, ix := range p.ChangeIndexes {
		if ix.Filter != "" {
			fmt.Fprintf(&b, "-- manual: %s: index %s has a filter, which MySQL does not have\n", tableLabel(t), ix.Name)
			continue
		}
		// In one statement, so a foreign key that needs the index is never left without one.
		fmt.Fprintf(&b, "ALTER TABLE %s DROP INDEX %s, ADD %s;\n", quote(t.Name), quote(ix.Name), indexDef(ix))
	}
	for _, u := range p.AddUniques {
		b.WriteString("ALTER TABLE " + quote(t.Name) + " ADD " + constraint(u.Name) + "UNIQUE " + columnList(u.Columns) + ";\n")
	}
	for _, ck := range p.AddChecks {
		line := "ALTER TABLE " + quote(t.Name) + " ADD " + constraint(ck.Name) + "CHECK (" + ck.Expression + ")"
		if ck.Disabled {
			line += " NOT ENFORCED"
		}
		b.WriteString(line + ";\n")
	}
	// Foreign keys last, as one may need a unique key added above.
	for _, fk := range addForeignKeys {
		if fk.Disabled {
			warnings = append(warnings, tableLabel(t)+": MySQL cannot disable one foreign key; it is added enabled")
		}
		b.WriteString(fkSQL(t, fk) + ";\n")
	}
	for _, m := range manual {
		fmt.Fprintf(&b, "-- manual: %s: %s\n", tableLabel(t), m)
	}
	return b.String(), warnings
}

// fkSQL writes the ALTER TABLE statement that adds a foreign key.
func fkSQL(t model.Table, fk model.ForeignKey) string {
	ref := quote(fk.RefTable)
	if fk.RefSchema != "" && fk.RefSchema != t.Schema {
		ref = quote(fk.RefSchema) + "." + ref
	}
	stmt := "ALTER TABLE " + quote(t.Name) + " ADD " + constraint(fk.Name) + "FOREIGN KEY " +
		columnList(fk.Columns) + " REFERENCES " + ref + " " + columnList(fk.RefColumns)
	if fk.OnDelete != "" && fk.OnDelete != "no action" {
		stmt += " ON DELETE " + strings.ToUpper(fk.OnDelete)
	}
	if fk.OnUpdate != "" && fk.OnUpdate != "no action" {
		stmt += " ON UPDATE " + strings.ToUpper(fk.OnUpdate)
	}
	return stmt
}

// indexDef writes an index as ALTER TABLE ADD takes it.
func indexDef(ix model.Index) string {
	var cols []string
	for _, c := range ix.Columns {
		if c.Descending {
			cols = append(cols, quote(c.Name)+" DESC")
		} else {
			cols = append(cols, quote(c.Name))
		}
	}
	kind := "INDEX "
	if ix.Unique {
		kind = "UNIQUE INDEX "
	}
	return kind + quote(ix.Name) + " (" + strings.Join(cols, ", ") + ")"
}
