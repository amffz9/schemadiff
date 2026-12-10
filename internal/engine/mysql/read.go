package mysql

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/amffz9/schemadiff/internal/model"
)

// MySQL has no schemas inside a database, so every table's Schema is empty and a foreign key to
// another database names that database as its RefSchema.

const tablesQuery = `
SELECT t.TABLE_NAME, COALESCE(t.ENGINE, ''), COALESCE(t.CREATE_OPTIONS, ''), s.DEFAULT_COLLATION_NAME
FROM information_schema.TABLES t
JOIN information_schema.SCHEMATA s ON s.SCHEMA_NAME = t.TABLE_SCHEMA
WHERE t.TABLE_SCHEMA = ? AND t.TABLE_TYPE = 'BASE TABLE'
ORDER BY t.TABLE_NAME`

const columnDetailsQuery = `
SELECT TABLE_NAME, COLUMN_NAME, COLUMN_DEFAULT, EXTRA, COALESCE(GENERATION_EXPRESSION, ''),
       COALESCE(COLLATION_NAME, '')
FROM information_schema.COLUMNS
WHERE TABLE_SCHEMA = ?
ORDER BY TABLE_NAME, ORDINAL_POSITION`

const indexesQuery = `
SELECT TABLE_NAME, INDEX_NAME, NON_UNIQUE, COALESCE(COLUMN_NAME, ''), COALESCE(COLLATION, 'A'),
       SUB_PART IS NOT NULL, INDEX_TYPE, IS_VISIBLE
FROM information_schema.STATISTICS
WHERE TABLE_SCHEMA = ?
ORDER BY TABLE_NAME, INDEX_NAME, SEQ_IN_INDEX`

const foreignKeysQuery = `
SELECT k.TABLE_NAME, k.CONSTRAINT_NAME, k.COLUMN_NAME, k.REFERENCED_TABLE_SCHEMA,
       k.REFERENCED_TABLE_NAME, k.REFERENCED_COLUMN_NAME, r.DELETE_RULE, r.UPDATE_RULE
FROM information_schema.KEY_COLUMN_USAGE k
JOIN information_schema.REFERENTIAL_CONSTRAINTS r
  ON r.CONSTRAINT_SCHEMA = k.CONSTRAINT_SCHEMA AND r.CONSTRAINT_NAME = k.CONSTRAINT_NAME
 AND r.TABLE_NAME = k.TABLE_NAME
WHERE k.TABLE_SCHEMA = ? AND k.REFERENCED_TABLE_NAME IS NOT NULL
ORDER BY k.TABLE_NAME, k.CONSTRAINT_NAME, k.ORDINAL_POSITION`

const checksQuery = `
SELECT t.TABLE_NAME, c.CONSTRAINT_NAME, c.CHECK_CLAUSE, t.ENFORCED
FROM information_schema.CHECK_CONSTRAINTS c
JOIN information_schema.TABLE_CONSTRAINTS t
  ON t.CONSTRAINT_SCHEMA = c.CONSTRAINT_SCHEMA AND t.CONSTRAINT_NAME = c.CONSTRAINT_NAME
 AND t.CONSTRAINT_TYPE = 'CHECK'
WHERE c.CONSTRAINT_SCHEMA = ?
ORDER BY t.TABLE_NAME, c.CONSTRAINT_NAME`

// ReadDatabase reads the structure of one database.
func (c *Conn) ReadDatabase(ctx context.Context, database string) (model.Database, error) {
	db := model.Database{Name: database}
	tables := map[string]*model.Table{}
	var order []string
	var defaultCollation string

	err := c.each(ctx, tablesQuery, database, func(rows *sql.Rows) error {
		var name, engine, options string
		if err := rows.Scan(&name, &engine, &options, &defaultCollation); err != nil {
			return err
		}
		t := &model.Table{Name: name}
		if engine != "InnoDB" {
			t.Unsupported = append(t.Unsupported, "storage engine "+engine)
		}
		if strings.Contains(options, "partitioned") {
			t.Unsupported = append(t.Unsupported, "partitioned table")
		}
		tables[name] = t
		order = append(order, name)
		return nil
	})
	if err != nil {
		return db, fmt.Errorf("reading tables of %s: %w", database, err)
	}

	cols, err := c.readColumns(ctx, database)
	if err != nil {
		return db, err
	}
	i := 0
	err = c.each(ctx, columnDetailsQuery, database, func(rows *sql.Rows) error {
		var table, name, extra, generated, collation string
		var def sql.NullString
		if err := rows.Scan(&table, &name, &def, &extra, &generated, &collation); err != nil {
			return err
		}
		if i >= len(cols) || cols[i].Table != table || cols[i].Name != name {
			return fmt.Errorf("the columns of %s changed while they were read", table)
		}
		cc := cols[i]
		i++
		t := tables[table]
		if t == nil {
			return nil // a view's column
		}
		typ, err := yamlType(cc.Type)
		if err != nil {
			return fmt.Errorf("%s.%s: %w", table, name, err)
		}
		col := model.Column{Name: name, Type: typ, Nullable: cc.Nullable}
		extra = strings.ToLower(extra)
		if strings.Contains(extra, "auto_increment") {
			col.Identity = &model.Identity{Seed: "1", Increment: "1"}
		}
		if strings.Contains(extra, "generated") && generated != "" && !strings.Contains(extra, "default_generated") {
			col.Computed = checkClause(generated)
			col.Persisted = strings.Contains(extra, "stored")
		} else if def.Valid {
			col.Default = defaultExpr(def.String, cc.Type.DataType, strings.Contains(extra, "default_generated"))
		}
		if strings.Contains(extra, "on update") {
			t.Unsupported = append(t.Unsupported, "column "+name+": "+extra[strings.Index(extra, "on update"):])
		}
		if collation != "" && collation != defaultCollation {
			col.Collation = collation
		}
		col.NativeCollation = collation
		t.Columns = append(t.Columns, col)
		return nil
	})
	if err != nil {
		return db, fmt.Errorf("reading columns of %s: %w", database, err)
	}

	if err := c.readIndexes(ctx, database, tables); err != nil {
		return db, fmt.Errorf("reading indexes of %s: %w", database, err)
	}
	if err := c.readForeignKeys(ctx, database, tables); err != nil {
		return db, fmt.Errorf("reading foreign keys of %s: %w", database, err)
	}
	err = c.each(ctx, checksQuery, database, func(rows *sql.Rows) error {
		var table, name, clause, enforced string
		if err := rows.Scan(&table, &name, &clause, &enforced); err != nil {
			return err
		}
		if t := tables[table]; t != nil {
			t.Checks = append(t.Checks, model.Check{
				Name:       model.Name{Name: name, Generated: generatedName(name, table+"_chk_")},
				Expression: checkClause(clause),
				Disabled:   enforced == "NO",
			})
		}
		return nil
	})
	if err != nil {
		return db, fmt.Errorf("reading checks of %s: %w", database, err)
	}

	for _, name := range order {
		db.Tables = append(db.Tables, *tables[name])
	}
	return db, nil
}

func (c *Conn) each(ctx context.Context, query, database string, fn func(*sql.Rows) error) error {
	rows, err := c.db.QueryContext(ctx, query, database)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := fn(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

func (c *Conn) readIndexes(ctx context.Context, database string, tables map[string]*model.Table) error {
	type index struct {
		table, name string
		unique      bool
		columns     []model.IndexColumn
		unsupported string
	}
	var all []*index
	byKey := map[string]*index{}
	err := c.each(ctx, indexesQuery, database, func(rows *sql.Rows) error {
		var table, name, column, collation, kind, visible string
		var nonUnique, prefix bool
		if err := rows.Scan(&table, &name, &nonUnique, &column, &collation, &prefix, &kind, &visible); err != nil {
			return err
		}
		ix := byKey[table+"\x00"+name]
		if ix == nil {
			ix = &index{table: table, name: name, unique: !nonUnique}
			byKey[table+"\x00"+name] = ix
			all = append(all, ix)
		}
		switch {
		case kind != "BTREE":
			ix.unsupported = strings.ToLower(kind) + " index " + name
		case visible == "NO":
			ix.unsupported = "invisible index " + name
		case column == "":
			ix.unsupported = "functional index " + name
		case prefix:
			ix.unsupported = "prefix index " + name
		}
		ix.columns = append(ix.columns, model.IndexColumn{Name: column, Descending: collation == "D"})
		return nil
	})
	if err != nil {
		return err
	}
	for _, ix := range all {
		t := tables[ix.table]
		if t == nil {
			continue
		}
		var names []string
		for _, c := range ix.columns {
			names = append(names, c.Name)
		}
		descending := false
		for _, c := range ix.columns {
			descending = descending || c.Descending
		}
		switch {
		case ix.unsupported != "":
			t.Unsupported = append(t.Unsupported, ix.unsupported)
		case ix.name == "PRIMARY":
			// InnoDB stores the table in primary key order, so the key is always clustered.
			t.PrimaryKey = &model.Key{Name: model.Name{Name: "PRIMARY", Generated: true}, Columns: names, Clustered: true}
		case ix.unique && !descending:
			// A unique constraint and a unique index are the same thing in MySQL. Without a name
			// MySQL names it after its first column.
			t.Uniques = append(t.Uniques, model.Key{
				Name:    model.Name{Name: ix.name, Generated: generatedName(ix.name, names[0])},
				Columns: names,
			})
		default:
			t.Indexes = append(t.Indexes, model.Index{Name: ix.name, Columns: ix.columns, Unique: ix.unique})
		}
	}
	for _, t := range tables {
		sort.Slice(t.Uniques, func(i, j int) bool {
			return strings.Join(t.Uniques[i].Columns, ",") < strings.Join(t.Uniques[j].Columns, ",")
		})
		sort.Strings(t.Unsupported)
	}
	return nil
}

func (c *Conn) readForeignKeys(ctx context.Context, database string, tables map[string]*model.Table) error {
	var last *model.ForeignKey
	var lastTable string
	err := c.each(ctx, foreignKeysQuery, database, func(rows *sql.Rows) error {
		var table, name, column, refSchema, refTable, refColumn, onDelete, onUpdate string
		if err := rows.Scan(&table, &name, &column, &refSchema, &refTable, &refColumn, &onDelete, &onUpdate); err != nil {
			return err
		}
		t := tables[table]
		if t == nil {
			return nil
		}
		if last == nil || lastTable != table || last.Name.Name != name {
			if refSchema == database {
				refSchema = ""
			}
			t.ForeignKeys = append(t.ForeignKeys, model.ForeignKey{
				Name:      model.Name{Name: name, Generated: generatedName(name, table+"_ibfk_")},
				RefSchema: refSchema, RefTable: refTable,
				OnDelete: action(onDelete), OnUpdate: action(onUpdate),
			})
			last, lastTable = &t.ForeignKeys[len(t.ForeignKeys)-1], table
		}
		last.Columns = append(last.Columns, column)
		last.RefColumns = append(last.RefColumns, refColumn)
		return nil
	})
	if err != nil {
		return err
	}
	for _, t := range tables {
		sort.SliceStable(t.ForeignKeys, func(i, j int) bool {
			return strings.Join(t.ForeignKeys[i].Columns, ",") < strings.Join(t.ForeignKeys[j].Columns, ",")
		})
	}
	return nil
}

// action spells a foreign key action as the model does. InnoDB treats RESTRICT as NO ACTION.
func action(rule string) string {
	rule = strings.ToLower(rule)
	if rule == "restrict" {
		return "no action"
	}
	return rule
}

// generatedName reports whether MySQL made the name up: it starts with prefix followed by a
// number, or, for a unique key, it is the first column's name, perhaps with _2 and so on.
func generatedName(name, prefix string) bool {
	rest, ok := strings.CutPrefix(name, prefix)
	if !ok {
		return false
	}
	if strings.HasSuffix(prefix, "_") {
		return isNumber(rest)
	}
	return rest == "" || (strings.HasPrefix(rest, "_") && isNumber(rest[1:]))
}

func isNumber(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}

// quotedTypes are the types whose literal defaults information_schema shows without quotes.
var quotedTypes = map[string]bool{
	"char": true, "varchar": true, "tinytext": true, "text": true, "mediumtext": true, "longtext": true,
	"enum": true, "set": true, "date": true, "time": true, "datetime": true, "timestamp": true, "year": false,
	"binary": true, "varbinary": true,
}

// defaultExpr turns information_schema's COLUMN_DEFAULT into an expression: a literal string is
// quoted again, and an expression default stays as it is.
func defaultExpr(def, dataType string, expression bool) string {
	if expression {
		return checkClause(def)
	}
	if quotedTypes[dataType] {
		return "'" + strings.ReplaceAll(def, "'", "''") + "'"
	}
	return def
}

var (
	backticked = regexp.MustCompile("`([^`]*)`")
	introducer = regexp.MustCompile(`_(utf8mb4|utf8mb3|utf8|latin1|ascii|binary)'`)
)

// checkClause makes an expression as MySQL stores it easier to read: no backticks around names
// and no character set before string literals.
func checkClause(s string) string {
	s = strings.ReplaceAll(s, `\'`, `'`)
	s = backticked.ReplaceAllString(s, "$1")
	return introducer.ReplaceAllString(s, "'")
}
