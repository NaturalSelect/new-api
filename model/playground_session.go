package model

import (
	"errors"
	"time"

	"gorm.io/gorm"
)

const MaxPlaygroundSessionsPerUser = 500

var (
	ErrPlaygroundSessionDeleted       = errors.New("playground session has been deleted")
	ErrPlaygroundSessionLimitExceeded = errors.New("maximum number of synced playground conversations reached")
)

type PlaygroundSession struct {
	Id              int            `json:"-" gorm:"primaryKey"`
	UserId          int            `json:"-" gorm:"not null;uniqueIndex:idx_playground_user_session,priority:1;index:idx_playground_user_updated,priority:1"`
	SessionId       string         `json:"id" gorm:"type:varchar(64);not null;uniqueIndex:idx_playground_user_session,priority:2"`
	Title           string         `json:"title" gorm:"type:varchar(255);not null;default:''"`
	Pinned          bool           `json:"pinned" gorm:"not null;default:false"`
	Model           string         `json:"model" gorm:"type:varchar(255);not null;default:''"`
	MessageCount    int            `json:"message_count" gorm:"not null;default:0"`
	ConfigJson      string         `json:"-" gorm:"type:text;not null"`
	MessagesJson    string         `json:"-" gorm:"type:text;not null"`
	ClientCreatedAt int64          `json:"created_at" gorm:"type:bigint;not null;default:0"`
	ClientUpdatedAt int64          `json:"updated_at" gorm:"type:bigint;not null;default:0;index:idx_playground_user_updated,priority:2"`
	DeletedAt       gorm.DeletedAt `json:"-" gorm:"index"`
}

func (PlaygroundSession) TableName() string {
	return "playground_sessions"
}

type PlaygroundSessionSummary struct {
	Id           string `json:"id" gorm:"column:session_id"`
	Title        string `json:"title" gorm:"column:title"`
	Pinned       bool   `json:"pinned" gorm:"column:pinned"`
	Model        string `json:"model" gorm:"column:model"`
	MessageCount int    `json:"message_count" gorm:"column:message_count"`
	CreatedAt    int64  `json:"created_at" gorm:"column:client_created_at"`
	UpdatedAt    int64  `json:"updated_at" gorm:"column:client_updated_at"`
}

type PlaygroundDeletedSession struct {
	Id        string `json:"id"`
	DeletedAt int64  `json:"deleted_at"`
}

func ListPlaygroundSessionSummaries(userId int) ([]PlaygroundSessionSummary, []PlaygroundDeletedSession, error) {
	summaries := make([]PlaygroundSessionSummary, 0)
	if err := DB.Model(&PlaygroundSession{}).
		Select("session_id, title, pinned, model, message_count, client_created_at, client_updated_at").
		Where("user_id = ?", userId).
		Order("client_updated_at DESC").
		Scan(&summaries).Error; err != nil {
		return nil, nil, err
	}

	type deletedRow struct {
		SessionId string         `gorm:"column:session_id"`
		DeletedAt gorm.DeletedAt `gorm:"column:deleted_at"`
	}
	var deletedRows []deletedRow
	if err := DB.Unscoped().
		Model(&PlaygroundSession{}).
		Select("session_id, deleted_at").
		Where("user_id = ? AND deleted_at IS NOT NULL", userId).
		Scan(&deletedRows).Error; err != nil {
		return nil, nil, err
	}

	deleted := make([]PlaygroundDeletedSession, 0, len(deletedRows))
	for _, row := range deletedRows {
		if row.DeletedAt.Valid {
			deleted = append(deleted, PlaygroundDeletedSession{
				Id:        row.SessionId,
				DeletedAt: row.DeletedAt.Time.UnixMilli(),
			})
		}
	}

	return summaries, deleted, nil
}

func GetPlaygroundSessionByID(userId int, sessionId string) (*PlaygroundSession, error) {
	var session PlaygroundSession
	if err := DB.Where("user_id = ? AND session_id = ?", userId, sessionId).First(&session).Error; err != nil {
		return nil, err
	}
	return &session, nil
}

func UpsertPlaygroundSession(session *PlaygroundSession) (applied bool, currentUpdatedAt int64, err error) {
	nowMs := time.Now().UnixMilli()
	if session.ClientUpdatedAt <= 0 {
		session.ClientUpdatedAt = nowMs
	}
	if session.ClientCreatedAt <= 0 {
		session.ClientCreatedAt = session.ClientUpdatedAt
	}

	var deletedConflict bool
	txErr := DB.Transaction(func(tx *gorm.DB) error {
		var existing PlaygroundSession
		findErr := tx.Unscoped().
			Where("user_id = ? AND session_id = ?", session.UserId, session.SessionId).
			First(&existing).Error

		if errors.Is(findErr, gorm.ErrRecordNotFound) {
			var count int64
			if err := tx.Model(&PlaygroundSession{}).Where("user_id = ?", session.UserId).Count(&count).Error; err != nil {
				return err
			}
			if count >= MaxPlaygroundSessionsPerUser {
				return ErrPlaygroundSessionLimitExceeded
			}
			if err := tx.Create(session).Error; err != nil {
				return err
			}
			applied = true
			currentUpdatedAt = session.ClientUpdatedAt
			return nil
		}
		if findErr != nil {
			return findErr
		}

		if existing.DeletedAt.Valid {
			deletedAtMs := existing.DeletedAt.Time.UnixMilli()
			// NOTE: Reject stale pushes against a newer delete tombstone so deleted chats stay deleted.
			if deletedAtMs >= session.ClientUpdatedAt {
				deletedConflict = true
				applied = false
				currentUpdatedAt = deletedAtMs
				return nil
			}
			var count int64
			if err := tx.Model(&PlaygroundSession{}).Where("user_id = ?", session.UserId).Count(&count).Error; err != nil {
				return err
			}
			if count >= MaxPlaygroundSessionsPerUser {
				return ErrPlaygroundSessionLimitExceeded
			}
			if err := tx.Unscoped().
				Model(&PlaygroundSession{}).
				Where("id = ?", existing.Id).
				Updates(map[string]any{
					"title":             session.Title,
					"pinned":            session.Pinned,
					"model":             session.Model,
					"message_count":     session.MessageCount,
					"config_json":       session.ConfigJson,
					"messages_json":     session.MessagesJson,
					"client_created_at": session.ClientCreatedAt,
					"client_updated_at": session.ClientUpdatedAt,
					"deleted_at":        nil,
				}).Error; err != nil {
				return err
			}
			applied = true
			currentUpdatedAt = session.ClientUpdatedAt
			return nil
		}

		if existing.ClientUpdatedAt > session.ClientUpdatedAt {
			applied = false
			currentUpdatedAt = existing.ClientUpdatedAt
			return nil
		}

		if err := tx.Model(&PlaygroundSession{}).
			Where("id = ?", existing.Id).
			Updates(map[string]any{
				"title":             session.Title,
				"pinned":            session.Pinned,
				"model":             session.Model,
				"message_count":     session.MessageCount,
				"config_json":       session.ConfigJson,
				"messages_json":     session.MessagesJson,
				"client_created_at": session.ClientCreatedAt,
				"client_updated_at": session.ClientUpdatedAt,
			}).Error; err != nil {
			return err
		}
		applied = true
		currentUpdatedAt = session.ClientUpdatedAt
		return nil
	})

	if txErr != nil {
		return false, 0, txErr
	}
	if deletedConflict {
		return false, currentUpdatedAt, ErrPlaygroundSessionDeleted
	}
	return applied, currentUpdatedAt, nil
}

func DeletePlaygroundSession(userId int, sessionId string) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		var existing PlaygroundSession
		err := tx.Where("user_id = ? AND session_id = ?", userId, sessionId).First(&existing).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		// NOTE: Clear JSON payloads before soft-deleting so base64 media storage is reclaimed immediately.
		if err := tx.Model(&PlaygroundSession{}).
			Where("id = ?", existing.Id).
			Updates(map[string]any{
				"config_json":   "",
				"messages_json": "",
				"message_count": 0,
			}).Error; err != nil {
			return err
		}
		return tx.Delete(&existing).Error
	})
}

func deletePlaygroundSessionsByUserId(tx *gorm.DB, userId int) error {
	return tx.Unscoped().Where("user_id = ?", userId).Delete(&PlaygroundSession{}).Error
}
