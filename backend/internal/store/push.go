package store

import (
	"context"
	"time"

	"gorm.io/gorm/clause"

	"github.com/cottand/ave/internal/domain"
)

// EnsurePushKeys returns the stored push keys, storing the given ones if there
// are none yet.
func (s *Store) EnsurePushKeys(ctx context.Context, generated domain.PushKeys) (domain.PushKeys, error) {
	generated.ID = 1
	db := s.db.WithContext(ctx)
	if err := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&generated).Error; err != nil {
		return domain.PushKeys{}, err
	}
	var keys domain.PushKeys
	return keys, db.First(&keys, 1).Error
}

// SavePushSubscription stores a device's subscription. A device has one, so
// saving it for another user or session moves it there.
func (s *Store) SavePushSubscription(ctx context.Context, sub domain.PushSubscription) error {
	sub.CreatedAt = time.Now().UTC()
	return s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "endpoint"}},
		DoUpdates: clause.AssignmentColumns([]string{"user_id", "session_id", "p256dh", "auth"}),
	}).Create(&sub).Error
}

func (s *Store) DeletePushSubscription(ctx context.Context, endpoint string) error {
	return s.db.WithContext(ctx).Where("endpoint = ?", endpoint).Delete(&domain.PushSubscription{}).Error
}

// DeleteUserPushSubscription forgets a device if it is the user's.
func (s *Store) DeleteUserPushSubscription(ctx context.Context, userID, endpoint string) error {
	return s.db.WithContext(ctx).Where("endpoint = ? AND user_id = ?", endpoint, userID).Delete(&domain.PushSubscription{}).Error
}

// ChatPushSubscriptions are the devices the chat's owner is signed in on.
func (s *Store) ChatPushSubscriptions(ctx context.Context, chatID string, now time.Time) ([]domain.PushSubscription, error) {
	var subs []domain.PushSubscription
	err := s.db.WithContext(ctx).
		Where("user_id = (?)", s.db.Model(&domain.Chat{}).Select("user_id").Where("id = ?", chatID)).
		Where("session_id IN (?)", s.db.Model(&domain.Session{}).Select("id").Where("expires_at > ?", now.UTC())).
		Order("created_at, endpoint").Find(&subs).Error
	return subs, err
}
