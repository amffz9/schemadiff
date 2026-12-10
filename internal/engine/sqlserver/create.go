package sqlserver

import (
	"fmt"
	"regexp"
	"strconv"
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
		lines := append(columnLines(&s, t), keyLines(t)...)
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

// warnConversion warns when a column's type comes from another engine and loses something on
// the way.
func warnConversion(s *sqlscript.Script, table string, c model.Column) {
	if typ, note, ok := convert(c.Type); ok && note != "" {
		s.Warn(table, "column %s: %s becomes %s: %s", c.Name, c.Type, typ, note)
	}
	base, word, _ := strings.Cut(c.Type, " ")
	if m := typeRE.FindStringSubmatch(base); m != nil && m[1] == "" && (m[2] == "string" || m[2] == "binary") {
		if sqlName := stringName(m[2], word); tooLong(sqlName, m[4]) {
			s.Warn(table, "column %s: %s becomes %s(max), as a sized %s holds at most %d",
				c.Name, base, sqlName, sqlName, longest[sqlName])
		}
	}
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

// columnLines writes the column definitions of a CREATE TABLE. A column whose type SQL Server
// lacks is written with the reason in a comment where its type would be, so the script fails
// there rather than make the table without it.
func columnLines(s *sqlscript.Script, t model.Table) []string {
	table := qualified(t)
	var lines []string
	for _, c := range t.Columns {
		line, err := columnSQL(c)
		if err != nil {
			s.Warn(table, "column %s: %v", c.Name, err)
			line = fmt.Sprintf("%s /* %v */", quoteName(c.Name), err)
		}
		warnConversion(s, table, c)
		lines = append(lines, line)
	}
	warnCollations(s, table, t.Columns)
	return lines
}

// keyLines writes the keys and checks of a CREATE TABLE.
func keyLines(t model.Table) []string {
	var lines []string
	if pk := t.PrimaryKey; pk != nil {
		lines = append(lines, words(constraint(pk.Name), "PRIMARY KEY", clustered(pk.Clustered), columnList(pk.Columns)))
	}
	for _, u := range t.Uniques {
		lines = append(lines, words(constraint(u.Name), "UNIQUE", clustered(u.Clustered), columnList(u.Columns)))
	}
	for _, ck := range t.Checks {
		lines = append(lines, words(constraint(ck.Name), "CHECK ("+rewrite(ck.Expression)+")"))
	}
	return lines
}

// warnCollations warns once for a table whose columns have MySQL collations, which columnSQL
// leaves out.
func warnCollations(s *sqlscript.Script, table string, cols []model.Column) {
	n := 0
	for _, c := range cols {
		if isMySQLCollation(c.Collation) {
			n++
		}
	}
	switch {
	case n == 1:
		s.Warn(table, "a column has a MySQL collation, which SQL Server lacks; left out")
	case n > 1:
		s.Warn(table, "%d columns have MySQL collations, which SQL Server lacks; left out", n)
	}
}

// isMySQLCollation tells MySQL's collation names, which are lower case, from SQL Server's.
func isMySQLCollation(name string) bool {
	return name != "" && name == strings.ToLower(name)
}

func nullability(nullable bool) string {
	if nullable {
		return "NULL"
	}
	return "NOT NULL"
}

func columnSQL(c model.Column) (string, error) {
	if c.Computed != "" {
		return words(quoteName(c.Name), "AS ("+rewrite(c.Computed)+")",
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
		when(c.Collation != "" && !isMySQLCollation(c.Collation), "COLLATE "+c.Collation),
		identity,
		nullability(c.Nullable),
		when(c.Default != "", "DEFAULT ("+defaultSQL(c.Default, typ)+")"),
	), nil
}

// alterColumnSQL writes a column as ALTER COLUMN takes it: without its default, which is a
// constraint of its own that the script drops and adds apart from the column.
func alterColumnSQL(c model.Column) (string, error) {
	c.Default = ""
	return columnSQL(c)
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
	return rewrite(expr)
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
		if typ, _, ok := convert(yamlType); ok {
			return typ, nil
		}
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
	case "string", "binary":
		sqlName := stringName(name, word)
		if tooLong(sqlName, size) {
			return sqlName + "(max)", nil
		}
		return orDefault(sqlName, "(max)"), nil
	}
	return "", fmt.Errorf("unknown type %q", yamlType)
}

// stringName is SQL Server's variable-length type for a string or binary: nvarchar for Unicode
// text, varchar for 8-bit text, varbinary for bytes.
func stringName(name, word string) string {
	switch {
	case name == "binary":
		return "varbinary"
	case word == "8bit":
		return "varchar"
	}
	return "nvarchar"
}

// longest is the most a sized variable-length type holds; anything longer needs max.
var longest = map[string]int{"nvarchar": 4000, "varchar": 8000, "varbinary": 8000}

// tooLong reports whether a size is more than the sized type holds, as another engine allows.
func tooLong(sqlName, size string) bool {
	n, err := strconv.Atoi(size)
	return err == nil && n > longest[sqlName]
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
		warnConversion(&s, table, c)
		if !c.Nullable && c.Default == "" && c.Identity == nil && c.Computed == "" {
			s.Warn(table, "column %s is not null without a default, so adding it fails if the table has rows", c.Name)
		}
		s.Statement("ALTER TABLE %s ADD %s", table, line)
	}
	alterColumns(&s, t, p)
	for _, c := range p.SetDefaults {
		dropDefaultOf(&s, t, c.Name)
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
		addUnique(&s, t, u)
	}
	for _, ck := range p.AddChecks {
		addCheck(&s, t, ck)
	}
	// Foreign keys last, as one may need a unique constraint added above.
	for _, fk := range p.AddForeignKeys {
		addForeignKey(&s, t, fk)
	}
	for _, m := range manual {
		s.Manual(table, "%s", m)
	}
	return s.Result()
}

// columnChange is one column to change in place, with what uses it.
type columnChange struct {
	col  model.Column
	line string
	dep  diff.Dependents
}

// alterColumns changes the columns of the plan in place. SQL Server will not change a column that a
// key, index, check or default uses, so the script drops those first and makes them again after.
func alterColumns(s *sqlscript.Script, t model.Table, p diff.TablePlan) {
	changes := rebuildable(s, t, p)
	dropDependents(s, t, changes)
	for _, ch := range changes {
		s.Statement("ALTER TABLE %s ALTER COLUMN %s", qualified(t), ch.line)
	}
	restoreDependents(s, t, changes)
}

// rebuildable lists the column changes the script can make, and writes a manual line for each it
// cannot: a column in the primary key, used by a computed column or referenced by a foreign key
// stays with a person, as those reach into other tables.
func rebuildable(s *sqlscript.Script, t model.Table, p diff.TablePlan) []columnChange {
	var changes []columnChange
	for _, c := range p.AlterColumns {
		line, err := alterColumnSQL(c)
		if err != nil {
			s.Manual(qualified(t), "change column %s: %v", c.Name, err)
			continue
		}
		dep := p.Dependents[c.Name]
		if why := cannotRebuild(dep); why != "" {
			typ, _ := sqlType(c.Type)
			s.Manual(qualified(t), "change column %s to %s %s: %s", c.Name, typ, nullability(c.Nullable), why)
			continue
		}
		changes = append(changes, columnChange{c, line, dep})
	}
	return changes
}

// seen remembers keys, so an object that several columns use is dropped or made only once.
type seen map[string]bool

// first reports whether key is new, and remembers it.
func (m seen) first(key string) bool {
	if m[key] {
		return false
	}
	m[key] = true
	return true
}

// dropDependents drops what uses the changing columns: foreign keys, checks and unique constraints
// first, then indexes, then defaults.
func dropDependents(s *sqlscript.Script, t model.Table, changes []columnChange) {
	table := qualified(t)
	done := seen{}
	dropConstraint := func(n model.Name) {
		if done.first("c" + n.Name) {
			s.Statement("ALTER TABLE %s DROP CONSTRAINT %s", table, quoteName(n.Name))
		}
	}
	for _, ch := range changes {
		for _, fk := range ch.dep.ForeignKeys {
			dropConstraint(fk.Name)
		}
		for _, ck := range ch.dep.Checks {
			dropConstraint(ck.Name)
		}
		for _, u := range ch.dep.Uniques {
			dropConstraint(u.Name)
		}
		for _, ix := range ch.dep.Indexes {
			if done.first("i" + ix.Name) {
				s.Statement("DROP INDEX %s ON %s", quoteName(ix.Name), table)
			}
		}
		if ch.dep.Default != "" {
			dropDefaultOf(s, t, ch.col.Name)
		}
	}
}

// restoreDependents makes again what dropDependents dropped, in the reverse order, so each finds
// what it needs: defaults, indexes, unique constraints and checks, then foreign keys.
func restoreDependents(s *sqlscript.Script, t model.Table, changes []columnChange) {
	done := seen{}
	for _, ch := range changes {
		if ch.dep.RestoreDefault {
			typ, _ := sqlType(ch.col.Type)
			s.Statement("%s", words("ALTER TABLE", qualified(t), "ADD", constraint(ch.dep.DefaultName),
				"DEFAULT ("+defaultSQL(ch.dep.Default, typ)+")", "FOR", quoteName(ch.col.Name)))
		}
	}
	for _, ch := range changes {
		for _, ix := range ch.dep.Indexes {
			if done.first("i" + ix.Name) {
				s.Statement("%s", indexSQL(t, ix, ix.Name))
			}
		}
	}
	for _, ch := range changes {
		for _, u := range ch.dep.Uniques {
			if done.first("c" + u.Name.Name) {
				addUnique(s, t, u)
			}
		}
		for _, ck := range ch.dep.Checks {
			if done.first("c" + ck.Name.Name) {
				addCheck(s, t, ck)
			}
		}
	}
	for _, ch := range changes {
		for _, fk := range ch.dep.ForeignKeys {
			if done.first("c" + fk.Name.Name) {
				addForeignKey(s, t, fk)
			}
		}
	}
}

// cannotRebuild says why a changed column's dependents cannot be dropped and made again around the
// change, or returns nothing when they can.
func cannotRebuild(dep diff.Dependents) string {
	switch {
	case dep.PrimaryKey:
		return "it is in the primary key"
	case dep.Referenced:
		return "a foreign key references it"
	case len(dep.Computed) > 0:
		return "computed column " + strings.Join(dep.Computed, ", ") + " uses it"
	}
	for _, n := range dependentNames(dep) {
		if n == "" {
			return "something that uses it has a name only the live database knows; compare against the live database"
		}
	}
	return ""
}

// dependentNames lists the names of the keys, indexes and constraints that use a column.
func dependentNames(dep diff.Dependents) []string {
	var names []string
	for _, u := range dep.Uniques {
		names = append(names, u.Name.Name)
	}
	for _, ck := range dep.Checks {
		names = append(names, ck.Name.Name)
	}
	for _, fk := range dep.ForeignKeys {
		names = append(names, fk.Name.Name)
	}
	for _, ix := range dep.Indexes {
		names = append(names, ix.Name)
	}
	return names
}

// dropDefaultOf drops a column's default, looking up its name when the script runs.
func dropDefaultOf(s *sqlscript.Script, t model.Table, column string) {
	lookup := fmt.Sprintf(dropDefault, sqlString(qualified(t)), sqlString(column))
	s.Statement("EXEC(N'%s')", sqlString(lookup))
}

func addUnique(s *sqlscript.Script, t model.Table, u model.Key) {
	s.Statement("%s", words("ALTER TABLE", qualified(t), "ADD", constraint(u.Name), "UNIQUE", clustered(u.Clustered), columnList(u.Columns)))
}

// addCheck adds a check; a disabled one is added without checking the rows, then switched off.
func addCheck(s *sqlscript.Script, t model.Table, ck model.Check) {
	s.Statement("%s", words("ALTER TABLE", qualified(t), when(ck.Disabled, "WITH NOCHECK"), "ADD", constraint(ck.Name), "CHECK ("+rewrite(ck.Expression)+")"))
	if ck.Disabled {
		disable(s, t, "check", ck.Name, "added")
	}
}

func addForeignKey(s *sqlscript.Script, t model.Table, fk model.ForeignKey) {
	s.Statement("%s", fkSQL(t, fk))
	if fk.Disabled {
		disable(s, t, "foreign key", fk.Name, "added")
	}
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
