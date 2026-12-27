package store

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// migrations are the schema's versions, applied in file name order. Each is
// applied once and never edited afterwards; a schema change is a new file.
//
//go:embed migrations/*.sql
var migrations embed.FS

// Migrate brings the schema up to date, applying each migration the database
// hasn't had yet in its own transaction.
func (s *Store) Migrate(ctx context.Context) error {
	err := s.db.WithContext(ctx).Connection(func(conn *gorm.DB) error {
		// Most schema changes in SQLite rebuild a table, which breaks foreign
		// keys midway, so they are checked when each migration is done
		// instead. The pragma has no effect inside a transaction.
		if err := conn.Exec(`PRAGMA foreign_keys = OFF`).Error; err != nil {
			return err
		}
		defer conn.Exec(`PRAGMA foreign_keys = ON`)
		return migrate(conn)
	})
	if err != nil {
		return fmt.Errorf("migrating the database: %w", err)
	}
	return s.reindex(ctx)
}

type migration struct {
	version string
	sql     string
}

func loadMigrations() ([]migration, error) {
	files, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return nil, err
	}
	slices.Sort(files)
	out := make([]migration, 0, len(files))
	for _, f := range files {
		sql, err := migrations.ReadFile(f)
		if err != nil {
			return nil, err
		}
		out = append(out, migration{version: strings.TrimSuffix(path.Base(f), ".sql"), sql: string(sql)})
	}
	return out, nil
}

func migrate(db *gorm.DB) error {
	all, err := loadMigrations()
	if err != nil {
		return err
	}
	if err := db.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (version text PRIMARY KEY, applied_at datetime NOT NULL)`).Error; err != nil {
		return err
	}
	var applied []string
	if err := db.Raw(`SELECT version FROM schema_migrations`).Scan(&applied).Error; err != nil {
		return err
	}
	if len(applied) == 0 {
		adopted, err := adopt(db, all[0])
		if err != nil {
			return err
		}
		if adopted {
			applied = append(applied, all[0].version)
		}
	}
	for _, m := range all {
		if slices.Contains(applied, m.version) {
			continue
		}
		err := db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Exec(m.sql).Error; err != nil {
				return err
			}
			var broken []map[string]any
			if err := tx.Raw(`PRAGMA foreign_key_check`).Scan(&broken).Error; err != nil {
				return err
			}
			if len(broken) > 0 {
				return fmt.Errorf("it leaves %d rows with broken foreign keys, e.g. %v", len(broken), broken[0])
			}
			return recordMigration(tx, m.version)
		})
		if err != nil {
			return fmt.Errorf("%s: %w", m.version, err)
		}
	}
	return nil
}

func recordMigration(db *gorm.DB, version string) error {
	return db.Exec(`INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)`, version, time.Now().UTC()).Error
}

// adopt records the first migration as applied to a database made before ave
// had migrations, when its schema is exactly the first migration's.
func adopt(db *gorm.DB, first migration) (bool, error) {
	var tables int64
	if err := db.Raw(`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'chats'`).Scan(&tables).Error; err != nil {
		return false, err
	}
	if tables == 0 {
		return false, nil
	}
	want, err := migrationSchema(first)
	if err != nil {
		return false, err
	}
	got, err := describeSchema(db)
	if err != nil {
		return false, err
	}
	if !reflect.DeepEqual(got, want) {
		return false, errors.New("the database predates migrations and its schema isn't the first migration's; back it up and start a new one")
	}
	return true, recordMigration(db, first.version)
}

// migrationSchema is the schema a migration creates in an empty database.
func migrationSchema(m migration) (map[string]tableSchema, error) {
	db, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		return nil, err
	}
	sqlDB, err := db.DB()
	if err != nil {
		return nil, err
	}
	defer sqlDB.Close()
	// Each connection to :memory: is its own database.
	sqlDB.SetMaxOpenConns(1)
	if err := db.Exec(m.sql).Error; err != nil {
		return nil, err
	}
	return describeSchema(db)
}
