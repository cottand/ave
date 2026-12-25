// Package wakeups fires the agent's scheduled wakeups.
package wakeups

import (
	"context"
	"log/slog"
	"time"

	"github.com/cottand/ave/internal/agent"
	"github.com/cottand/ave/internal/store"
)

// DefaultInterval is how often due wakeups are checked; a wakeup fires within
// this long of its time.
const DefaultInterval = 15 * time.Second

// Scheduler posts each due wakeup's prompt to its chat and starts a turn to
// answer it.
type Scheduler struct {
	Store  *store.Store
	Agents *agent.Registry
	// Kick starts a turn for the chat's unanswered messages.
	Kick func(chatID string)
	// Publish tells the chat's viewers it changed.
	Publish  func(chatID string)
	Interval time.Duration
	Now      func() time.Time
}

// Run checks for due wakeups now and every Interval until ctx ends.
func (s *Scheduler) Run(ctx context.Context) {
	interval := s.Interval
	if interval <= 0 {
		interval = DefaultInterval
	}
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		s.FireDue(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// FireDue fires every wakeup due now.
func (s *Scheduler) FireDue(ctx context.Context) {
	now := time.Now()
	if s.Now != nil {
		now = s.Now()
	}
	due, err := s.Store.DueWakeups(ctx, now)
	if err != nil {
		slog.Error("finding due wakeups", "err", err)
		return
	}
	for _, w := range due {
		log := slog.With("chat", w.ChatID, "wakeup", w.ID)
		settings, err := s.Store.ChatSettings(ctx, w.ChatID)
		if err != nil {
			log.Error("loading chat settings for wakeup", "err", err)
			continue
		}
		ch := s.Agents.FromSettings(settings)
		fired, err := s.Store.FireWakeup(ctx, w.ID, now, store.Choice{Kind: ch.Kind, Model: ch.Model, Effort: ch.Effort})
		if err != nil {
			log.Error("firing wakeup", "err", err)
			continue
		}
		if fired {
			log.Info("wakeup fired")
		} else {
			log.Info("wakeup skipped: its last message is still unanswered")
		}
		s.Publish(w.ChatID)
		s.Kick(w.ChatID)
	}
}
