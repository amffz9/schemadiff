package sqlserver

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/amffz9/schemadiff/internal/diff"
	"github.com/amffz9/schemadiff/internal/model"
	"github.com/amffz9/schemadiff/internal/sqlscript"
)

// Short names for the helpers nearly every statement uses.
var (
	words     = sqlscript.Words
	when      = sqlscript.If
	sqlString = sqlscript.String
)

// CreateScript returns the SQL that creates the tables: a CREATE TABLE for each, with its keys
// and checks, then its indexes, then every foreign key once all the tables exist. Warnings name
// each choice it had to make, such as the size of a type written without one.
func CreateScript(tables []model.Table) (string, []string) {
	var s sqlscript.Script

	schemas := map[string]bool{}
	for _, t := range tables {
		if t.Schema != "" && t.Schema != "dbo" && !schemas[t.Schema] {
			schemas[t.Schema] = true
			s.Statement("IF SCHEMA_ID(N'%s') IS NULL EXEC(N'CREATE SCHEMA %s')", sqlString(t.Schema), sqlString(quoteName(t.Schema)))
			s.Blank()
		}
	}

	for _, t := range tables {
		table := qualified(t)
		for _, u := range t.Unsupported {
			s.Comment("%s: not created: %s", table, u)
		}
		var lines []string
		for _, c := range t.Columns {
			line, err := columnSQL(c)
			if err != nil {
				s.Warn(table, "column %s: %v", c.Name, err)
				line = fmt.Sprintf("%s /* %v */", quoteName(c.Name), err)
			}
			lines = append(lines, line)
		}
		if pk := t.PrimaryKey; pk != nil {
			lines = append(lines, words(constraint(pk.Name), "PRIMARY KEY", clustered(pk.Clustered), columnList(pk.Columns)))
		}
		for _, u := range t.Uniques {
			lines = append(lines, words(constraint(u.Name), "UNIQUE", clustered(u.Clustered), columnList(u.Columns)))
		}
		for _, ck := range t.Checks {
			lines = append(lines, words(constraint(ck.Name), "CHECK ("+ck.Expression+")"))
		}
		s.Statement("CREATE TABLE %s (\n    %s\n)", table, strings.Join(lines, ",\n    "))

		for _, ck := range t.Checks {
			if ck.Disabled {
				disable(&s, t, "check", ck.Name, "created")
			}
		}
		used := map[string]bool{}
		for _, ix := range t.Indexes {
			used[strings.ToLower(ix.Name)] = true
		}
		for _, ix := range t.Indexes {
			name := ix.Name
			if name == "" {
				name = indexName(t, ix, used)
				s.Warn(table, "an index without a name is created as %s", name)
			}
			s.Statement("%s", indexSQL(t, ix, name))
		}
		s.Blank()
	}

	for _, t := range tables {
		for _, fk := range t.ForeignKeys {
			s.Statement("%s", fkSQL(t, fk))
			if fk.Disabled {
				disable(&s, t, "foreign key", fk.Name, "created")
			}
		}
	}
	return s.Result()
}

// indexName makes up a name for an index that has none, IX_Table_columns, that no other index of
// the table uses, and records it as used.
func indexName(t model.Table, ix model.Index, used map[string]bool) string {
	var cols []string
	for _, c := range ix.Columns {
		cols = append(cols, c.Name)
	}
	base := "IX_" + t.Name + "_" + strings.Join(cols, "_")
	name := base
	for n := 2; used[strings.ToLower(name)]; n++ {
		name = fmt.Sprintf("%s_%d", base, n)
	}
	used[strings.ToLower(name)] = true
	return name
}

// disable switches off a check or foreign key just added. That needs its name; without one it
// stays on, with a warning.
func disable(s *sqlscript.Script, t model.Table, what string, n model.Name, verb string) {
	if n.Name == "" || n.Generated {
		s.Warn(qualified(t), "a disabled %s without a name is %s enabled", what, verb)
		return
	}
	s.Statement("ALTER TABLE %s NOCHECK CONSTRAINT %s", qualified(t), quoteName(n.Name))
}

func qualified(t model.Table) string {
	if t.Schema == "" {
		return quoteName(t.Name)
	}
	return quoteName(t.Schema) + "." + quoteName(t.Name)
}

func columnList(cols []string) string {
	return sqlscript.List(cols, quoteName)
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
	return "CONSTRAINT " + quoteName(n.Name)
}

func nullability(nullable bool) string {
	if nullable {
		return "NULL"
	}
	return "NOT NULL"
}

func columnSQL(c model.Column) (string, error) {
	if c.Computed != "" {
		return words(quoteName(c.Name), "AS ("+c.Computed+")",
			when(c.Persisted, "PERSISTED"), when(c.Persisted && !c.Nullable, "NOT NULL")), nil
	}
	typ, err := sqlType(c.Type)
	if err != nil {
		return "", err
	}
	identity := ""
	if id := c.Identity; id != nil {
		identity = fmt.Sprintf("IDENTITY(%s,%s)", id.Seed, id.Increment)
	}
	return words(quoteName(c.Name), typ,
		when(c.Collation != "", "COLLATE "+c.Collation),
		identity,
		nullability(c.Nullable),
		when(c.Default != "", "DEFAULT ("+defaultSQL(c.Default, typ)+")"),
	), nil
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
		cols = append(cols, words(quoteName(c.Name), when(c.Descending, "DESC")))
	}
	return words("CREATE", when(ix.Unique, "UNIQUE"), clustered(ix.Clustered), "INDEX", quoteName(name),
		"ON", qualified(t), "("+strings.Join(cols, ", ")+")",
		when(len(ix.Include) > 0, "INCLUDE "+columnList(ix.Include)),
		when(ix.Filter != "", "WHERE "+ix.Filter))
}

// dropDefault drops a column's default, whatever the database named it: a snapshot does not keep
// the name, so the statement looks it up when it runs. %[1]s is the table and %[2]s the column,
// each escaped for a string literal.
var dropDefault = strings.Join([]string{
	"DECLARE @n sysname = (SELECT d.name FROM sys.default_constraints d",
	"JOIN sys.columns c ON c.object_id = d.parent_object_id AND c.column_id = d.parent_column_id",
	"WHERE d.parent_object_id = OBJECT_ID(N'%[1]s') AND c.name = N'%[2]s');",
	"DECLARE @drop nvarchar(max) = N'ALTER TABLE %[1]s DROP CONSTRAINT ' + QUOTENAME(@n);",
	"IF @n IS NOT NULL EXEC(@drop);",
}, " ")

// AlterScript writes the steps that bring an existing table in line, in an order where each
// finds what it needs: renames, new and changed columns, defaults, indexes, unique keys and
// checks, then foreign keys, then a -- manual: comment for each difference left to a person.
func AlterScript(t model.Table, p diff.TablePlan, manual []string) (string, []string) {
	var s sqlscript.Script
	table := qualified(t)
	for _, r := range p.Renames {
		s.Statement("EXEC sp_rename N'%s', N'%s', N'COLUMN'", sqlString(table+"."+quoteName(r[0])), sqlString(r[1]))
	}
	for _, r := range p.RenameObjects {
		if r.Kind == "index" {
			s.Statement("EXEC sp_rename N'%s', N'%s', N'INDEX'", sqlString(table+"."+quoteName(r.From)), sqlString(r.To))
			continue
		}
		// Keys and constraints are objects of the table's schema.
		old := quoteName(r.From)
		if t.Schema != "" {
			old = quoteName(t.Schema) + "." + old
		}
		s.Statement("EXEC sp_rename N'%s', N'%s', N'OBJECT'", sqlString(old), sqlString(r.To))
	}
	for _, c := range p.AddColumns {
		line, err := columnSQL(c)
		if err != nil {
			s.Warn(table, "column %s: %v", c.Name, err)
			s.Manual(table, "add column %s: %v", c.Name, err)
			continue
		}
		if !c.Nullable && c.Default == "" && c.Identity == nil && c.Computed == "" {
			s.Warn(table, "column %s is not null without a default, so adding it fails if the table has rows", c.Name)
		}
		s.Statement("ALTER TABLE %s ADD %s", table, line)
	}
	for _, c := range p.AlterColumns {
		line, err := columnSQL(c)
		if err != nil {
			s.Manual(table, "change column %s: %v", c.Name, err)
			continue
		}
		s.Statement("ALTER TABLE %s ALTER COLUMN %s", table, line)
	}
	for _, c := range p.SetDefaults {
		lookup := fmt.Sprintf(dropDefault, sqlString(table), sqlString(c.Name))
		s.Statement("EXEC(N'%s')", sqlString(lookup))
		if c.Default != "" {
			typ, _ := sqlType(c.Type)
			s.Statement("ALTER TABLE %s ADD DEFAULT (%s) FOR %s", table, defaultSQL(c.Default, typ), quoteName(c.Name))
		}
	}
	for _, ix := range p.AddIndexes {
		s.Statement("%s", indexSQL(t, ix, ix.Name))
	}
	for _, ix := range p.ChangeIndexes {
		s.Statement("%s WITH (DROP_EXISTING = ON)", indexSQL(t, ix, ix.Name))
	}
	for _, u := range p.AddUniques {
		s.Statement("%s", words("ALTER TABLE", table, "ADD", constraint(u.Name), "UNIQUE", clustered(u.Clustered), columnList(u.Columns)))
	}
	// A disabled check is added without checking the rows, then switched off.
	for _, ck := range p.AddChecks {
		s.Statement("%s", words("ALTER TABLE", table, when(ck.Disabled, "WITH NOCHECK"), "ADD", constraint(ck.Name), "CHECK ("+ck.Expression+")"))
		if ck.Disabled {
			disable(&s, t, "check", ck.Name, "added")
		}
	}
	// Foreign keys last, as one may need a unique constraint added above.
	for _, fk := range p.AddForeignKeys {
		s.Statement("%s", fkSQL(t, fk))
		if fk.Disabled {
			disable(&s, t, "foreign key", fk.Name, "added")
		}
	}
	for _, m := range manual {
		s.Manual(table, "%s", m)
	}
	return s.Result()
}

// fkSQL writes the ALTER TABLE statement that adds a foreign key. A disabled one is added
// without checking the rows.
func fkSQL(t model.Table, fk model.ForeignKey) string {
	ref := model.Table{Schema: fk.RefSchema, Name: fk.RefTable}
	return words("ALTER TABLE", qualified(t), when(fk.Disabled, "WITH NOCHECK"),
		"ADD", constraint(fk.Name), "FOREIGN KEY", columnList(fk.Columns),
		"REFERENCES", qualified(ref), columnList(fk.RefColumns),
		referential("ON DELETE", fk.OnDelete), referential("ON UPDATE", fk.OnUpdate))
}

// referential writes a foreign key's ON DELETE or ON UPDATE clause, or nothing for no action.
func referential(clause, what string) string {
	return when(what != "" && what != "no action", clause+" "+strings.ToUpper(what))
}

// sessionOptions are the settings that filtered indexes and indexes on computed columns require.
// Most clients set them, but the classic sqlcmd leaves QUOTED_IDENTIFIER off unless given -I, so
// the script sets them itself.
const sessionOptions = "SET ANSI_NULLS, ANSI_PADDING, ANSI_WARNINGS, ARITHABORT, CONCAT_NULL_YIELDS_NULL, QUOTED_IDENTIFIER ON;\n" +
	"SET NUMERIC_ROUNDABORT OFF;\n"

// WrapScript readies a database's script to run from any client and makes it all or nothing: it
// sets the session options the statements need, and as SQL Server can undo every statement the
// script holds, runs it in one transaction.
func WrapScript(script string) string {
	return sessionOptions + "SET XACT_ABORT ON;\nBEGIN TRANSACTION;\n\n" + script + "\nCOMMIT TRANSACTION;\n"
}
