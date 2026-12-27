package store

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/cottand/ave/internal/config"
	"github.com/cottand/ave/internal/domain"
	"github.com/cottand/ave/internal/id"
)

// models are the tables GORM maps, which the migrations must create.
var models = []any{
	&domain.Chat{},
	&domain.Bot{},
	&domain.User{},
	&domain.Session{},
	&domain.UserMessage{},
	&domain.BotMessage{},
	&domain.Turn{},
	&domain.ChatSetting{},
	&domain.ToolApproval{},
	&domain.ToolRule{},
	&domain.TurnCheckpoint{},
	&domain.ChatWakeup{},
	&domain.UserMemory{},
	&domain.ChatFile{},
	&domain.ChatSummary{},
	&domain.ChatSecret{},
	&domain.ChatMCPServer{},
	&domain.ChatMCPOAuth{},
}

func openStore(t *testing.T) *Store {
	t.Helper()
	st, err := Open(config.Database{Path: filepath.Join(t.TempDir(), "ave.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

// premigrationStore is a database as ave made it before migrations: the
// first migration's schema, with nothing recorded.
func premigrationStore(t *testing.T) *Store {
	t.Helper()
	st := openStore(t)
	all, err := loadMigrations()
	if err != nil {
		t.Fatal(err)
	}
	if err := st.db.Exec(all[0].sql).Error; err != nil {
		t.Fatal(err)
	}
	return st
}

func TestMigrationsMatchModels(t *testing.T) {
	migrated := openStore(t)
	if err := migrated.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	got, err := describeSchema(migrated.db)
	if err != nil {
		t.Fatal(err)
	}
	delete(got, "chat_search_index")

	auto := openStore(t)
	if err := auto.db.AutoMigrate(models...); err != nil {
		t.Fatal(err)
	}
	want, err := describeSchema(auto.db)
	if err != nil {
		t.Fatal(err)
	}

	for table, w := range want {
		if g, ok := got[table]; !ok {
			t.Errorf("no migration creates %s", table)
		} else if !reflect.DeepEqual(g, w) {
			t.Errorf("%s differs between the migrations and its model:\nmigrations: %+v\nmodel:      %+v", table, g, w)
		}
	}
	for table := range got {
		if _, ok := want[table]; !ok {
			t.Errorf("the migrations create %s, which no model maps", table)
		}
	}
}

func TestMigrateTwice(t *testing.T) {
	st := openStore(t)
	for range 2 {
		if err := st.Migrate(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	all, err := loadMigrations()
	if err != nil {
		t.Fatal(err)
	}
	var applied int64
	st.db.Raw(`SELECT count(*) FROM schema_migrations`).Scan(&applied)
	if int(applied) != len(all) {
		t.Fatalf("%d migrations recorded, want %d", applied, len(all))
	}
}

func TestAdoptPremigrationDatabase(t *testing.T) {
	st := premigrationStore(t)
	chat := domain.Chat{ID: id.New(domain.ChatIDName)}
	if err := st.db.Create(&chat).Error; err != nil {
		t.Fatal(err)
	}
	if err := st.Migrate(t.Context()); err != nil {
		t.Fatalf("a database with the first migration's schema should be adopted: %v", err)
	}
	if _, err := st.GetChat(t.Context(), chat.ID); err != nil {
		t.Fatalf("adopting must keep the data: %v", err)
	}

	drifted := premigrationStore(t)
	if err := drifted.db.Exec(`ALTER TABLE chats ADD COLUMN extra text`).Error; err != nil {
		t.Fatal(err)
	}
	if err := drifted.Migrate(t.Context()); err == nil || !strings.Contains(err.Error(), "predates migrations") {
		t.Fatalf("a database with another schema must be refused, got %v", err)
	}
}
