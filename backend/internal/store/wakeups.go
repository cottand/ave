package store

import (
	"cmp"
	"context"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/cottand/ave/internal/domain"
	"github.com/cottand/ave/internal/id"
	"github.com/cottand/ave/internal/schedule"
)

var (
	ErrWakeupNotFound = errors.New("wakeup not found")
	// ErrWakeupFinished means a one-off wakeup already ran or was cancelled.
	ErrWakeupFinished = errors.New("this one-off wakeup already ran or was cancelled; schedule a new one instead")
)

var activeModes = []domain.WakeupMode{domain.WakeupPeriodic, domain.WakeupOneOffPending}

// CreateWakeup schedules a wakeup in a chat, firing first at its cron's next
// match after now. An empty timezone means UTC.
func (s *Store) CreateWakeup(ctx context.Context, chatID string, mode domain.WakeupMode, cron, timezone, prompt string, now time.Time) (domain.ChatWakeup, error) {
	cron, timezone = schedule.Normalize(cron), cmp.Or(strings.TrimSpace(timezone), schedule.DefaultTimezone)
	next, err := schedule.Next(cron, timezone, now)
	if err != nil {
		return domain.ChatWakeup{}, err
	}
	w := domain.ChatWakeup{ID: id.New(domain.WakeupIDName), ChatID: chatID, Cron: cron, Timezone: timezone, Mode: mode, Prompt: prompt, NextRunAt: &next}
	return w, s.db.WithContext(ctx).Create(&w).Error
}

// ChatWakeups lists a chat's wakeups, oldest first: only those that will
// still fire, unless includeInactive.
func (s *Store) ChatWakeups(ctx context.Context, chatID string, includeInactive bool) ([]domain.ChatWakeup, error) {
	q := s.db.WithContext(ctx).Where("chat_id = ?", chatID)
	if !includeInactive {
		q = q.Where("mode IN ?", activeModes)
	}
	var out []domain.ChatWakeup
	return out, q.Order("created_at, id").Find(&out).Error
}

// WakeupChange is an edit to a wakeup; nil fields are left as they are.
type WakeupChange struct {
	Cron     *string
	Timezone *string
	Prompt   *string
	Enabled  *bool
}

// UpdateWakeup edits a wakeup. Disabling stops a periodic wakeup or cancels a
// pending one-off; enabling restarts a stopped periodic wakeup.
func (s *Store) UpdateWakeup(ctx context.Context, chatID, wakeupID string, change WakeupChange, now time.Time) (domain.ChatWakeup, error) {
	var w domain.ChatWakeup
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		err := tx.Where("chat_id = ? AND id = ?", chatID, wakeupID).First(&w).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrWakeupNotFound
		}
		if err != nil {
			return err
		}
		if w.Mode == domain.WakeupOneOffCompleted || w.Mode == domain.WakeupOneOffCancelled {
			return ErrWakeupFinished
		}

		if change.Cron != nil {
			w.Cron = schedule.Normalize(*change.Cron)
		}
		if change.Timezone != nil {
			w.Timezone = cmp.Or(strings.TrimSpace(*change.Timezone), schedule.DefaultTimezone)
		}
		if _, err := schedule.Parse(w.Cron, w.Timezone); err != nil {
			return err
		}
		if change.Prompt != nil {
			w.Prompt = *change.Prompt
		}
		if change.Enabled != nil {
			switch {
			case !*change.Enabled && w.Mode == domain.WakeupPeriodic:
				w.Mode = domain.WakeupPeriodicDisabled
			case !*change.Enabled && w.Mode == domain.WakeupOneOffPending:
				w.Mode = domain.WakeupOneOffCancelled
			case *change.Enabled && w.Mode == domain.WakeupPeriodicDisabled:
				w.Mode = domain.WakeupPeriodic
			}
		}

		w.NextRunAt = nil
		if w.Mode.Active() {
			next, err := schedule.Next(w.Cron, w.Timezone, now)
			if err != nil {
				return err
			}
			w.NextRunAt = &next
		}
		return tx.Save(&w).Error
	})
	return w, err
}

// DueWakeups are the wakeups, across chats, due to fire at now.
func (s *Store) DueWakeups(ctx context.Context, now time.Time) ([]domain.ChatWakeup, error) {
	var out []domain.ChatWakeup
	err := s.db.WithContext(ctx).
		Where("mode IN ? AND next_run_at <= ?", activeModes, now).
		Order("next_run_at, id").Find(&out).Error
	return out, err
}

// FireWakeup posts a due wakeup's prompt to its chat as a message from the
// chat's owner, for the agent to answer, and schedules its next run: the next
// match after now, so runs missed while ave was down fire once. A wakeup
// whose last message no turn has claimed yet skips this run rather than
// piling up. fired reports whether a message was posted.
func (s *Store) FireWakeup(ctx context.Context, wakeupID string, now time.Time, choice domain.Choice) (fired bool, err error) {
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var w domain.ChatWakeup
		err := tx.Where("id = ? AND mode IN ? AND next_run_at <= ?", wakeupID, activeModes, now).First(&w).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			// Changed or stopped since it was found due.
			return nil
		}
		if err != nil {
			return err
		}

		var unclaimed int64
		if err := tx.Model(&domain.UserMessage{}).
			Where("wakeup_id = ? AND turn_id IS NULL", w.ID).Count(&unclaimed).Error; err != nil {
			return err
		}
		if unclaimed == 0 {
			var chat domain.Chat
			if err := tx.First(&chat, "id = ?", w.ChatID).Error; err != nil {
				return err
			}
			// A wakeup is dated in the user's latest time zone: its own is only
			// the one its cron is in.
			var last domain.UserMessage
			err := tx.Where("chat_id = ? AND wakeup_id IS NULL AND timezone != ''", w.ChatID).
				Order("timestamp DESC").Limit(1).Find(&last).Error
			if err != nil {
				return err
			}
			m := domain.UserMessage{
				ID:        id.New(domain.UserMessageIDName),
				Timestamp: now.UTC(),
				Text:      w.Prompt,
				Timezone:  last.Timezone,
				ChatID:    w.ChatID,
				UserID:    chat.UserID,
				Kind:      choice.Kind,
				Model:     choice.Model,
				Effort:    choice.Effort,
				WakeupID:  &w.ID,
			}
			if err := tx.Create(&m).Error; err != nil {
				return err
			}
			if err := index(tx, m.ChatID, SearchEntry{SourceID: m.ID, Kind: SearchUser, At: m.Timestamp, Text: m.Text}); err != nil {
				return err
			}
			fired = true
			ran := now.UTC()
			w.LastRunAt = &ran
		}

		if w.Mode == domain.WakeupOneOffPending {
			w.Mode = domain.WakeupOneOffCompleted
			w.NextRunAt = nil
		} else {
			next, err := schedule.Next(w.Cron, w.Timezone, now)
			if err != nil {
				return err
			}
			w.NextRunAt = &next
		}
		return tx.Save(&w).Error
	})
	return fired, err
}
