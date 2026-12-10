package mysql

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
	words = sqlscript.Words
	when  = sqlscript.If
)

// CreateScript returns the SQL that creates the tables in the current database: a CREATE TABLE
// for each, with its keys, checks and indexes, then every foreign key once all the tables exist.
// Warnings name what MySQL cannot hold and each choice it had to make.
func CreateScript(tables []model.Table) (string, []string) {
	var s sqlscript.Script
	warnSchemas(&s, tables)
	for _, t := range tables {
		table := tableLabel(t)
		for _, u := range t.Unsupported {
			s.Comment("%s: not created: %s", table, u)
		}
		lines := append(columnLines(&s, t), keyLines(&s, t)...)
		s.Statement("CREATE TABLE %s (\n    %s\n)", quote(t.Name), strings.Join(lines, ",\n    "))
		s.Blank()
	}
	for _, t := range tables {
		for _, fk := range t.ForeignKeys {
			if fk.Disabled {
				s.Warn(tableLabel(t), "MySQL cannot disable one foreign key; it is created enabled")
			}
			s.Statement("%s", fkSQL(t, fk))
		}
	}
	return s.Result()
}

// columnLines writes the column definitions of a CREATE TABLE. A column whose type MySQL lacks
// is written with the reason in a comment where its type would be, so the script fails there
// rather than make the table without it.
func columnLines(s *sqlscript.Script, t model.Table) []string {
	table := tableLabel(t)
	var lines []string
	for _, c := range t.Columns {
		line, err := columnSQL(c)
		if err != nil {
			s.Warn(table, "column %s: %v", c.Name, err)
			line = fmt.Sprintf("%s /* %v */", quote(c.Name), err)
		}
		warnConversion(s, table, c)
		if c.Collation != "" && c.Collation != strings.ToLower(c.Collation) {
			s.Warn(table, "column %s: collation %s is not a MySQL collation; left out", c.Name, c.Collation)
		}
		lines = append(lines, line)
	}
	return lines
}

// keyLines writes the keys, checks and indexes of a CREATE TABLE.
func keyLines(s *sqlscript.Script, t model.Table) []string {
	table := tableLabel(t)
	var lines []string
	if pk := t.PrimaryKey; pk != nil {
		lines = append(lines, "PRIMARY KEY "+columnList(pk.Columns))
	}
	for _, u := range t.Uniques {
		lines = append(lines, words(constraint(u.Name), "UNIQUE", columnList(u.Columns)))
	}
	for _, ck := range t.Checks {
		lines = append(lines, checkSQL(ck))
	}
	var leads []string
	for _, ix := range t.Indexes {
		if ix.Filter != "" {
			s.Warn(table, "index %s has a filter, which MySQL does not have; left out", ix.Name)
			continue
		}
		if len(ix.Include) > 0 {
			s.Warn(table, "index %s: MySQL has no included columns; created without them", ix.Name)
		}
		lines = append(lines, indexDef(ix))
		leads = append(leads, ix.Columns[0].Name)
	}
	if col, ok := unkeyedIdentity(t, leads); ok {
		s.Warn(table, "column %s: MySQL needs a key that starts with an AUTO_INCREMENT column; the script adds one", col)
		lines = append(lines, "KEY "+columnList([]string{col}))
	}
	return lines
}

// unkeyedIdentity finds an AUTO_INCREMENT column that no key or index starts with; MySQL refuses
// such a table. leads are the first columns of the indexes the script makes.
func unkeyedIdentity(t model.Table, leads []string) (string, bool) {
	for _, c := range t.Columns {
		if c.Identity == nil {
			continue
		}
		starts := append([]string(nil), leads...)
		if t.PrimaryKey != nil {
			starts = append(starts, t.PrimaryKey.Columns[0])
		}
		for _, u := range t.Uniques {
			starts = append(starts, u.Columns[0])
		}
		for _, name := range starts {
			if strings.EqualFold(name, c.Name) {
				return "", false
			}
		}
		return c.Name, true
	}
	return "", false
}

// warnSchemas warns once for each schema the tables come from, as MySQL has none, and for each
// table whose name another schema's table already has.
func warnSchemas(s *sqlscript.Script, tables []model.Table) {
	counts := map[string]int{}
	var order []string
	first := map[string]model.Table{}
	for _, t := range tables {
		if t.Schema == "" {
			continue
		}
		if other, ok := first[strings.ToLower(t.Name)]; ok {
			s.Warn(tableLabel(t), "%s has the same name in MySQL, so the script cannot create both", tableLabel(other))
		} else {
			first[strings.ToLower(t.Name)] = t
		}
		if counts[t.Schema] == 0 {
			order = append(order, t.Schema)
		}
		counts[t.Schema]++
	}
	for _, schema := range order {
		s.Warn("schema "+schema, "MySQL has no schemas; its %s created in the current database",
			pick(counts[schema], "table is", fmt.Sprintf("%d tables are", counts[schema])))
	}
}

// pick chooses the text for one or for any other number.
func pick(n int, one, other string) string {
	if n == 1 {
		return one
	}
	return other
}

// warnConversion warns when a column's type comes from another engine and loses something on
// the way, or keeps less of a second than it had.
func warnConversion(s *sqlscript.Script, table string, c model.Column) {
	if typ, note, ok := convert(c.Type); ok && note != "" {
		s.Warn(table, "column %s: %s becomes %s: %s", c.Name, c.Type, typ, note)
	}
	if m := typeRE.FindStringSubmatch(c.Type); m != nil && m[1] == "" && (m[2] == "time" || m[2] == "datetime") {
		if _, note := clampFraction(m[2], m[4]); note != "" {
			s.Warn(table, "column %s: %s", c.Name, note)
		}
	}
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
	return sqlscript.List(cols, quote)
}

// constraint names a constraint, unless its name was generated: MySQL then makes a new one.
func constraint(n model.Name) string {
	if n.Name == "" || n.Generated {
		return ""
	}
	return "CONSTRAINT " + quote(n.Name)
}

// checkSQL writes a check as CREATE TABLE and ALTER TABLE ADD take it.
func checkSQL(ck model.Check) string {
	return words(constraint(ck.Name), "CHECK ("+rewrite(ck.Expression)+")", when(ck.Disabled, "NOT ENFORCED"))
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
	mysqlCollation := c.Collation != "" && c.Collation == strings.ToLower(c.Collation)
	return columnLine(c, typ, words(typ, when(mysqlCollation, "COLLATE "+c.Collation))), nil
}

// columnLine writes a column's definition, with its type spelled out as given.
func columnLine(c model.Column, typ, spelled string) string {
	computed := ""
	if c.Computed != "" {
		stored := "VIRTUAL"
		if c.Persisted {
			stored = "STORED"
		}
		computed = "AS (" + rewrite(c.Computed) + ") " + stored
	}
	nullability := "NOT NULL"
	if c.Nullable {
		nullability = "NULL"
	}
	return words(quote(c.Name), spelled, computed, nullability,
		when(c.Identity != nil, "AUTO_INCREMENT"),
		when(c.Default != "" && c.Computed == "", "DEFAULT "+defaultSQL(c.Default, typ)))
}

var literal = regexp.MustCompile(`^('([^']|'')*'|-?[0-9.]+|null)$`)

// defaultSQL turns a default into MySQL's: now becomes CURRENT_TIMESTAMP at the column's
// precision, true and false become 1 and 0, and any other expression is put in brackets, as
// MySQL requires.
func defaultSQL(expr, typ string) string {
	e := rewrite(strings.TrimSpace(expr))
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
	if bracedUUID.MatchString(e) {
		// SQL Server takes a uuid with braces, which do not fit MySQL's char(36).
		return "'" + strings.Trim(e, "'{}") + "'"
	}
	if literal.MatchString(strings.ToLower(e)) || strings.HasPrefix(strings.ToUpper(e), "CURRENT_TIMESTAMP") {
		return e
	}
	return "(" + unwrap(e) + ")"
}

// bracedUUID matches a uuid literal written in braces.
var bracedUUID = regexp.MustCompile(`^'\{[0-9A-Fa-f-]{36}\}'$`)

// unwrap takes off the brackets around a whole expression, as SQL Server stores defaults such as
// ((0)) and (getdate()).
func unwrap(e string) string {
	for len(e) > 1 && e[0] == '(' && closingBracket(e) == len(e)-1 {
		e = strings.TrimSpace(e[1 : len(e)-1])
	}
	return e
}

// closingBracket finds the bracket that closes the one e starts with, outside string literals.
func closingBracket(e string) int {
	depth := 0
	inString := false
	for i := 0; i < len(e); i++ {
		switch c := e[i]; {
		case c == '\'':
			inString = !inString
		case inString:
		case c == '(':
			depth++
		case c == ')':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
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
		if typ, _, ok := convert(yamlType); ok {
			return typ, nil
		}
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
	case "time", "datetime":
		size, _ = clampFraction(name, size)
		return orDefault(name, ""), nil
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

// AlterScript writes the steps that bring an existing table in line, in an order where each
// finds what it needs: renames, new and changed columns, defaults, indexes, unique keys and
// checks, then foreign keys, then a -- manual: comment for each difference left to a person.
func AlterScript(t model.Table, p diff.TablePlan, manual []string) (string, []string) {
	var s sqlscript.Script
	renames(&s, t, p)
	addColumns(&s, t, p.AddColumns)
	modifyColumns(&s, t, p)
	setDefaults(&s, t, p.SetDefaults)
	addIndexes(&s, t, p)
	table := quote(t.Name)
	for _, u := range p.AddUniques {
		s.Statement("%s", words("ALTER TABLE", table, "ADD", constraint(u.Name), "UNIQUE", columnList(u.Columns)))
	}
	for _, ck := range p.AddChecks {
		s.Statement("ALTER TABLE %s ADD %s", table, checkSQL(ck))
	}
	// Foreign keys last, as one may need a unique key added above.
	for _, fk := range p.AddForeignKeys {
		if fk.Disabled {
			s.Warn(tableLabel(t), "MySQL cannot disable one foreign key; it is added enabled")
		}
		s.Statement("%s", fkSQL(t, fk))
	}
	for _, m := range manual {
		s.Manual(tableLabel(t), "%s", m)
	}
	return s.Result()
}

// renames renames columns, indexes and unique keys in place. MySQL cannot rename any other key
// or constraint, so those stay with a person.
func renames(s *sqlscript.Script, t model.Table, p diff.TablePlan) {
	table := quote(t.Name)
	for _, r := range p.Renames {
		s.Statement("ALTER TABLE %s RENAME COLUMN %s TO %s", table, quote(r[0]), quote(r[1]))
	}
	for _, r := range p.RenameObjects {
		switch r.Kind {
		case "index", "unique":
			s.Statement("ALTER TABLE %s RENAME INDEX %s TO %s", table, quote(r.From), quote(r.To))
		default:
			s.Manual(tableLabel(t), "rename %s %s to %s; MySQL cannot rename one in place", r.Kind, r.From, r.To)
		}
	}
}

// addColumns adds new columns.
func addColumns(s *sqlscript.Script, t model.Table, cols []model.Column) {
	label := tableLabel(t)
	for _, c := range cols {
		line, err := columnSQL(c)
		if err != nil {
			s.Warn(label, "column %s: %v", c.Name, err)
			s.Manual(label, "add column %s: %v", c.Name, err)
			continue
		}
		warnConversion(s, label, c)
		s.Statement("ALTER TABLE %s ADD COLUMN %s", quote(t.Name), line)
	}
}

// modifyColumns changes columns in place, where MySQL allows it given what uses them.
func modifyColumns(s *sqlscript.Script, t model.Table, p diff.TablePlan) {
	for _, c := range p.AlterColumns {
		line, err := modifySQL(c)
		if err == nil {
			err = cannotModify(p.Dependents[c.Name])
		}
		if err != nil {
			s.Manual(tableLabel(t), "change column %s: %v", c.Name, err)
			continue
		}
		s.Statement("ALTER TABLE %s MODIFY COLUMN %s", quote(t.Name), line)
	}
}

// setDefaults sets or drops each column's default.
func setDefaults(s *sqlscript.Script, t model.Table, cols []model.Column) {
	table := quote(t.Name)
	for _, c := range cols {
		if c.Default == "" {
			s.Statement("ALTER TABLE %s ALTER COLUMN %s DROP DEFAULT", table, quote(c.Name))
			continue
		}
		typ, _ := sqlType(c.Type)
		def := defaultSQL(c.Default, typ)
		if !strings.HasPrefix(def, "CURRENT_TIMESTAMP") {
			s.Statement("ALTER TABLE %s ALTER COLUMN %s SET DEFAULT %s", table, quote(c.Name), def)
			continue
		}
		// SET DEFAULT does not take the current time; restate the column, as it is now, with the
		// new default.
		line, err := modifySQL(c)
		if err != nil {
			s.Manual(tableLabel(t), "set the default of %s: %v", c.Name, err)
			continue
		}
		s.Statement("ALTER TABLE %s MODIFY COLUMN %s", table, line)
	}
}

// addIndexes adds new indexes and rebuilds changed ones. MySQL has no filtered index, so one
// with a filter stays with a person.
func addIndexes(s *sqlscript.Script, t model.Table, p diff.TablePlan) {
	table, label := quote(t.Name), tableLabel(t)
	for _, ix := range p.AddIndexes {
		if ix.Filter != "" {
			s.Manual(label, "index %s has a filter, which MySQL does not have", ix.Name)
			continue
		}
		s.Statement("ALTER TABLE %s ADD %s", table, indexDef(ix))
	}
	for _, ix := range p.ChangeIndexes {
		if ix.Filter != "" {
			s.Manual(label, "index %s has a filter, which MySQL does not have", ix.Name)
			continue
		}
		// In one statement, so a foreign key that needs the index is never left without one.
		s.Statement("ALTER TABLE %s DROP INDEX %s, ADD %s", table, quote(ix.Name), indexDef(ix))
	}
}

// cannotModify says why MODIFY COLUMN cannot change a column, given what uses it. MySQL keeps
// indexes, keys and checks through the change itself, but refuses to change a column on either end
// of a foreign key, and a computed column that uses it is for a person to look at.
func cannotModify(dep diff.Dependents) error {
	switch {
	case len(dep.ForeignKeys) > 0:
		return fmt.Errorf("a foreign key of the table uses it")
	case dep.Referenced:
		return fmt.Errorf("a foreign key references it")
	case len(dep.Computed) > 0:
		return fmt.Errorf("computed column %s uses it", strings.Join(dep.Computed, ", "))
	}
	return nil
}

// fkSQL writes the ALTER TABLE statement that adds a foreign key.
func fkSQL(t model.Table, fk model.ForeignKey) string {
	ref := quote(fk.RefTable)
	if fk.RefSchema != "" && t.Schema == "" {
		// A MySQL table that references another database. Tables from an engine with schemas
		// all land in one database, so a schema there names nothing.
		ref = quote(fk.RefSchema) + "." + ref
	}
	return words("ALTER TABLE", quote(t.Name), "ADD", constraint(fk.Name), "FOREIGN KEY", columnList(fk.Columns),
		"REFERENCES", ref, columnList(fk.RefColumns),
		referential("ON DELETE", fk.OnDelete), referential("ON UPDATE", fk.OnUpdate))
}

// referential writes a foreign key's ON DELETE or ON UPDATE clause, or nothing for no action.
func referential(clause, what string) string {
	return when(what != "" && what != "no action", clause+" "+strings.ToUpper(what))
}

// indexDef writes an index as CREATE TABLE and ALTER TABLE ADD take it.
func indexDef(ix model.Index) string {
	var cols []string
	for _, c := range ix.Columns {
		cols = append(cols, words(quote(c.Name), when(c.Descending, "DESC")))
	}
	name := ""
	if ix.Name != "" {
		name = quote(ix.Name)
	}
	return words(when(ix.Unique, "UNIQUE"), "INDEX", name, "("+strings.Join(cols, ", ")+")")
}

// WrapScript returns a database's script as it is: MySQL commits each statement as it runs, so
// it cannot be made all or nothing.
func WrapScript(script string) string {
	return script
}
