package store

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/cottand/ave/internal/config"
	"github.com/cottand/ave/internal/domain"
)

func wakeupStore(t *testing.T) (*Store, domain.Chat) {
	t.Helper()
	st, err := Open(config.Database{Path: filepath.Join(t.TempDir(), "ave.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	_, chat, err := st.CreateUser(t.Context(), "nico", "")
	if err != nil {
		t.Fatal(err)
	}
	return st, chat
}

var t0 = time.Date(2026, 12, 25, 8, 30, 0, 0, time.UTC)

func TestPeriodicWakeup(t *testing.T) {
	ctx := t.Context()
	st, chat := wakeupStore(t)
	w, err := st.CreateWakeup(ctx, chat.ID, domain.WakeupPeriodic, "0 9 * * *", "", "summarise the news", t0)
	if err != nil {
		t.Fatal(err)
	}
	if want := time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC); !w.NextRunAt.Equal(want) {
		t.Fatalf("next run = %v, want %v", w.NextRunAt, want)
	}
	if due, _ := st.DueWakeups(ctx, t0); len(due) != 0 {
		t.Fatalf("nothing is due before 9:00, got %d", len(due))
	}

	// Three days of downtime: it fires once, then schedules from now.
	late := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	due, err := st.DueWakeups(ctx, late)
	if err != nil || len(due) != 1 {
		t.Fatalf("due = %v, %v", due, err)
	}
	fired, err := st.FireWakeup(ctx, w.ID, late, domain.Choice{Kind: "fake", Model: "demo"})
	if err != nil || !fired {
		t.Fatalf("fired = %v, %v", fired, err)
	}
	if due, _ := st.DueWakeups(ctx, late); len(due) != 0 {
		t.Fatal("a fired wakeup should not be due again until its next match")
	}
	ws, _ := st.ChatWakeups(ctx, chat.ID, false)
	if want := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC); len(ws) != 1 || !ws[0].NextRunAt.Equal(want) || !ws[0].LastRunAt.Equal(late) {
		t.Fatalf("after firing: %+v", ws)
	}

	msgs, err := st.ChatMessages(ctx, chat.ID)
	if err != nil || len(msgs) != 1 {
		t.Fatalf("messages = %v, %v", msgs, err)
	}
	if m := msgs[0]; m.WakeupID != w.ID || m.Text != "summarise the news" || m.User == nil || m.User.ID != chat.UserID || m.Choice.Kind != "fake" {
		t.Fatalf("wakeup message = %+v", m)
	}

	// The message is still unanswered next morning: that run is skipped.
	next := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	if fired, err := st.FireWakeup(ctx, w.ID, next, domain.Choice{}); err != nil || fired {
		t.Fatalf("an unanswered wakeup should not pile up, fired = %v, %v", fired, err)
	}
	if msgs, _ := st.ChatMessages(ctx, chat.ID); len(msgs) != 1 {
		t.Fatalf("messages = %d", len(msgs))
	}
}

func TestOneOffWakeup(t *testing.T) {
	ctx := t.Context()
	st, chat := wakeupStore(t)
	w, err := st.CreateWakeup(ctx, chat.ID, domain.WakeupOneOffPending, "35 8 * * *", "", "check the deploy", t0)
	if err != nil {
		t.Fatal(err)
	}
	if fired, err := st.FireWakeup(ctx, w.ID, t0.Add(5*time.Minute), domain.Choice{}); err != nil || !fired {
		t.Fatalf("fired = %v, %v", fired, err)
	}
	all, _ := st.ChatWakeups(ctx, chat.ID, true)
	if len(all) != 1 || all[0].Mode != domain.WakeupOneOffCompleted || all[0].NextRunAt != nil {
		t.Fatalf("after firing: %+v", all)
	}
	if active, _ := st.ChatWakeups(ctx, chat.ID, false); len(active) != 0 {
		t.Fatal("a completed one-off is not active")
	}
	enable := true
	if _, err := st.UpdateWakeup(ctx, chat.ID, w.ID, WakeupChange{Enabled: &enable}, t0); !errors.Is(err, ErrWakeupFinished) {
		t.Fatalf("completed one-offs can't change, got %v", err)
	}
}

func TestUpdateWakeup(t *testing.T) {
	ctx := t.Context()
	st, chat := wakeupStore(t)
	w, err := st.CreateWakeup(ctx, chat.ID, domain.WakeupPeriodic, "0 9 * * *", "", "news", t0)
	if err != nil {
		t.Fatal(err)
	}
	off, on, cron := false, true, "0 18 * * *"

	got, err := st.UpdateWakeup(ctx, chat.ID, w.ID, WakeupChange{Enabled: &off}, t0)
	if err != nil || got.Mode != domain.WakeupPeriodicDisabled || got.NextRunAt != nil {
		t.Fatalf("disabled = %+v, %v", got, err)
	}
	if due, _ := st.DueWakeups(ctx, t0.Add(48*time.Hour)); len(due) != 0 {
		t.Fatal("a disabled wakeup never fires")
	}
	got, err = st.UpdateWakeup(ctx, chat.ID, w.ID, WakeupChange{Enabled: &on, Cron: &cron}, t0)
	if want := time.Date(2026, 12, 25, 18, 0, 0, 0, time.UTC); err != nil || got.Mode != domain.WakeupPeriodic || !got.NextRunAt.Equal(want) {
		t.Fatalf("re-enabled = %+v, %v", got, err)
	}
	bad := "every day"
	if _, err := st.UpdateWakeup(ctx, chat.ID, w.ID, WakeupChange{Cron: &bad}, t0); err == nil {
		t.Fatal("an invalid cron should be rejected")
	}
	if _, err := st.UpdateWakeup(ctx, "chat_other", w.ID, WakeupChange{Enabled: &off}, t0); !errors.Is(err, ErrWakeupNotFound) {
		t.Fatalf("other chats can't change it, got %v", err)
	}

	one, _ := st.CreateWakeup(ctx, chat.ID, domain.WakeupOneOffPending, "0 12 * * *", "", "lunch", t0)
	got, err = st.UpdateWakeup(ctx, chat.ID, one.ID, WakeupChange{Enabled: &off}, t0)
	if err != nil || got.Mode != domain.WakeupOneOffCancelled || got.NextRunAt != nil {
		t.Fatalf("cancelled = %+v, %v", got, err)
	}
}

func TestWakeupTimezone(t *testing.T) {
	ctx := t.Context()
	st, chat := wakeupStore(t)
	w, err := st.CreateWakeup(ctx, chat.ID, domain.WakeupPeriodic, " 0  9 * * *", "Europe/Madrid", "news", t0)
	if err != nil {
		t.Fatal(err)
	}
	if want := time.Date(2026, 12, 26, 8, 0, 0, 0, time.UTC); w.Cron != "0 9 * * *" || w.Timezone != "Europe/Madrid" || !w.NextRunAt.Equal(want) {
		t.Fatalf("created %+v", w)
	}
	tz := "America/New_York"
	got, err := st.UpdateWakeup(ctx, chat.ID, w.ID, WakeupChange{Timezone: &tz}, t0)
	if want := time.Date(2026, 12, 25, 14, 0, 0, 0, time.UTC); err != nil || !got.NextRunAt.Equal(want) {
		t.Fatalf("moved to New York: %+v, %v", got, err)
	}
	bad := "Mars/Olympus_Mons"
	if _, err := st.UpdateWakeup(ctx, chat.ID, w.ID, WakeupChange{Timezone: &bad}, t0); err == nil {
		t.Fatal("unknown zones are rejected")
	}
	if _, err := st.CreateWakeup(ctx, chat.ID, domain.WakeupPeriodic, "0 9 * * *", "Local", "x", t0); err == nil {
		t.Fatal("the server's own zone is rejected")
	}
}

func TestWakeupIsInTheUsersTimezone(t *testing.T) {
	ctx := t.Context()
	st, chat := wakeupStore(t)
	user, err := st.UserByName(ctx, "nico")
	if err != nil {
		t.Fatal(err)
	}
	for _, tz := range []string{"America/New_York", "Europe/Madrid"} {
		m, err := st.AddUserMessage(ctx, chat.ID, user, "hi", tz, domain.Choice{})
		if err != nil {
			t.Fatal(err)
		}
		if err := st.db.Model(&domain.UserMessage{}).Where("id = ?", m.ID).Update("turn_id", "turn_1").Error; err != nil {
			t.Fatal(err)
		}
	}
	w, err := st.CreateWakeup(ctx, chat.ID, domain.WakeupOneOffPending, "0 9 * * *", "Asia/Tokyo", "summarise the news", t0)
	if err != nil {
		t.Fatal(err)
	}
	if fired, err := st.FireWakeup(ctx, w.ID, w.NextRunAt.Add(time.Minute), domain.Choice{}); err != nil || !fired {
		t.Fatalf("fired = %v, %v", fired, err)
	}
	msgs, _ := st.ChatMessages(ctx, chat.ID)
	i := slices.IndexFunc(msgs, func(m Message) bool { return m.WakeupID == w.ID })
	if i < 0 || msgs[i].Timezone != "Europe/Madrid" {
		t.Fatalf("a wakeup takes the user's latest time zone, not its cron's: %+v", msgs)
	}
}
