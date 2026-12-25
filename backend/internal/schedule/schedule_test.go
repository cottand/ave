package schedule

import (
	"testing"
	"time"
)

func TestNext(t *testing.T) {
	at := time.Date(2026, 12, 25, 8, 30, 0, 0, time.UTC)
	for _, tc := range []struct {
		spec, tz string
		want     time.Time
	}{
		{"0 9 * * *", "", time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)},
		{"  0   9 * *  * ", "UTC", time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)},
		{"@daily", "", time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)},
		{"@every 1h30m", "", time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)},
		{"0 9 * * *", "Europe/Madrid", time.Date(2026, 12, 26, 8, 0, 0, 0, time.UTC)},
		{"0 9 * * MON-FRI", "America/Argentina/Buenos_Aires", time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)},
		{"*/15 8-17 1,15 JAN-DEC ?", "", time.Date(2027, 1, 1, 8, 0, 0, 0, time.UTC)},
	} {
		got, err := Next(tc.spec, tc.tz, at)
		if err != nil || !got.Equal(tc.want) {
			t.Errorf("Next(%q, %q) = %v, %v; want %v", tc.spec, tc.tz, got, err, tc.want)
		}
	}
}

func TestRejectsGibberish(t *testing.T) {
	for _, spec := range []string{
		"", "not a cron", "every day at 9", "0 9 * *", "0 9 * * * *", "0 9 * * * ; rm -rf /",
		"0 9 * * $(whoami)", "@sometimes", "@every soon", "@every 1h; echo", "CRON_TZ=UTC 0 9 * * *",
		"TZ=Europe/Madrid 0 9 * * *", "0 900 * * *", "0 9 * * MONDAY", "99 9 * * *",
	} {
		if _, err := Parse(spec, ""); err == nil {
			t.Errorf("Parse(%q) should fail", spec)
		}
	}
	for _, tz := range []string{
		"Local", "Mars/Olympus_Mons", "Europe/Madrid; ls", "../../etc/passwd", "Europe/", "/UTC", "Europe Madrid",
		"a/b/c/d", "+01:00",
	} {
		if _, err := Parse("0 9 * * *", tz); err == nil {
			t.Errorf("time zone %q should be rejected", tz)
		}
	}
}

func TestOneShot(t *testing.T) {
	at := time.Date(2026, 12, 25, 18, 5, 0, 0, time.UTC)
	spec := OneShot(at)
	got, err := Next(spec, DefaultTimezone, at.Add(-time.Hour))
	if err != nil || !got.Equal(at) || spec != "5 18 25 12 *" {
		t.Fatalf("Next(%q) = %v, %v; want %v", spec, got, err, at)
	}
}

func TestShortestGap(t *testing.T) {
	at := time.Date(2026, 12, 25, 8, 30, 0, 0, time.UTC)
	for spec, want := range map[string]time.Duration{
		"*/2 * * * *":  2 * time.Minute,
		"0 9,10 * * *": time.Hour,
		"@every 30m":   30 * time.Minute,
	} {
		if got, err := ShortestGap(spec, "", at); err != nil || got != want {
			t.Errorf("ShortestGap(%q) = %v, %v; want %v", spec, got, err, want)
		}
	}
}
