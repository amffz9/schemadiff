package sqlserver

import (
	"fmt"
	"strconv"
	"strings"
)

// columnType is a column's type as SQL Server's catalog stores it.
type columnType struct {
	// Name is the built-in type's name. For an alias type it is the type the alias is based on.
	Name string
	// MaxLength is the size in bytes, or -1 for max.
	MaxLength int
	Precision int
	Scale     int
	// Collation is empty for types that have none.
	Collation string
}

// nativePrefix marks a type that is written with SQL Server's own name.
const nativePrefix = "sqlserver:"

// yamlType returns how the YAML format spells a type: the portable type when SQL Server's type
// maps back to it exactly, and SQL Server's own type, marked with "sqlserver:", otherwise. A
// non-Unicode string adds the word "8bit".
func yamlType(t columnType) (string, error) {
	switch t.Name {
	case "int", "bigint", "smallint", "date":
		return t.Name, nil
	case "bit":
		return "bool", nil
	case "uniqueidentifier":
		return "uuid", nil
	case "float":
		// float(1) to float(24) is stored as real, so float is always float(53).
		return "float", nil
	case "decimal":
		return fmt.Sprintf("decimal(%d,%d)", t.Precision, t.Scale), nil
	case "time":
		return fmt.Sprintf("time(%d)", t.Scale), nil
	case "datetime2":
		return fmt.Sprintf("datetime(%d)", t.Scale), nil
	case "nvarchar":
		return "string(" + chars(t.MaxLength, 2) + ")", nil
	case "varchar":
		// Under a UTF-8 collation varchar holds Unicode, but its length counts bytes, not
		// characters, so it is not the portable string.
		if isUTF8(t.Collation) {
			return nativePrefix + "varchar(" + chars(t.MaxLength, 1) + ")", nil
		}
		return "string(" + chars(t.MaxLength, 1) + ") 8bit", nil
	case "varbinary":
		return "binary(" + chars(t.MaxLength, 1) + ")", nil

	case "tinyint", "real", "money", "smallmoney", "datetime", "smalldatetime", "text", "ntext",
		"image", "xml", "sql_variant", "hierarchyid", "geometry", "geography", "json", "sysname":
		return nativePrefix + t.Name, nil
	case "timestamp":
		// The catalog keeps the old name; rowversion is the current one.
		return nativePrefix + "rowversion", nil
	case "numeric":
		// The same as decimal on SQL Server, but kept apart so a snapshot gives back what it read.
		return fmt.Sprintf("%snumeric(%d,%d)", nativePrefix, t.Precision, t.Scale), nil
	case "datetimeoffset":
		return fmt.Sprintf("%sdatetimeoffset(%d)", nativePrefix, t.Scale), nil
	case "char":
		return nativePrefix + "char(" + chars(t.MaxLength, 1) + ")", nil
	case "nchar":
		return nativePrefix + "nchar(" + chars(t.MaxLength, 2) + ")", nil
	case "binary":
		return nativePrefix + "binary(" + chars(t.MaxLength, 1) + ")", nil
	case "vector":
		// Stored as an 8-byte header and 4 bytes per dimension. SQL Server 2025's float16
		// vectors (a preview) use 2 bytes and would be read wrong; the catalog column that
		// tells them apart does not exist before SQL Server 2025.
		return fmt.Sprintf("%svector(%d)", nativePrefix, (t.MaxLength-8)/4), nil
	}
	return "", fmt.Errorf("unknown SQL Server type %q", t.Name)
}

// chars turns a size in bytes into a length, given the bytes per character, or "max" for -1.
func chars(maxLength, bytesPerChar int) string {
	if maxLength == -1 {
		return "max"
	}
	return strconv.Itoa(maxLength / bytesPerChar)
}

// isUTF8 reports whether a collation stores varchar as UTF-8.
func isUTF8(collation string) bool {
	return strings.HasSuffix(strings.ToUpper(collation), "_UTF8")
}
