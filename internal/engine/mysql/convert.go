package mysql

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/amffz9/schemadiff/internal/sqlscript"
)

// conversion is how a type native to another engine is written for MySQL.
type conversion struct {
	// sqlType is the type to write. %s stands for the native type's size, or unsized when the
	// native type has none; a size of max becomes max instead.
	sqlType string
	unsized string
	max     string
	// note says what the conversion loses, for a warning; empty when the new type holds every
	// value the old one held and checks the same.
	note string
}

// fromSQLServer maps SQL Server's own types to MySQL types. Types missing here have no MySQL
// equivalent.
var fromSQLServer = map[string]conversion{
	// SQL Server's datetime keeps time to a three-hundredth of a second.
	"datetime":      {sqlType: "datetime(3)"},
	"smalldatetime": {sqlType: "datetime"},
	"tinyint":       {sqlType: "tinyint unsigned"},
	"money":         {sqlType: "decimal(19,4)"},
	"smallmoney":    {sqlType: "decimal(10,4)"},
	"real":          {sqlType: "float"},
	// Unicode in MySQL holds whatever an 8-bit SQL Server code page held.
	"char":      {sqlType: "char(%s)", unsized: "1"},
	"nchar":     {sqlType: "char(%s)", unsized: "1"},
	"varchar":   {sqlType: "varchar(%s)", unsized: "1", max: "longtext"},
	"text":      {sqlType: "longtext"},
	"ntext":     {sqlType: "longtext"},
	"binary":    {sqlType: "binary(%s)", unsized: "1"},
	"image":     {sqlType: "longblob"},
	"json":      {sqlType: "json"},
	"xml":       {sqlType: "longtext", note: "MySQL does not check that the text is XML"},
	"geometry":  {sqlType: "geometry", note: "spatial values carry over, but the two engines' spatial functions and reference systems differ"},
	"geography": {sqlType: "geometry", note: "MySQL's geometry treats the earth as flat, where geography measures on its surface"},
	"rowversion": {sqlType: "binary(8)",
		note: "MySQL does not change it when the row changes; the script keeps the column for its values"},
}

// sqlServerFuncs renames SQL Server functions MySQL lacks to the MySQL function that does the
// same, for expressions written on SQL Server.
var sqlServerFuncs = map[string]string{
	"newid":          "uuid",
	"getdate":        "now",
	"sysdatetime":    "now",
	"getutcdate":     "utc_timestamp",
	"sysutcdatetime": "utc_timestamp",
	"len":            "char_length",
	"datalength":     "length",
	"isjson":         "json_valid",
	"charindex":      "locate",
}

// rewrite turns an expression SQL Server wrote, in a check, default or computed column, into one
// MySQL reads. An expression written for MySQL comes through unchanged.
func rewrite(expr string) string {
	return sqlscript.Expr(convertCalls(expr), quote, sqlServerFuncs)
}

// convertStart finds the start of SQL Server's CONVERT(type, value), whose arguments come in the
// other order from MySQL's own CONVERT.
var convertStart = regexp.MustCompile(`(?i)\bconvert\(\s*\[?([a-z0-9_]+)\]?\s*(\(\s*[0-9]+\s*(?:,\s*[0-9]+\s*)?\))?\s*,`)

// castTypes are the MySQL CAST types for SQL Server types. A type missing here leaves its
// CONVERT as it is.
var castTypes = map[string]string{
	"datetime2": "datetime", "datetime": "datetime", "smalldatetime": "datetime", "date": "date",
	"time": "time", "int": "signed", "bigint": "signed", "smallint": "signed", "tinyint": "unsigned",
	"decimal": "decimal", "numeric": "decimal", "varchar": "char", "nvarchar": "char",
	"char": "char", "nchar": "char", "float": "double", "real": "float",
}

// convertCalls rewrites each CONVERT(type, value) as CAST(value AS type), MySQL's spelling.
// A CONVERT with a style, or whose type MySQL cannot cast to, is left as it is.
func convertCalls(expr string) string {
	var b strings.Builder
	for {
		m := convertStart.FindStringSubmatchIndex(expr)
		if m == nil {
			return b.String() + expr
		}
		open := strings.IndexByte(expr[m[0]:], '(') + m[0]
		end := closingBracket(expr[open:]) + open
		cast, ok := castTypes[strings.ToLower(expr[m[2]:m[3]])]
		value := expr[m[1]:max(end, m[1])]
		if end < open || !ok || topLevelComma(value) {
			b.WriteString(expr[:m[1]])
			expr = expr[m[1]:]
			continue
		}
		size := ""
		if m[4] >= 0 && cast != "signed" && cast != "unsigned" && cast != "double" && cast != "float" {
			size = strings.ReplaceAll(expr[m[4]:m[5]], " ", "")
			if cast == "datetime" || cast == "time" {
				inner, _ := clampFraction(cast, strings.Trim(size, "()"))
				size = "(" + inner + ")"
			}
		}
		b.WriteString(expr[:m[0]] + "CAST(" + strings.TrimSpace(value) + " AS " + cast + size + ")")
		expr = expr[end+1:]
	}
}

// topLevelComma reports whether an argument list holds a comma outside brackets and strings.
func topLevelComma(args string) bool {
	depth := 0
	inString := false
	for i := 0; i < len(args); i++ {
		switch c := args[i]; {
		case c == '\'':
			inString = !inString
		case inString:
		case c == '(':
			depth++
		case c == ')':
			depth--
		case c == ',' && depth == 0:
			return true
		}
	}
	return false
}

// nativeRE splits another engine's type, such as sqlserver:nchar(10), into its name and size.
var nativeRE = regexp.MustCompile(`^[a-z]+:([a-z_0-9]+)(?:\(([0-9a-z, ]*)\))?$`)

// convert finds the MySQL type for a SQL Server type, and what the conversion loses.
func convert(yamlType string) (sqlType, note string, ok bool) {
	m := nativeRE.FindStringSubmatch(yamlType)
	if m == nil || !strings.HasPrefix(yamlType, "sqlserver:") {
		return "", "", false
	}
	c, ok := fromSQLServer[m[1]]
	if !ok {
		return "", "", false
	}
	size := m[2]
	switch {
	case size == "max" && c.max != "":
		return c.max, c.note, true
	case size == "":
		size = c.unsized
	}
	return strings.ReplaceAll(c.sqlType, "%s", size), c.note, true
}

// maxFraction is the most digits of a second MySQL keeps in a time or datetime.
const maxFraction = 6

// clampFraction lowers a time or datetime precision MySQL cannot hold, such as SQL Server's 7
// digits, to the most it can, and says so.
func clampFraction(name, size string) (string, string) {
	if n, err := strconv.Atoi(size); err == nil && n > maxFraction {
		return strconv.Itoa(maxFraction), fmt.Sprintf("%s(%d) keeps %d digits of a second on MySQL", name, n, maxFraction)
	}
	return size, ""
}
