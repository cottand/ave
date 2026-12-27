package store

import (
	"cmp"
	"slices"
	"strings"

	"gorm.io/gorm"
)

// tableSchema is what a table is made of, in an order that doesn't depend on
// how it was created, so two databases' schemas can be compared.
type tableSchema struct {
	Columns     []columnSchema
	Indexes     []indexSchema
	ForeignKeys []foreignKeySchema
	Checks      []string
}

type columnSchema struct {
	Name    string
	Type    string
	NotNull bool
	Default *string
	PK      int
}

type indexSchema struct {
	Name    string
	Unique  bool
	Columns []string
}

type foreignKeySchema struct {
	Table, From, To string
}

// describeSchema reads the database's tables, leaving out SQLite's own,
// schema_migrations, and the search index's internal tables.
func describeSchema(db *gorm.DB) (map[string]tableSchema, error) {
	var tables []struct{ Name, SQL string }
	err := db.Raw(`SELECT name, sql FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'
		AND name != 'schema_migrations' AND name NOT LIKE 'chat_search_index_%'`).Scan(&tables).Error
	if err != nil {
		return nil, err
	}
	out := make(map[string]tableSchema, len(tables))
	for _, t := range tables {
		var s tableSchema
		var cols []struct {
			Name      string
			Type      string
			NotNull   bool    `gorm:"column:notnull"`
			DfltValue *string `gorm:"column:dflt_value"`
			PK        int     `gorm:"column:pk"`
		}
		if err := db.Raw(`SELECT name, type, "notnull", dflt_value, pk FROM pragma_table_info(?)`, t.Name).Scan(&cols).Error; err != nil {
			return nil, err
		}
		for _, c := range cols {
			s.Columns = append(s.Columns, columnSchema{Name: c.Name, Type: strings.ToLower(c.Type), NotNull: c.NotNull, Default: c.DfltValue, PK: c.PK})
		}
		slices.SortFunc(s.Columns, func(a, b columnSchema) int { return cmp.Compare(a.Name, b.Name) })

		var indexes []struct {
			Name   string
			Unique bool
		}
		if err := db.Raw(`SELECT name, "unique" FROM pragma_index_list(?)`, t.Name).Scan(&indexes).Error; err != nil {
			return nil, err
		}
		for _, ix := range indexes {
			var columns []string
			if err := db.Raw(`SELECT name FROM pragma_index_info(?) ORDER BY seqno`, ix.Name).Scan(&columns).Error; err != nil {
				return nil, err
			}
			s.Indexes = append(s.Indexes, indexSchema{Name: ix.Name, Unique: ix.Unique, Columns: columns})
		}
		slices.SortFunc(s.Indexes, func(a, b indexSchema) int { return cmp.Compare(a.Name, b.Name) })

		if err := db.Raw(`SELECT "table", "from", "to" FROM pragma_foreign_key_list(?)`, t.Name).Scan(&s.ForeignKeys).Error; err != nil {
			return nil, err
		}
		slices.SortFunc(s.ForeignKeys, func(a, b foreignKeySchema) int {
			return cmp.Or(cmp.Compare(a.Table, b.Table), cmp.Compare(a.From, b.From), cmp.Compare(a.To, b.To))
		})

		s.Checks = checks(t.SQL)
		slices.Sort(s.Checks)
		out[t.Name] = s
	}
	return out, nil
}

// checks are the CHECK constraints in a CREATE TABLE statement, which SQLite
// has no pragma for.
func checks(createTable string) []string {
	var out []string
	rest := createTable
	for {
		i := strings.Index(strings.ToUpper(rest), "CHECK (")
		if i < 0 {
			return out
		}
		start := i + len("CHECK (")
		depth, quoted := 1, false
		end := start
		for ; end < len(rest) && depth > 0; end++ {
			switch c := rest[end]; {
			case c == '\'':
				quoted = !quoted
			case !quoted && c == '(':
				depth++
			case !quoted && c == ')':
				depth--
			}
		}
		out = append(out, strings.TrimSpace(rest[start:end-1]))
		rest = rest[end:]
	}
}
