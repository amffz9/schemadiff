package sqlserver

import (
	"context"
	"fmt"
	"strings"
)

// catalogColumn is one column of a user table, as the catalog describes it.
type catalogColumn struct {
	Schema string
	Table  string
	Name   string
	Type   columnType
	// Alias is the alias type's schema-qualified name, such as dbo.Email, or empty.
	Alias    string
	Nullable bool
}

// quoteName quotes a name for use inside SQL text, as SQL Server's QUOTENAME does.
func quoteName(name string) string {
	return "[" + strings.ReplaceAll(name, "]", "]]") + "]"
}

// columnsQuery reads every column of every user table in one database. %[1]s is the quoted
// database name, so the query never has to switch databases.
const columnsQuery = `
SELECT s.name, o.name, c.name,
       CASE WHEN t.is_user_defined = 1 THEN COALESCE(bt.name, t.name) ELSE t.name END,
       CASE WHEN t.is_user_defined = 1 THEN ts.name + N'.' + t.name ELSE N'' END,
       c.max_length, c.precision, c.scale, COALESCE(c.collation_name, N''), c.is_nullable
FROM %[1]s.sys.columns c
JOIN %[1]s.sys.objects o ON o.object_id = c.object_id
JOIN %[1]s.sys.schemas s ON s.schema_id = o.schema_id
JOIN %[1]s.sys.types t ON t.user_type_id = c.user_type_id
JOIN %[1]s.sys.schemas ts ON ts.schema_id = t.schema_id
LEFT JOIN %[1]s.sys.types bt ON bt.user_type_id = t.system_type_id
WHERE o.type = 'U' AND o.is_ms_shipped = 0
ORDER BY s.name, o.name, c.column_id`

// readColumns reads every column of every user table in a database, in table order.
func (c *Conn) readColumns(ctx context.Context, database string) ([]catalogColumn, error) {
	rows, err := c.db.QueryContext(ctx, fmt.Sprintf(columnsQuery, quoteName(database)))
	if err != nil {
		return nil, fmt.Errorf("reading columns of %s: %w", database, err)
	}
	defer rows.Close()

	var cols []catalogColumn
	for rows.Next() {
		var col catalogColumn
		var maxLength int16
		var precision, scale uint8
		err := rows.Scan(&col.Schema, &col.Table, &col.Name, &col.Type.Name, &col.Alias,
			&maxLength, &precision, &scale, &col.Type.Collation, &col.Nullable)
		if err != nil {
			return nil, fmt.Errorf("reading columns of %s: %w", database, err)
		}
		col.Type.MaxLength, col.Type.Precision, col.Type.Scale = int(maxLength), int(precision), int(scale)
		cols = append(cols, col)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading columns of %s: %w", database, err)
	}
	return cols, nil
}
