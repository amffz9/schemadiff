package sqlserver

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/amffz9/schemadiff/internal/diff"
	"github.com/amffz9/schemadiff/internal/model"
)

// CreateScript returns the SQL that creates the tables: a CREATE TABLE for each, with its keys
// and checks, then its indexes, then every foreign key once all the tables exist. Warnings name
// each choice it had to make, such as the size of a type written without one.
func CreateScript(tables []model.Table) (string, []string) {
	var b strings.Builder
	var warnings []string
	warn := func(t model.Table, format string, args ...any) {
		warnings = append(warnings, qualified(t)+": "+fmt.Sprintf(format, args...))
	}

	schemas := map[string]bool{}
	for _, t := range tables {
		if t.Schema != "" && t.Schema != "dbo" && !schemas[t.Schema] {
			schemas[t.Schema] = true
			fmt.Fprintf(&b, "IF SCHEMA_ID(N'%s') IS NULL EXEC(N'CREATE SCHEMA %s');\n\n",
				strings.ReplaceAll(t.Schema, "'", "''"), strings.ReplaceAll(quoteName(t.Schema), "'", "''"))
		}
	}

	for _, t := range tables {
		for _, u := range t.Unsupported {
			fmt.Fprintf(&b, "-- %s: not created: %s\n", qualified(t), u)
		}
		var lines []string
		for _, c := range t.Columns {
			line, err := columnSQL(c)
			if err != nil {
				warn(t, "column %s: %v", c.Name, err)
				line = fmt.Sprintf("%s /* %v */", quoteName(c.Name), err)
			}
			lines = append(lines, line)
		}
		if pk := t.PrimaryKey; pk != nil {
			lines = append(lines, constraint(pk.Name)+"PRIMARY KEY "+clustered(pk.Clustered)+" "+columnList(pk.Columns))
		}
		for _, u := range t.Uniques {
			lines = append(lines, constraint(u.Name)+"UNIQUE "+clustered(u.Clustered)+" "+columnList(u.Columns))
		}
		for _, ck := range t.Checks {
			lines = append(lines, constraint(ck.Name)+"CHECK ("+ck.Expression+")")
		}
		fmt.Fprintf(&b, "CREATE TABLE %s (\n    %s\n);\n", qualified(t), strings.Join(lines, ",\n    "))

		for _, ck := range t.Checks {
			if ck.Disabled {
				if ck.Name.Name == "" || ck.Name.Generated {
					warn(t, "a disabled check without a name is created enabled")
					continue
				}
				fmt.Fprintf(&b, "ALTER TABLE %s NOCHECK CONSTRAINT %s;\n", qualified(t), quoteName(ck.Name.Name))
			}
		}
		used := map[string]bool{}
		for _, ix := range t.Indexes {
			used[strings.ToLower(ix.Name)] = true
		}
		for _, ix := range t.Indexes {
			name := ix.Name
			if name == "" {
				var cols []string
				for _, c := range ix.Columns {
					cols = append(cols, c.Name)
				}
				base := "IX_" + t.Name + "_" + strings.Join(cols, "_")
				name = base
				for n := 2; used[strings.ToLower(name)]; n++ {
					name = fmt.Sprintf("%s_%d", base, n)
				}
				used[strings.ToLower(name)] = true
				warn(t, "an index without a name is created as %s", name)
			}
			b.WriteString(indexSQL(t, ix, name) + ";\n")
		}
		b.WriteString("\n")
	}

	for _, t := range tables {
		for _, fk := range t.ForeignKeys {
			stmt := fkSQL(t, fk)
			b.WriteString(stmt + ";\n")
			if fk.Disabled {
				if fk.Name.Name == "" || fk.Name.Generated {
					warn(t, "a disabled foreign key without a name is created enabled")
					continue
				}
				fmt.Fprintf(&b, "ALTER TABLE %s NOCHECK CONSTRAINT %s;\n", qualified(t), quoteName(fk.Name.Name))
			}
		}
	}
	return b.String(), warnings
}

func qualified(t model.Table) string {
	if t.Schema == "" {
		return quoteName(t.Name)
	}
	return quoteName(t.Schema) + "." + quoteName(t.Name)
}

func columnList(cols []string) string {
	var q []string
	for _, c := range cols {
		q = append(q, quoteName(c))
	}
	return "(" + strings.Join(q, ", ") + ")"
}

func clustered(on bool) string {
	if on {
		return "CLUSTERED"
	}
	return "NONCLUSTERED"
}

// constraint names a constraint, unless its name was generated: SQL Server then makes a new one.
func constraint(n model.Name) string {
	if n.Name == "" || n.Generated {
		return ""
	}
	return "CONSTRAINT " + quoteName(n.Name) + " "
}

func columnSQL(c model.Column) (string, error) {
	if c.Computed != "" {
		s := quoteName(c.Name) + " AS (" + c.Computed + ")"
		if c.Persisted {
			s += " PERSISTED"
			if !c.Nullable {
				s += " NOT NULL"
			}
		}
		return s, nil
	}
	typ, err := sqlType(c.Type)
	if err != nil {
		return "", err
	}
	s := quoteName(c.Name) + " " + typ
	if c.Collation != "" {
		s += " COLLATE " + c.Collation
	}
	if id := c.Identity; id != nil {
		s += fmt.Sprintf(" IDENTITY(%s,%s)", id.Seed, id.Increment)
	}
	if c.Nullable {
		s += " NULL"
	} else {
		s += " NOT NULL"
	}
	if c.Default != "" {
		s += " DEFAULT (" + defaultSQL(c.Default, typ) + ")"
	}
	return s, nil
}

// defaultSQL turns the format's portable words into SQL Server's: now becomes the current time
// in the column's own type, and true and false become 1 and 0.
func defaultSQL(expr, typ string) string {
	e := strings.ToLower(strings.TrimSpace(expr))
	if currentTime.MatchString(e) {
		e = "now"
	}
	switch e {
	case "now":
		if strings.HasPrefix(typ, "datetimeoffset") {
			return "sysdatetimeoffset()"
		}
		if strings.HasPrefix(typ, "datetime2") {
			return "sysdatetime()"
		}
		return "getdate()"
	case "true":
		return "1"
	case "false":
		return "0"
	}
	return expr
}

// currentTime matches other engines' spellings of the current time, which SQL Server lacks.
var currentTime = regexp.MustCompile(`^(current_timestamp\([0-6]?\)|now\([0-6]?\))$`)

var typeRE = regexp.MustCompile(`^([a-z_0-9]+:)?([a-z_0-9]+)(\(([^()]*)\))?$`)

// sqlType is the SQL Server type for a YAML type: the reverse of yamlType. A string or binary
// without a size becomes max, as the design says; other types without a size take SQL Server's
// default size.
func sqlType(yamlType string) (string, error) {
	base, word, _ := strings.Cut(yamlType, " ")
	m := typeRE.FindStringSubmatch(base)
	if m == nil {
		return "", fmt.Errorf("unknown type %q", yamlType)
	}
	engine, name, sized, size := m[1], m[2], m[3] != "", m[4]
	if engine == "sqlserver:" {
		if name == "rowversion" {
			return "rowversion", nil
		}
		return base[len(engine):], nil
	}
	if engine != "" {
		return "", fmt.Errorf("%s has no SQL Server type", yamlType)
	}
	orDefault := func(sqlName, def string) string {
		if sized {
			return sqlName + "(" + size + ")"
		}
		return sqlName + def
	}
	switch name {
	case "int", "bigint", "smallint", "date":
		return name, nil
	case "bool":
		return "bit", nil
	case "uuid":
		return "uniqueidentifier", nil
	case "float":
		return "float", nil
	case "decimal":
		return orDefault("decimal", "(18,0)"), nil
	case "time":
		return orDefault("time", "(7)"), nil
	case "datetime":
		return orDefault("datetime2", "(7)"), nil
	case "string":
		if word == "8bit" {
			return orDefault("varchar", "(max)"), nil
		}
		return orDefault("nvarchar", "(max)"), nil
	case "binary":
		return orDefault("varbinary", "(max)"), nil
	}
	return "", fmt.Errorf("unknown type %q", yamlType)
}

// indexSQL writes the CREATE INDEX statement for an index, under the given name.
func indexSQL(t model.Table, ix model.Index, name string) string {
	var cols []string
	for _, c := range ix.Columns {
		if c.Descending {
			cols = append(cols, quoteName(c.Name)+" DESC")
		} else {
			cols = append(cols, quoteName(c.Name))
		}
	}
	stmt := "CREATE "
	if ix.Unique {
		stmt += "UNIQUE "
	}
	stmt += clustered(ix.Clustered) + " INDEX " + quoteName(name) + " ON " + qualified(t) +
		" (" + strings.Join(cols, ", ") + ")"
	if len(ix.Include) > 0 {
		stmt += " INCLUDE " + columnList(ix.Include)
	}
	if ix.Filter != "" {
		stmt += " WHERE " + ix.Filter
	}
	return stmt
}

// AlterScript writes the steps that bring an existing table in line: renames, ADD for new
// columns and CREATE INDEX for new indexes, then a -- manual: comment for each difference left
// to a person.
func AlterScript(t model.Table, p diff.TablePlan, manual []string) (string, []string) {
	var b strings.Builder
	var warnings []string
	renames, addColumns, alterColumns, addIndexes, addForeignKeys := p.Renames, p.AddColumns, p.AlterColumns, p.AddIndexes, p.AddForeignKeys
	for _, r := range renames {
		old := strings.ReplaceAll(qualified(t)+"."+quoteName(r[0]), "'", "''")
		fmt.Fprintf(&b, "EXEC sp_rename N'%s', N'%s', N'COLUMN';\n", old, strings.ReplaceAll(r[1], "'", "''"))
	}
	for _, r := range p.RenameObjects {
		if r.Kind == "index" {
			fmt.Fprintf(&b, "EXEC sp_rename N'%s', N'%s', N'INDEX';\n", sqlString(qualified(t)+"."+quoteName(r.From)), sqlString(r.To))
			continue
		}
		// Keys and constraints are objects of the table's schema.
		old := quoteName(r.From)
		if t.Schema != "" {
			old = quoteName(t.Schema) + "." + old
		}
		fmt.Fprintf(&b, "EXEC sp_rename N'%s', N'%s', N'OBJECT';\n", sqlString(old), sqlString(r.To))
	}
	for _, c := range addColumns {
		line, err := columnSQL(c)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("%s: column %s: %v", qualified(t), c.Name, err))
			fmt.Fprintf(&b, "-- manual: %s: add column %s: %v\n", qualified(t), c.Name, err)
			continue
		}
		if !c.Nullable && c.Default == "" && c.Identity == nil && c.Computed == "" {
			warnings = append(warnings, fmt.Sprintf("%s: column %s is not null without a default, so adding it fails if the table has rows", qualified(t), c.Name))
		}
		fmt.Fprintf(&b, "ALTER TABLE %s ADD %s;\n", qualified(t), line)
	}
	for _, c := range alterColumns {
		line, err := columnSQL(c)
		if err != nil {
			fmt.Fprintf(&b, "-- manual: %s: change column %s: %v\n", qualified(t), c.Name, err)
			continue
		}
		fmt.Fprintf(&b, "ALTER TABLE %s ALTER COLUMN %s;\n", qualified(t), line)
	}
	for _, c := range p.SetDefaults {
		// A default is a constraint whose name the database usually made up and a snapshot does
		// not keep, so the script looks it up when it runs.
		lookup := "DECLARE @n sysname = (SELECT d.name FROM sys.default_constraints d " +
			"JOIN sys.columns c ON c.object_id = d.parent_object_id AND c.column_id = d.parent_column_id " +
			"WHERE d.parent_object_id = OBJECT_ID(N'" + sqlString(qualified(t)) + "') AND c.name = N'" + sqlString(c.Name) + "'); " +
			"DECLARE @drop nvarchar(max) = N'ALTER TABLE " + sqlString(qualified(t)) + " DROP CONSTRAINT ' + QUOTENAME(@n); " +
			"IF @n IS NOT NULL EXEC(@drop);"
		fmt.Fprintf(&b, "EXEC(N'%s');\n", sqlString(lookup))
		if c.Default != "" {
			typ, _ := sqlType(c.Type)
			fmt.Fprintf(&b, "ALTER TABLE %s ADD DEFAULT (%s) FOR %s;\n", qualified(t), defaultSQL(c.Default, typ), quoteName(c.Name))
		}
	}
	for _, ix := range addIndexes {
		b.WriteString(indexSQL(t, ix, ix.Name) + ";\n")
	}
	for _, ix := range p.ChangeIndexes {
		b.WriteString(indexSQL(t, ix, ix.Name) + " WITH (DROP_EXISTING = ON);\n")
	}
	// A disabled constraint is added without checking the rows, then switched off; it needs a
	// name for that.
	disable := func(what string, n model.Name) {
		if n.Name == "" || n.Generated {
			warnings = append(warnings, fmt.Sprintf("%s: a disabled %s without a name is added enabled", qualified(t), what))
			return
		}
		fmt.Fprintf(&b, "ALTER TABLE %s NOCHECK CONSTRAINT %s;\n", qualified(t), quoteName(n.Name))
	}
	for _, u := range p.AddUniques {
		b.WriteString("ALTER TABLE " + qualified(t) + " ADD " + constraint(u.Name) + "UNIQUE " + clustered(u.Clustered) + " " + columnList(u.Columns) + ";\n")
	}
	for _, ck := range p.AddChecks {
		nocheck := ""
		if ck.Disabled {
			nocheck = " WITH NOCHECK"
		}
		b.WriteString("ALTER TABLE " + qualified(t) + nocheck + " ADD " + constraint(ck.Name) + "CHECK (" + ck.Expression + ")" + ";\n")
		if ck.Disabled {
			disable("check", ck.Name)
		}
	}
	// Foreign keys last, as one may need a unique constraint added above.
	for _, fk := range addForeignKeys {
		b.WriteString(fkSQL(t, fk) + ";\n")
		if fk.Disabled {
			disable("foreign key", fk.Name)
		}
	}
	for _, m := range manual {
		fmt.Fprintf(&b, "-- manual: %s: %s\n", qualified(t), m)
	}
	return b.String(), warnings
}

// fkSQL writes the ALTER TABLE statement that adds a foreign key.
func fkSQL(t model.Table, fk model.ForeignKey) string {
	ref := model.Table{Schema: fk.RefSchema, Name: fk.RefTable}
	stmt := "ALTER TABLE " + qualified(t)
	if fk.Disabled {
		stmt += " WITH NOCHECK"
	}
	stmt += " ADD " + constraint(fk.Name) + "FOREIGN KEY " + columnList(fk.Columns) +
		" REFERENCES " + qualified(ref) + " " + columnList(fk.RefColumns)
	if fk.OnDelete != "" && fk.OnDelete != "no action" {
		stmt += " ON DELETE " + strings.ToUpper(fk.OnDelete)
	}
	if fk.OnUpdate != "" && fk.OnUpdate != "no action" {
		stmt += " ON UPDATE " + strings.ToUpper(fk.OnUpdate)
	}
	return stmt
}

// sqlString escapes text for a SQL string literal.
func sqlString(s string) string {
	return strings.ReplaceAll(s, "'", "''")
}
