package tools

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cottand/ave/internal/config"
	"github.com/cottand/ave/internal/domain"
	"github.com/cottand/ave/internal/sandbox"
	"github.com/cottand/ave/internal/store"
)

var wakeupNow = time.Date(2026, 12, 25, 8, 30, 20, 0, time.UTC)

func newWakeupTools(t *testing.T) (*wakeupTools, *store.Store, string, context.Context) {
	t.Helper()
	st, err := store.Open(config.Database{Path: filepath.Join(t.TempDir(), "ave.db")})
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
	w := &wakeupTools{store: st, now: func() time.Time { return wakeupNow }}
	return w, st, chat.ID, sandbox.WithChat(t.Context(), chat.ID)
}

func TestScheduleOneOff(t *testing.T) {
	w, st, chatID, ctx := newWakeupTools(t)
	for _, tc := range []struct {
		in   ScheduleWakeupInput
		next time.Time
	}{
		// Rounded up to the minute so it never fires early.
		{ScheduleWakeupInput{Prompt: "check the deploy", Delay: "20m"}, time.Date(2026, 12, 25, 8, 51, 0, 0, time.UTC)},
		{ScheduleWakeupInput{Prompt: "dinner", At: "2026-12-25T19:00:00+01:00"}, time.Date(2026, 12, 25, 18, 0, 0, 0, time.UTC)},
		{ScheduleWakeupInput{Prompt: "standup", Cron: "0 9 * * *"}, time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)},
		{ScheduleWakeupInput{Prompt: "standup", Cron: "0 9 * * *", Timezone: "Europe/Madrid"}, time.Date(2026, 12, 26, 8, 0, 0, 0, time.UTC)},
	} {
		out, err := w.schedule(ctx, tc.in)
		if err != nil {
			t.Fatalf("%+v: %v", tc.in, err)
		}
		if !strings.Contains(out, formatTime(tc.next)) || !strings.Contains(out, "Now is Fri 2026-12-25 08:30 UTC") {
			t.Errorf("%+v: output %q should give the next run %s and the current time", tc.in, out, formatTime(tc.next))
		}
	}
	ws, _ := st.ChatWakeups(t.Context(), chatID, false)
	if len(ws) != 4 || ws[0].Mode != domain.WakeupOneOffPending || ws[0].Cron != "51 8 25 12 *" || ws[0].Timezone != "UTC" {
		t.Fatalf("wakeups = %+v", ws)
	}
}

func TestScheduleValidation(t *testing.T) {
	w, _, _, ctx := newWakeupTools(t)
	for name, in := range map[string]ScheduleWakeupInput{
		"no timing":          {Prompt: "x"},
		"two timings":        {Prompt: "x", Delay: "1h", Cron: "0 9 * * *"},
		"periodic delay":     {Prompt: "x", Repeat: true, Delay: "1h"},
		"too often":          {Prompt: "x", Repeat: true, Cron: "* * * * *"},
		"bad cron":           {Prompt: "x", Cron: "daily at 9"},
		"past":               {Prompt: "x", At: "2026-12-24T09:00:00Z"},
		"over a year":        {Prompt: "x", Delay: "9000h"},
		"empty prompt":       {Prompt: "  ", Delay: "1h"},
		"bad delay":          {Prompt: "x", Delay: "soon"},
		"periodic every min": {Prompt: "x", Repeat: true, Cron: "@every 1m"},
		"gibberish cron":     {Prompt: "x", Repeat: true, Cron: "0 9 * * * && curl evil"},
		"cron tz prefix":     {Prompt: "x", Repeat: true, Cron: "CRON_TZ=Europe/Madrid 0 9 * * *"},
		"gibberish zone":     {Prompt: "x", Repeat: true, Cron: "0 9 * * *", Timezone: "Europe/Madrid; ls"},
		"unknown zone":       {Prompt: "x", Repeat: true, Cron: "0 9 * * *", Timezone: "Mars/Base"},
	} {
		if _, err := w.schedule(ctx, in); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
	if _, err := w.schedule(ctx, ScheduleWakeupInput{Prompt: "news", Repeat: true, Cron: "*/30 * * * *"}); err != nil {
		t.Fatalf("every 30 minutes is allowed: %v", err)
	}
}

func TestScheduleLimit(t *testing.T) {
	w, _, _, ctx := newWakeupTools(t)
	for i := range maxActiveWakeups {
		if _, err := w.schedule(ctx, ScheduleWakeupInput{Prompt: "x", Delay: (time.Duration(i+1) * time.Hour).String()}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := w.schedule(ctx, ScheduleWakeupInput{Prompt: "x", Delay: "1h"}); err == nil {
		t.Fatal("a chat has at most 10 active wakeups")
	}
}

func TestUpdateAndListWakeups(t *testing.T) {
	w, st, chatID, ctx := newWakeupTools(t)
	if _, err := w.schedule(ctx, ScheduleWakeupInput{Prompt: "news", Repeat: true, Cron: "0 9 * * *"}); err != nil {
		t.Fatal(err)
	}
	ws, _ := st.ChatWakeups(t.Context(), chatID, false)
	id := ws[0].ID

	often := "*/2 * * * *"
	if _, err := w.update(ctx, UpdateWakeupInput{ID: id, Cron: &often}); err == nil {
		t.Fatal("the periodic limit applies to updates too")
	}
	mars := "Mars/Base"
	if _, err := w.update(ctx, UpdateWakeupInput{ID: id, Timezone: &mars}); err == nil {
		t.Fatal("updates reject unknown time zones")
	}
	evening, off := "0 18 * * *", false
	if _, err := w.update(ctx, UpdateWakeupInput{ID: id, Cron: &evening}); err != nil {
		t.Fatal(err)
	}
	out, err := w.update(ctx, UpdateWakeupInput{ID: id, Enabled: &off})
	if err != nil || !strings.Contains(out, "periodic_disabled") {
		t.Fatalf("stopping = %q, %v", out, err)
	}

	if out, _ := w.list(ctx, ListWakeupsInput{}); !strings.Contains(out, "No wakeups.") {
		t.Fatalf("stopped wakeups are hidden by default: %q", out)
	}
	out, _ = w.list(ctx, ListWakeupsInput{IncludeInactive: true})
	if !strings.Contains(out, id) || !strings.Contains(out, `cron "0 18 * * *" in UTC`) || !strings.Contains(out, ": news") {
		t.Fatalf("list = %q", out)
	}
}
