// Package schedule interprets wakeup crons: standard 5-field crons and
// descriptors such as @daily or @every 1h, each in an IANA time zone.
package schedule

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/robfig/cron/v3"
)

// DefaultTimezone is the zone of a cron without one.
const DefaultTimezone = "UTC"

var (
	// cronItem is one entry of a cron field: *, ?, a number or a 3-letter
	// month or weekday name, optionally a range, optionally with a step.
	cronItem    = `(?:\*|\?|[0-9]{1,2}|[A-Za-z]{3})(?:-(?:[0-9]{1,2}|[A-Za-z]{3}))?(?:/[0-9]{1,2})?`
	cronField   = cronItem + `(?:,` + cronItem + `)*`
	cronPattern = regexp.MustCompile(`^` + cronField + `(?: ` + cronField + `){4}$`)
	descriptor  = regexp.MustCompile(`^@(?:yearly|annually|monthly|weekly|daily|midnight|hourly|every (?:[0-9]+(?:\.[0-9]+)?(?:ns|us|µs|ms|s|m|h))+)$`)
	// tzPattern is an IANA zone name such as UTC, Europe/Madrid or
	// America/Argentina/Buenos_Aires.
	tzPattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_+-]{0,30}(?:/[A-Za-z0-9_+-]{1,30}){0,2}$`)
)

// Normalize trims a cron and collapses its whitespace.
func Normalize(spec string) string {
	return strings.Join(strings.Fields(spec), " ")
}

// Location checks a time zone name and loads it; empty means UTC.
func Location(tz string) (*time.Location, error) {
	tz = strings.TrimSpace(tz)
	if tz == "" {
		tz = DefaultTimezone
	}
	if !tzPattern.MatchString(tz) || tz == "Local" {
		return nil, fmt.Errorf("invalid time zone %q: use an IANA name such as Europe/Madrid or UTC", tz)
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return nil, fmt.Errorf("unknown time zone %q: use an IANA name such as Europe/Madrid or UTC", tz)
	}
	return loc, nil
}

// Parse checks a cron and its time zone and returns its schedule.
func Parse(spec, tz string) (cron.Schedule, error) {
	spec = Normalize(spec)
	if strings.HasPrefix(spec, "CRON_TZ=") || strings.HasPrefix(spec, "TZ=") {
		return nil, fmt.Errorf("invalid cron %q: give the time zone separately, not as a prefix", spec)
	}
	if !cronPattern.MatchString(spec) && !descriptor.MatchString(spec) {
		return nil, fmt.Errorf("invalid cron %q: use 5 fields (minute hour day month weekday), e.g. 0 9 * * 1-5, "+
			"or @hourly, @daily, @weekly, @monthly, @every 2h", spec)
	}
	loc, err := Location(tz)
	if err != nil {
		return nil, err
	}
	s, err := cron.ParseStandard("CRON_TZ=" + loc.String() + " " + spec)
	if err != nil {
		return nil, fmt.Errorf("invalid cron %q: %w", spec, err)
	}
	return s, nil
}

// Next is the cron's first match after t, in UTC.
func Next(spec, tz string, after time.Time) (time.Time, error) {
	s, err := Parse(spec, tz)
	if err != nil {
		return time.Time{}, err
	}
	next := s.Next(after)
	if next.IsZero() {
		return time.Time{}, fmt.Errorf("cron %q never matches", spec)
	}
	return next.UTC(), nil
}

// OneShot is a UTC cron whose next match is t, to the minute. It matches
// again a year later, so it suits one-off wakeups only.
func OneShot(t time.Time) string {
	t = t.UTC()
	return fmt.Sprintf("%d %d %d %d *", t.Minute(), t.Hour(), t.Day(), int(t.Month()))
}

// ShortestGap is the shortest gap between the cron's matches over the next
// few runs, to keep periodic wakeups from running too often.
func ShortestGap(spec, tz string, from time.Time) (time.Duration, error) {
	s, err := Parse(spec, tz)
	if err != nil {
		return 0, err
	}
	prev := s.Next(from)
	shortest := time.Duration(-1)
	for range 5 {
		next := s.Next(prev)
		if next.IsZero() {
			break
		}
		if gap := next.Sub(prev); shortest < 0 || gap < shortest {
			shortest = gap
		}
		prev = next
	}
	return shortest, nil
}
