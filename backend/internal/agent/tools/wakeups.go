package tools

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"

	"github.com/cottand/ave/internal/domain"
	"github.com/cottand/ave/internal/sandbox"
	"github.com/cottand/ave/internal/schedule"
	"github.com/cottand/ave/internal/store"
)

const (
	ScheduleWakeupName = "schedule_wakeup"
	ListWakeupsName    = "list_wakeups"
	UpdateWakeupName   = "update_wakeup"

	// minWakeupGap keeps periodic wakeups from running the agent too often.
	minWakeupGap     = 5 * time.Minute
	maxActiveWakeups = 10
	maxWakeupPrompt  = 2000
	// maxOneOffAhead keeps one-shot crons unambiguous: they match yearly.
	maxOneOffAhead = 364 * 24 * time.Hour
)

// WakeupPrompt tells the model about wakeups.
const WakeupPrompt = "You can wake yourself up later in this chat: schedule_wakeup posts a prompt you write to the " +
	"chat at a given time, once or on a cron, and you answer it then like a user message (it is marked as a " +
	"scheduled wakeup). Use it when the user asks for something later or recurring, e.g. a reminder or a daily " +
	"summary. Write the prompt as an instruction to your future self with everything needed, since it may run much " +
	"later. Crons are in the timezone you give (an IANA name such as Europe/Madrid), UTC by default; give the user's " +
	"time zone, from the timezone of their messages. Use list_wakeups and update_wakeup to change or stop wakeups.\n\n" +
	"When a wakeup fires, the user is probably not there: don't ask them questions or wait for them, make reasonable " +
	"choices yourself and say what you chose, and put the result in your reply, which is what they will read. Do what " +
	"the prompt asks and no more: asked to check or report on something, report it and leave it as it is."

// NewWakeupTools returns the tools that schedule, list and change the chat's
// wakeups.
func NewWakeupTools(st *store.Store) ([]tool.BaseTool, error) {
	w := &wakeupTools{store: st, now: time.Now}
	scheduleTool, err := utils.InferTool(ScheduleWakeupName,
		"Schedule a wakeup: at the given time the prompt is posted to this chat and you answer it. For a one-off, "+
			"give exactly one of delay, at or cron (its next match). For a periodic wakeup, set repeat and give a cron; "+
			"it may run at most every 5 minutes.", w.schedule)
	if err != nil {
		return nil, err
	}
	list, err := utils.InferTool(ListWakeupsName,
		"List this chat's wakeups that will still fire, with their ids, crons, prompts and next runs.", w.list)
	if err != nil {
		return nil, err
	}
	update, err := utils.InferTool(UpdateWakeupName,
		"Change a wakeup's cron or prompt, stop it (enabled false: stops a periodic wakeup or cancels a one-off), "+
			"or restart a stopped periodic wakeup (enabled true).", w.update)
	if err != nil {
		return nil, err
	}
	return []tool.BaseTool{scheduleTool, list, update}, nil
}

type wakeupTools struct {
	store *store.Store
	now   func() time.Time
}

type ScheduleWakeupInput struct {
	Prompt string `json:"prompt" jsonschema:"description=What to do when waking up, written as an instruction to yourself"`
	Repeat bool   `json:"repeat,omitempty" jsonschema:"description=Wake up at every match of cron rather than once"`
	Cron   string `json:"cron,omitempty" jsonschema:"description=Standard 5-field cron (minute hour day month weekday), e.g. 0 9 * * 1-5, or @hourly/@daily/@weekly/@monthly/@every 2h"`
	// Timezone applies to cron only: delay and at are exact times.
	Timezone string `json:"timezone,omitempty" jsonschema:"description=IANA time zone the cron is in, e.g. Europe/Madrid. Defaults to UTC"`
	Delay    string `json:"delay,omitempty" jsonschema:"description=One-off only: how long from now, e.g. 20m or 3h"`
	At       string `json:"at,omitempty" jsonschema:"description=One-off only: when, as an RFC 3339 time, e.g. 2026-12-25T18:00:00Z"`
}

func (w *wakeupTools) schedule(ctx context.Context, in ScheduleWakeupInput) (string, error) {
	chatID, err := sandbox.ChatFrom(ctx)
	if err != nil {
		return "", err
	}
	now := w.now().UTC()
	prompt, err := wakeupPrompt(in.Prompt)
	if err != nil {
		return "", err
	}
	active, err := w.store.ChatWakeups(ctx, chatID, false)
	if err != nil {
		return "", err
	}
	if len(active) >= maxActiveWakeups {
		return "", fmt.Errorf("this chat already has %d wakeups; stop one with update_wakeup first", len(active))
	}

	mode, cron, tz, err := wakeupWhen(in, now)
	if err != nil {
		return "", err
	}
	if mode == domain.WakeupPeriodic {
		if err := checkGap(cron, tz, now); err != nil {
			return "", err
		}
	}
	created, err := w.store.CreateWakeup(ctx, chatID, mode, cron, tz, prompt, now)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Scheduled. Now is %s.\n%s", formatTime(now), describeWakeup(created)), nil
}

// wakeupWhen turns the input's timing into a mode, a cron and its zone.
func wakeupWhen(in ScheduleWakeupInput, now time.Time) (mode domain.WakeupMode, cron, tz string, err error) {
	given := 0
	for _, v := range []string{in.Cron, in.Delay, in.At} {
		if strings.TrimSpace(v) != "" {
			given++
		}
	}
	if in.Repeat {
		if in.Cron == "" || given != 1 {
			return "", "", "", errors.New("a periodic wakeup needs a cron, and no delay or at")
		}
		_, err := schedule.Parse(in.Cron, in.Timezone)
		return domain.WakeupPeriodic, in.Cron, in.Timezone, err
	}
	if given != 1 {
		return "", "", "", errors.New("give exactly one of delay, at or cron")
	}

	var at time.Time
	switch {
	case in.Cron != "":
		_, err := schedule.Parse(in.Cron, in.Timezone)
		return domain.WakeupOneOffPending, in.Cron, in.Timezone, err
	case in.Delay != "":
		d, err := time.ParseDuration(strings.TrimSpace(in.Delay))
		if err != nil {
			return "", "", "", fmt.Errorf("invalid delay %q: use e.g. 20m or 3h", in.Delay)
		}
		at = now.Add(d)
	default:
		var err error
		if at, err = time.Parse(time.RFC3339, strings.TrimSpace(in.At)); err != nil {
			return "", "", "", fmt.Errorf("invalid at %q: use RFC 3339, e.g. 2026-12-25T18:00:00Z", in.At)
		}
	}
	// Crons have minute resolution: round up, so it never fires early.
	if trunc := at.Truncate(time.Minute); trunc.Before(at) {
		at = trunc.Add(time.Minute)
	}
	if !at.After(now) {
		return "", "", "", errors.New("the wakeup time must be in the future")
	}
	if at.Sub(now) > maxOneOffAhead {
		return "", "", "", errors.New("one-off wakeups can be at most a year ahead")
	}
	return domain.WakeupOneOffPending, schedule.OneShot(at), schedule.DefaultTimezone, nil
}

func checkGap(cron, tz string, now time.Time) error {
	gap, err := schedule.ShortestGap(cron, tz, now)
	if err != nil {
		return err
	}
	if gap >= 0 && gap < minWakeupGap {
		return fmt.Errorf("cron %q runs every %s; periodic wakeups may run at most every %s", cron, gap, minWakeupGap)
	}
	return nil
}

func wakeupPrompt(p string) (string, error) {
	p = strings.TrimSpace(p)
	if p == "" {
		return "", errors.New("the prompt can't be empty")
	}
	if utf8.RuneCountInString(p) > maxWakeupPrompt {
		return "", fmt.Errorf("the prompt can be at most %d characters", maxWakeupPrompt)
	}
	return p, nil
}

type ListWakeupsInput struct {
	IncludeInactive bool `json:"include_inactive,omitempty" jsonschema:"description=Also list stopped periodic wakeups and finished or cancelled one-offs"`
}

func (w *wakeupTools) list(ctx context.Context, in ListWakeupsInput) (string, error) {
	chatID, err := sandbox.ChatFrom(ctx)
	if err != nil {
		return "", err
	}
	all, err := w.store.ChatWakeups(ctx, chatID, in.IncludeInactive)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Now is %s.\n", formatTime(w.now()))
	if len(all) == 0 {
		b.WriteString("No wakeups.")
	}
	for _, wk := range all {
		b.WriteString(describeWakeup(wk) + "\n")
	}
	return strings.TrimSpace(b.String()), nil
}

type UpdateWakeupInput struct {
	ID       string  `json:"id" jsonschema:"description=The wakeup's id, from list_wakeups"`
	Cron     *string `json:"cron,omitempty" jsonschema:"description=New cron, in the same format as schedule_wakeup"`
	Timezone *string `json:"timezone,omitempty" jsonschema:"description=New IANA time zone for the cron, e.g. Europe/Madrid"`
	Prompt   *string `json:"prompt,omitempty" jsonschema:"description=New prompt"`
	Enabled  *bool   `json:"enabled,omitempty" jsonschema:"description=false stops a periodic wakeup or cancels a one-off; true restarts a stopped periodic wakeup"`
}

func (w *wakeupTools) update(ctx context.Context, in UpdateWakeupInput) (string, error) {
	chatID, err := sandbox.ChatFrom(ctx)
	if err != nil {
		return "", err
	}
	now := w.now().UTC()
	change := store.WakeupChange{Cron: in.Cron, Timezone: in.Timezone, Enabled: in.Enabled}
	if in.Prompt != nil {
		p, err := wakeupPrompt(*in.Prompt)
		if err != nil {
			return "", err
		}
		change.Prompt = &p
	}
	if in.Cron != nil || in.Timezone != nil {
		if err := w.checkPeriodicGap(ctx, chatID, in, now); err != nil {
			return "", err
		}
	}
	updated, err := w.store.UpdateWakeup(ctx, chatID, in.ID, change, now)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Updated. Now is %s.\n%s", formatTime(now), describeWakeup(updated)), nil
}

// checkPeriodicGap applies the periodic limit to a new schedule for a
// periodic wakeup, whether running or stopped.
func (w *wakeupTools) checkPeriodicGap(ctx context.Context, chatID string, in UpdateWakeupInput, now time.Time) error {
	all, err := w.store.ChatWakeups(ctx, chatID, true)
	if err != nil {
		return err
	}
	for _, wk := range all {
		if wk.ID == in.ID && (wk.Mode == domain.WakeupPeriodic || wk.Mode == domain.WakeupPeriodicDisabled) {
			cron, tz := wk.Cron, wk.Timezone
			if in.Cron != nil {
				cron = *in.Cron
			}
			if in.Timezone != nil {
				tz = *in.Timezone
			}
			return checkGap(cron, tz, now)
		}
	}
	return nil
}

func describeWakeup(w domain.ChatWakeup) string {
	var b strings.Builder
	fmt.Fprintf(&b, "- %s (%s), cron %q in %s", w.ID, w.Mode, w.Cron, w.Timezone)
	if w.NextRunAt != nil {
		fmt.Fprintf(&b, ", next run %s", formatTime(*w.NextRunAt))
	}
	if w.LastRunAt != nil {
		fmt.Fprintf(&b, ", last ran %s", formatTime(*w.LastRunAt))
	}
	fmt.Fprintf(&b, ": %s", w.Prompt)
	return b.String()
}

func formatTime(t time.Time) string {
	return t.UTC().Format("Mon 2006-01-02 15:04 UTC")
}
