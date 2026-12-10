package sqlserver

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"

	"github.com/amffz9/schemadiff/internal/model"
)

// The catalog queries below read one database each. %[1]s is the quoted database name, so a
// query never has to switch databases. They use only catalog columns that SQL Server 2016 has.

const tablesQuery = `
SELECT t.object_id, s.name, t.name, t.temporal_type, t.is_memory_optimized, t.is_filetable, t.is_external
FROM %[1]s.sys.tables t
JOIN %[1]s.sys.schemas s ON s.schema_id = t.schema_id
WHERE t.is_ms_shipped = 0`

const columnsQuery = `
SELECT c.object_id, c.name,
       CASE WHEN t.is_user_defined = 1 THEN COALESCE(bt.name, t.name) ELSE t.name END,
       CASE WHEN t.is_user_defined = 1 THEN ts.name + N'.' + t.name ELSE N'' END,
       c.max_length, c.precision, c.scale, COALESCE(c.collation_name, N''), c.is_nullable,
       c.is_identity,
       COALESCE(CAST(ic.seed_value AS nvarchar(40)), N''),
       COALESCE(CAST(ic.increment_value AS nvarchar(40)), N''),
       COALESCE(cc.definition, N''), CAST(COALESCE(cc.is_persisted, 0) AS bit),
       COALESCE(dc.definition, N''), COALESCE(dc.name, N''), CAST(COALESCE(dc.is_system_named, 0) AS bit),
       c.is_sparse, c.is_column_set, c.is_masked, c.is_hidden
FROM %[1]s.sys.columns c
JOIN %[1]s.sys.tables o ON o.object_id = c.object_id
JOIN %[1]s.sys.types t ON t.user_type_id = c.user_type_id
JOIN %[1]s.sys.schemas ts ON ts.schema_id = t.schema_id
LEFT JOIN %[1]s.sys.types bt ON bt.user_type_id = t.system_type_id
LEFT JOIN %[1]s.sys.identity_columns ic ON ic.object_id = c.object_id AND ic.column_id = c.column_id
LEFT JOIN %[1]s.sys.computed_columns cc ON cc.object_id = c.object_id AND cc.column_id = c.column_id
LEFT JOIN %[1]s.sys.default_constraints dc ON dc.object_id = c.default_object_id
WHERE o.is_ms_shipped = 0
ORDER BY c.object_id, c.column_id`

const indexesQuery = `
SELECT i.object_id, i.index_id, COALESCE(i.name, N''), i.type, i.type_desc, i.is_unique,
       i.is_primary_key, i.is_unique_constraint, COALESCE(i.filter_definition, N''), i.is_disabled,
       CAST(COALESCE(kc.is_system_named, 0) AS bit)
FROM %[1]s.sys.indexes i
JOIN %[1]s.sys.tables t ON t.object_id = i.object_id
LEFT JOIN %[1]s.sys.key_constraints kc
       ON kc.parent_object_id = i.object_id AND kc.unique_index_id = i.index_id
WHERE t.is_ms_shipped = 0 AND i.type > 0
ORDER BY i.object_id, i.index_id`

const indexColumnsQuery = `
SELECT ic.object_id, ic.index_id, c.name, ic.is_descending_key, ic.is_included_column
FROM %[1]s.sys.index_columns ic
JOIN %[1]s.sys.columns c ON c.object_id = ic.object_id AND c.column_id = ic.column_id
JOIN %[1]s.sys.tables t ON t.object_id = ic.object_id
WHERE t.is_ms_shipped = 0 AND (ic.key_ordinal > 0 OR ic.is_included_column = 1)
ORDER BY ic.object_id, ic.index_id, ic.is_included_column, ic.key_ordinal`

const foreignKeysQuery = `
SELECT fk.object_id, fk.parent_object_id, fk.name, fk.is_system_named, fk.is_disabled,
       fk.delete_referential_action_desc, fk.update_referential_action_desc, rs.name, rt.name
FROM %[1]s.sys.foreign_keys fk
JOIN %[1]s.sys.tables rt ON rt.object_id = fk.referenced_object_id
JOIN %[1]s.sys.schemas rs ON rs.schema_id = rt.schema_id
WHERE fk.is_ms_shipped = 0`

const foreignKeyColumnsQuery = `
SELECT fkc.constraint_object_id, pc.name, rc.name
FROM %[1]s.sys.foreign_key_columns fkc
JOIN %[1]s.sys.columns pc ON pc.object_id = fkc.parent_object_id AND pc.column_id = fkc.parent_column_id
JOIN %[1]s.sys.columns rc ON rc.object_id = fkc.referenced_object_id AND rc.column_id = fkc.referenced_column_id
ORDER BY fkc.constraint_object_id, fkc.constraint_column_id`

const checksQuery = `
SELECT cc.parent_object_id, cc.name, cc.is_system_named, cc.is_disabled, cc.definition,
       COALESCE(c.name, N'')
FROM %[1]s.sys.check_constraints cc
LEFT JOIN %[1]s.sys.columns c ON c.object_id = cc.parent_object_id AND c.column_id = cc.parent_column_id
WHERE cc.is_ms_shipped = 0`

const collationQuery = `SELECT COALESCE(collation_name, N'') FROM sys.databases WHERE name = @p1`

// ReadDatabase reads the structure of every user table in one database.
func (c *Conn) ReadDatabase(ctx context.Context, database string) (model.Database, error) {
	r := reader{conn: c, database: database, tables: map[int]*model.Table{}}
	steps := []func(context.Context) error{
		r.readCollation, r.readTables, r.readColumns, r.readIndexes, r.readForeignKeys, r.readChecks,
	}
	for _, step := range steps {
		if err := step(ctx); err != nil {
			return model.Database{}, fmt.Errorf("reading %s: %w", database, err)
		}
	}

	db := model.Database{Name: database}
	for _, t := range r.tables {
		sortTable(t)
		db.Tables = append(db.Tables, *t)
	}
	sort.Slice(db.Tables, func(i, j int) bool {
		a, b := db.Tables[i], db.Tables[j]
		if a.Schema != b.Schema {
			return a.Schema < b.Schema
		}
		return a.Name < b.Name
	})
	return db, nil
}

// quoteName quotes a name for use inside SQL text, as SQL Server's QUOTENAME does.
func quoteName(name string) string {
	return "[" + strings.ReplaceAll(name, "]", "]]") + "]"
}

// reader holds what one ReadDatabase call has read so far. Tables are keyed by object_id.
type reader struct {
	conn      *Conn
	database  string
	collation string
	tables    map[int]*model.Table
}

// query runs one catalog query on the database and calls scan for each row.
func (r *reader) query(ctx context.Context, query string, scan func(*sql.Rows) error) error {
	rows, err := r.conn.db.QueryContext(ctx, fmt.Sprintf(query, quoteName(r.database)))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := scan(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

func (r *reader) readCollation(ctx context.Context) error {
	err := r.conn.db.QueryRowContext(ctx, collationQuery, r.database).Scan(&r.collation)
	if err == sql.ErrNoRows {
		return fmt.Errorf("no database named %s", r.database)
	}
	return err
}

func (r *reader) readTables(ctx context.Context) error {
	return r.query(ctx, tablesQuery, func(rows *sql.Rows) error {
		var id, temporal int
		var memory, file, external bool
		t := &model.Table{}
		if err := rows.Scan(&id, &t.Schema, &t.Name, &temporal, &memory, &file, &external); err != nil {
			return err
		}
		switch temporal {
		case 1:
			t.Unsupported = append(t.Unsupported, "history table of a temporal table")
		case 2:
			t.Unsupported = append(t.Unsupported, "temporal table")
		}
		if memory {
			t.Unsupported = append(t.Unsupported, "memory-optimized table")
		}
		if file {
			t.Unsupported = append(t.Unsupported, "FileTable")
		}
		if external {
			t.Unsupported = append(t.Unsupported, "external table")
		}
		r.tables[id] = t
		return nil
	})
}

func (r *reader) readColumns(ctx context.Context) error {
	return r.query(ctx, columnsQuery, func(rows *sql.Rows) error {
		var id int
		var col model.Column
		var ct columnType
		var alias, seed, increment string
		var maxLength int16
		var precision, scale uint8
		var identity, defaultGenerated, sparse, columnSet, masked, hidden bool
		err := rows.Scan(&id, &col.Name, &ct.Name, &alias, &maxLength, &precision, &scale,
			&ct.Collation, &col.Nullable, &identity, &seed, &increment, &col.Computed, &col.Persisted,
			&col.Default, &col.DefaultName.Name, &defaultGenerated, &sparse, &columnSet, &masked, &hidden)
		if err != nil {
			return err
		}
		t := r.tables[id]
		if t == nil {
			return nil
		}
		ct.MaxLength, ct.Precision, ct.Scale = int(maxLength), int(precision), int(scale)
		col.DefaultName.Generated = defaultGenerated
		if identity {
			col.Identity = &model.Identity{Seed: seed, Increment: increment}
		}
		if ct.Collation != r.collation {
			col.Collation = ct.Collation
		}
		col.Type, err = yamlType(ct)
		if err != nil {
			// Keep the column, so its keys and indexes still name a column the table has, under
			// its type's own name, and say the type is not understood.
			t.Unsupported = append(t.Unsupported, fmt.Sprintf("column %s: %v", col.Name, err))
			col.Type = "sqlserver:" + strings.Map(func(r rune) rune {
				if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
					return r
				}
				return '_'
			}, strings.ToLower(ct.Name))
		}
		for _, f := range []struct {
			on   bool
			what string
		}{
			{alias != "", "uses alias type " + alias},
			{sparse, "is sparse"},
			{columnSet, "is a column set"},
			{masked, "is masked"},
			{hidden, "is hidden"},
		} {
			if f.on {
				t.Unsupported = append(t.Unsupported, fmt.Sprintf("column %s %s", col.Name, f.what))
			}
		}
		t.Columns = append(t.Columns, col)
		return nil
	})
}

func (r *reader) readIndexes(ctx context.Context) error {
	type index struct {
		table       *model.Table
		kind        int
		name        string
		unique      bool
		pk, uq      bool
		generated   bool
		filter      string
		cols        []model.IndexColumn
		include     []string
		unsupported bool
	}
	indexes := map[[2]int]*index{}
	var order [][2]int

	err := r.query(ctx, indexesQuery, func(rows *sql.Rows) error {
		var id, indexID int
		var typeDesc string
		var disabled bool
		ix := &index{}
		err := rows.Scan(&id, &indexID, &ix.name, &ix.kind, &typeDesc, &ix.unique, &ix.pk, &ix.uq,
			&ix.filter, &disabled, &ix.generated)
		if err != nil {
			return err
		}
		ix.table = r.tables[id]
		if ix.table == nil {
			return nil
		}
		if ix.kind != 1 && ix.kind != 2 {
			ix.unsupported = true
			ix.table.Unsupported = append(ix.table.Unsupported,
				fmt.Sprintf("%s index %s", strings.ToLower(strings.ReplaceAll(typeDesc, "_", " ")), ix.name))
		} else if disabled {
			ix.unsupported = true
			ix.table.Unsupported = append(ix.table.Unsupported, "disabled index "+ix.name)
		}
		key := [2]int{id, indexID}
		indexes[key] = ix
		order = append(order, key)
		return nil
	})
	if err != nil {
		return err
	}

	err = r.query(ctx, indexColumnsQuery, func(rows *sql.Rows) error {
		var id, indexID int
		var col model.IndexColumn
		var included bool
		if err := rows.Scan(&id, &indexID, &col.Name, &col.Descending, &included); err != nil {
			return err
		}
		ix := indexes[[2]int{id, indexID}]
		if ix == nil {
			return nil
		}
		if included {
			ix.include = append(ix.include, col.Name)
		} else {
			ix.cols = append(ix.cols, col)
		}
		return nil
	})
	if err != nil {
		return err
	}

	for _, key := range order {
		ix := indexes[key]
		if ix.unsupported {
			continue
		}
		clustered := ix.kind == 1
		switch {
		case ix.pk || ix.uq:
			k := model.Key{Name: model.Name{Name: ix.name, Generated: ix.generated}, Clustered: clustered}
			for _, c := range ix.cols {
				k.Columns = append(k.Columns, c.Name)
			}
			if ix.pk {
				ix.table.PrimaryKey = &k
			} else {
				ix.table.Uniques = append(ix.table.Uniques, k)
			}
		default:
			sort.Strings(ix.include)
			ix.table.Indexes = append(ix.table.Indexes, model.Index{
				Name: ix.name, Columns: ix.cols, Unique: ix.unique, Clustered: clustered,
				Include: ix.include, Filter: ix.filter,
			})
		}
	}
	return nil
}

func (r *reader) readForeignKeys(ctx context.Context) error {
	fks := map[int]*model.ForeignKey{}
	owner := map[int]*model.Table{}
	var order []int
	err := r.query(ctx, foreignKeysQuery, func(rows *sql.Rows) error {
		var id, parent int
		fk := &model.ForeignKey{}
		err := rows.Scan(&id, &parent, &fk.Name.Name, &fk.Name.Generated, &fk.Disabled,
			&fk.OnDelete, &fk.OnUpdate, &fk.RefSchema, &fk.RefTable)
		if err != nil {
			return err
		}
		if r.tables[parent] == nil {
			return nil
		}
		fk.OnDelete, fk.OnUpdate = action(fk.OnDelete), action(fk.OnUpdate)
		fks[id], owner[id] = fk, r.tables[parent]
		order = append(order, id)
		return nil
	})
	if err != nil {
		return err
	}
	err = r.query(ctx, foreignKeyColumnsQuery, func(rows *sql.Rows) error {
		var id int
		var col, ref string
		if err := rows.Scan(&id, &col, &ref); err != nil {
			return err
		}
		if fk := fks[id]; fk != nil {
			fk.Columns = append(fk.Columns, col)
			fk.RefColumns = append(fk.RefColumns, ref)
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, id := range order {
		owner[id].ForeignKeys = append(owner[id].ForeignKeys, *fks[id])
	}
	return nil
}

// action turns a catalog action such as SET_NULL into the model's "set null".
func action(desc string) string {
	return strings.ToLower(strings.ReplaceAll(desc, "_", " "))
}

func (r *reader) readChecks(ctx context.Context) error {
	return r.query(ctx, checksQuery, func(rows *sql.Rows) error {
		var parent int
		var ck model.Check
		if err := rows.Scan(&parent, &ck.Name.Name, &ck.Name.Generated, &ck.Disabled, &ck.Expression, &ck.Column); err != nil {
			return err
		}
		if t := r.tables[parent]; t != nil {
			t.Checks = append(t.Checks, ck)
		}
		return nil
	})
}

// sortTable puts a table's keys, indexes and constraints in a fixed order, so the same database
// always reads the same. Generated names differ between databases, so nothing is sorted by them.
func sortTable(t *model.Table) {
	cols := func(c []string) string { return strings.Join(c, ",") }
	sort.Slice(t.Uniques, func(i, j int) bool { return cols(t.Uniques[i].Columns) < cols(t.Uniques[j].Columns) })
	sort.Slice(t.Indexes, func(i, j int) bool { return t.Indexes[i].Name < t.Indexes[j].Name })
	sort.Slice(t.ForeignKeys, func(i, j int) bool {
		a, b := t.ForeignKeys[i], t.ForeignKeys[j]
		if cols(a.Columns) != cols(b.Columns) {
			return cols(a.Columns) < cols(b.Columns)
		}
		return a.RefSchema+"."+a.RefTable < b.RefSchema+"."+b.RefTable
	})
	sort.Slice(t.Checks, func(i, j int) bool {
		a, b := t.Checks[i], t.Checks[j]
		if a.Column != b.Column {
			return a.Column < b.Column
		}
		return a.Expression < b.Expression
	})
	sort.Strings(t.Unsupported)
}
