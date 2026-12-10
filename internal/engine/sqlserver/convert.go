package sqlserver

import (
	"regexp"
	"strings"

	"github.com/amffz9/schemadiff/internal/sqlscript"
)

// conversion is how a type native to another engine is written for SQL Server.
type conversion struct {
	// sqlType is the type to write. %s stands for the native type's size, or unsized when the
	// native type has none.
	sqlType string
	unsized string
	// note says what the conversion loses, for a warning; empty when the new type holds every
	// value the old one held and checks the same.
	note string
}

// fromMySQL maps MySQL's own types to SQL Server types, keyed by name and, where it matters,
// unsigned. Types missing here have no SQL Server equivalent.
var fromMySQL = map[string]conversion{
	"tinyint":            {sqlType: "smallint"},
	"tinyint unsigned":   {sqlType: "tinyint"},
	"smallint unsigned":  {sqlType: "int"},
	"mediumint":          {sqlType: "int"},
	"mediumint unsigned": {sqlType: "int"},
	"int unsigned":       {sqlType: "bigint"},
	"bigint unsigned":    {sqlType: "decimal(20,0)"},
	"float":              {sqlType: "real"},
	// MySQL hands char values back without the padding, as nvarchar does, and lets a char
	// column reference a varchar one, which SQL Server refuses between nchar and nvarchar.
	"char":       {sqlType: "nvarchar(%s)", unsized: "1"},
	"binary":     {sqlType: "binary(%s)", unsized: "1"},
	"tinytext":   {sqlType: "nvarchar(255)"},
	"text":       {sqlType: "nvarchar(max)"},
	"mediumtext": {sqlType: "nvarchar(max)"},
	"tinyblob":   {sqlType: "varbinary(255)"},
	"blob":       {sqlType: "varbinary(max)"},
	"mediumblob": {sqlType: "varbinary(max)"},
	"year":       {sqlType: "smallint"},
	"timestamp": {sqlType: "datetime2(%s)", unsized: "0",
		note: "MySQL converts a timestamp to and from the session's time zone; datetime2 keeps it as written"},
	"json": {sqlType: "nvarchar(max)", note: "SQL Server does not check that the text is JSON"},
	// MySQL's spatial types are all kinds of SQL Server's geometry.
	"geometry":        {sqlType: "geometry", note: "spatial values carry over, but the two engines' spatial functions and reference systems differ"},
	"point":           {sqlType: "geometry", note: "spatial values carry over, but the two engines' spatial functions and reference systems differ"},
	"linestring":      {sqlType: "geometry", note: "spatial values carry over, but the two engines' spatial functions and reference systems differ"},
	"polygon":         {sqlType: "geometry", note: "spatial values carry over, but the two engines' spatial functions and reference systems differ"},
	"multipoint":      {sqlType: "geometry", note: "spatial values carry over, but the two engines' spatial functions and reference systems differ"},
	"multilinestring": {sqlType: "geometry", note: "spatial values carry over, but the two engines' spatial functions and reference systems differ"},
	"multipolygon":    {sqlType: "geometry", note: "spatial values carry over, but the two engines' spatial functions and reference systems differ"},
	"geomcollection":  {sqlType: "geometry", note: "spatial values carry over, but the two engines' spatial functions and reference systems differ"},
}

// mysqlFuncs renames MySQL functions SQL Server lacks to the SQL Server function that does the
// same, for expressions written on MySQL. json_valid answers true or false, which SQL Server's
// ISJSON spells as 1 or 0, so it becomes a comparison.
var mysqlFuncs = map[string]string{
	"uuid":          "newid",
	"json_valid":    "1 = ISJSON",
	"ifnull":        "isnull",
	"char_length":   "len",
	"length":        "datalength",
	"now":           "getdate",
	"utc_timestamp": "getutcdate",
	"locate":        "charindex",
}

// rewrite turns an expression MySQL wrote, in a check, default or computed column, into one SQL
// Server reads. An expression written for SQL Server comes through unchanged.
func rewrite(expr string) string {
	return sqlscript.Expr(expr, quoteName, mysqlFuncs)
}

// nativeRE splits another engine's type, such as mysql:int unsigned or mysql:timestamp(3), into
// its name, size and following words.
var nativeRE = regexp.MustCompile(`^[a-z]+:([a-z_0-9]+)(?:\(([0-9, ]*)\))?((?: [a-z]+)*)$`)

// convert finds the SQL Server type for a MySQL type, and what the conversion loses.
func convert(yamlType string) (sqlType, note string, ok bool) {
	m := nativeRE.FindStringSubmatch(yamlType)
	if m == nil || !strings.HasPrefix(yamlType, "mysql:") {
		return "", "", false
	}
	name, size, words := m[1], m[2], m[3]
	key := name
	if strings.Contains(words, "unsigned") {
		key += " unsigned"
	}
	c, ok := fromMySQL[key]
	if name == "bit" && (size == "" || size == "1") {
		// One bit holds what SQL Server's bit holds; wider bit fields have no equivalent.
		c, ok = conversion{sqlType: "bit"}, true
	}
	if !ok {
		return "", "", false
	}
	if size == "" {
		size = c.unsized
	}
	return strings.ReplaceAll(c.sqlType, "%s", size), c.note, true
}
