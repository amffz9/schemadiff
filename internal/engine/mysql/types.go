package mysql

import (
	"context"
	"fmt"
	"strings"
)

// columnType is a column's type as information_schema.COLUMNS describes it.
type columnType struct {
	// DataType is the bare type name, such as varchar; ColumnType is the full one, such as
	// varchar(50) or int unsigned.
	DataType   string
	ColumnType string
	Precision  int
	Scale      int
	// DatetimePrecision is the fractional seconds of a time, datetime or timestamp.
	DatetimePrecision int
	// CharLength is the length in characters of a string type.
	CharLength int64
	// Charset is empty for types that have none.
	Charset string
}

const nativePrefix = "mysql:"

// yamlType returns how the YAML format spells a type: the portable type when MySQL's type maps
// back to it exactly, and MySQL's own type, marked with "mysql:", otherwise.
func yamlType(t columnType) (string, error) {
	full := strings.ToLower(t.ColumnType)
	unsigned := strings.Contains(full, "unsigned") || strings.Contains(full, "zerofill")
	native := nativePrefix + full
	switch t.DataType {
	case "int", "bigint", "smallint":
		if unsigned {
			return native, nil
		}
		return t.DataType, nil
	case "tinyint":
		// MySQL 8 drops display widths except tinyint(1), which is how it spells a boolean.
		if full == "tinyint(1)" {
			return "bool", nil
		}
		return native, nil
	case "decimal":
		if unsigned {
			return native, nil
		}
		return fmt.Sprintf("decimal(%d,%d)", t.Precision, t.Scale), nil
	case "double":
		if unsigned {
			return native, nil
		}
		return "float", nil
	case "varchar":
		return stringType(fmt.Sprint(t.CharLength), t.Charset), nil
	case "longtext":
		return stringType("max", t.Charset), nil
	case "varbinary":
		return fmt.Sprintf("binary(%d)", t.CharLength), nil
	case "longblob":
		return "binary(max)", nil
	case "date":
		return "date", nil
	case "time":
		return fmt.Sprintf("time(%d)", t.DatetimePrecision), nil
	case "datetime":
		return fmt.Sprintf("datetime(%d)", t.DatetimePrecision), nil
	case "mediumint", "float", "char", "text", "tinytext", "mediumtext", "binary", "blob", "tinyblob",
		"mediumblob", "timestamp", "year", "json", "enum", "set", "bit", "geometry", "point",
		"linestring", "polygon", "multipoint", "multilinestring", "multipolygon", "geomcollection",
		"vector":
		return native, nil
	}
	return "", fmt.Errorf("unknown MySQL type %q", t.ColumnType)
}

// stringType spells a string of the given length: Unicode under utf8mb4 or utf8mb3, 8bit under
// any other character set.
func stringType(length, charset string) string {
	if strings.HasPrefix(charset, "utf8") {
		return "string(" + length + ")"
	}
	return "string(" + length + ") 8bit"
}

// catalogColumn is one column of a table, as information_schema describes it.
type catalogColumn struct {
	Table    string
	Name     string
	Type     columnType
	Nullable bool
}

const columnsQuery = `
SELECT TABLE_NAME, COLUMN_NAME, DATA_TYPE, COLUMN_TYPE,
       COALESCE(NUMERIC_PRECISION, 0), COALESCE(NUMERIC_SCALE, 0), COALESCE(DATETIME_PRECISION, 0),
       COALESCE(CHARACTER_MAXIMUM_LENGTH, 0), COALESCE(CHARACTER_SET_NAME, ''), IS_NULLABLE = 'YES'
FROM information_schema.COLUMNS
WHERE TABLE_SCHEMA = ?
ORDER BY TABLE_NAME, ORDINAL_POSITION`

// readColumns reads every column of every table in one database, in table order.
func (c *Conn) readColumns(ctx context.Context, database string) ([]catalogColumn, error) {
	rows, err := c.db.QueryContext(ctx, columnsQuery, database)
	if err != nil {
		return nil, fmt.Errorf("reading columns of %s: %w", database, err)
	}
	defer rows.Close()
	var cols []catalogColumn
	for rows.Next() {
		var col catalogColumn
		t := &col.Type
		if err := rows.Scan(&col.Table, &col.Name, &t.DataType, &t.ColumnType, &t.Precision, &t.Scale,
			&t.DatetimePrecision, &t.CharLength, &t.Charset, &col.Nullable); err != nil {
			return nil, fmt.Errorf("reading columns of %s: %w", database, err)
		}
		cols = append(cols, col)
	}
	return cols, rows.Err()
}
