package model

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/setting/operation_setting"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const MaxPlaygroundSessionsPerUser = operation_setting.DefaultPlaygroundMaxSessionsPerUser

var (
	ErrPlaygroundSessionDeleted       = errors.New("playground session has been deleted")
	ErrPlaygroundSessionLimitExceeded = errors.New("maximum number of synced playground conversations reached")
)

type PlaygroundSession struct {
	Id              int            `json:"-" gorm:"primaryKey"`
	UserId          int            `json:"-" gorm:"not null;uniqueIndex:idx_playground_user_session,priority:1;index:idx_playground_user_updated,priority:1"`
	SessionId       string         `json:"id" gorm:"type:varchar(64);not null;uniqueIndex:idx_playground_user_session,priority:2"`
	Title           string         `json:"title" gorm:"type:varchar(255);not null;default:''"`
	FolderId        string         `json:"folder_id" gorm:"type:varchar(64);not null;default:''"`
	Pinned          bool           `json:"pinned" gorm:"not null;default:false;index:idx_playground_ttl,priority:1"`
	Model           string         `json:"model" gorm:"type:varchar(255);not null;default:''"`
	MessageCount    int            `json:"message_count" gorm:"not null;default:0"`
	ConfigJson      string         `json:"-" gorm:"type:text;not null"`
	MessagesJson    string         `json:"-" gorm:"type:text;not null"`
	ClientCreatedAt int64          `json:"created_at" gorm:"type:bigint;not null;default:0"`
	ClientUpdatedAt int64          `json:"updated_at" gorm:"type:bigint;not null;default:0;index:idx_playground_user_updated,priority:2;index:idx_playground_ttl,priority:2"`
	DeletedAt       gorm.DeletedAt `json:"-" gorm:"index"`
}

func (PlaygroundSession) TableName() string {
	return "playground_sessions"
}

type PlaygroundSessionSummary struct {
	Id           string `json:"id" gorm:"column:session_id"`
	Title        string `json:"title" gorm:"column:title"`
	FolderId     string `json:"folder_id" gorm:"column:folder_id"`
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
		Select("session_id, title, folder_id, pinned, model, message_count, client_created_at, client_updated_at").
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

func checkPlaygroundSessionLimit(tx *gorm.DB, userId int) error {
	maxSessions := operation_setting.GetPlaygroundMaxSessionsPerUser()
	if maxSessions <= 0 {
		return nil
	}
	var count int64
	if err := tx.Model(&PlaygroundSession{}).Where("user_id = ?", userId).Count(&count).Error; err != nil {
		return err
	}
	if count >= int64(maxSessions) {
		return fmt.Errorf("%w (%d)", ErrPlaygroundSessionLimitExceeded, maxSessions)
	}
	return nil
}

func isPlaygroundDuplicateKeyError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "idx_playground_user_session") ||
		strings.Contains(msg, "idx_playground_user_folder") ||
		strings.Contains(msg, "sqlstate 23505") ||
		strings.Contains(msg, "duplicate key") ||
		strings.Contains(msg, "duplicate entry") ||
		strings.Contains(msg, "error 1062") ||
		strings.Contains(msg, "unique constraint failed")
}

func UpsertPlaygroundSession(session *PlaygroundSession) (applied bool, currentUpdatedAt int64, err error) {
	nowMs := time.Now().UnixMilli()
	if session.ClientUpdatedAt <= 0 {
		session.ClientUpdatedAt = nowMs
	}
	if session.ClientCreatedAt <= 0 {
		session.ClientCreatedAt = session.ClientUpdatedAt
	}

	const maxAttempts = 3
	for attempt := 0; attempt < maxAttempts; attempt++ {
		applied = false
		currentUpdatedAt = 0
		var deletedConflict bool
		var conflictRetry bool

		txErr := DB.Transaction(func(tx *gorm.DB) error {
			var existing PlaygroundSession
			findErr := tx.Unscoped().
				Where("user_id = ? AND session_id = ?", session.UserId, session.SessionId).
				First(&existing).Error

			if errors.Is(findErr, gorm.ErrRecordNotFound) {
				if err := checkPlaygroundSessionLimit(tx, session.UserId); err != nil {
					return err
				}
				toInsert := *session
				// NOTE: Use DoNothing + fresh-transaction retry so concurrent inserts never abort PostgreSQL transactions or hit stale snapshots on MySQL REPEATABLE READ.
				res := tx.Clauses(clause.OnConflict{
					Columns:   []clause.Column{{Name: "user_id"}, {Name: "session_id"}},
					DoNothing: true,
				}).Create(&toInsert)
				if res.Error != nil {
					return res.Error
				}
				if res.RowsAffected == 0 {
					conflictRetry = true
					return nil
				}
				session.Id = toInsert.Id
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
				if err := checkPlaygroundSessionLimit(tx, session.UserId); err != nil {
					return err
				}
				if err := tx.Unscoped().
					Model(&PlaygroundSession{}).
					Where("id = ?", existing.Id).
					Updates(map[string]any{
						"title":             session.Title,
						"folder_id":         session.FolderId,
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

			res := tx.Model(&PlaygroundSession{}).
				Where("id = ? AND client_updated_at <= ?", existing.Id, session.ClientUpdatedAt).
				Updates(map[string]any{
					"title":             session.Title,
					"folder_id":         session.FolderId,
					"pinned":            session.Pinned,
					"model":             session.Model,
					"message_count":     session.MessageCount,
					"config_json":       session.ConfigJson,
					"messages_json":     session.MessagesJson,
					"client_created_at": session.ClientCreatedAt,
					"client_updated_at": session.ClientUpdatedAt,
				})
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected == 0 {
				var latest PlaygroundSession
				if reErr := tx.Unscoped().Where("id = ?", existing.Id).First(&latest).Error; reErr == nil {
					if latest.DeletedAt.Valid && latest.DeletedAt.Time.UnixMilli() >= session.ClientUpdatedAt {
						deletedConflict = true
						applied = false
						currentUpdatedAt = latest.DeletedAt.Time.UnixMilli()
						return nil
					}
					if latest.ClientUpdatedAt > session.ClientUpdatedAt {
						applied = false
						currentUpdatedAt = latest.ClientUpdatedAt
						return nil
					}
				}
			}
			applied = true
			currentUpdatedAt = session.ClientUpdatedAt
			return nil
		})

		if txErr != nil {
			if attempt+1 < maxAttempts && isPlaygroundDuplicateKeyError(txErr) {
				continue
			}
			return false, 0, txErr
		}
		if conflictRetry {
			continue
		}
		if deletedConflict {
			return false, currentUpdatedAt, ErrPlaygroundSessionDeleted
		}
		return applied, currentUpdatedAt, nil
	}
	return false, 0, errors.New("concurrent playground session upsert conflict")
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
				"folder_id":     "",
				"config_json":   "",
				"messages_json": "",
				"message_count": 0,
			}).Error; err != nil {
			return err
		}
		return tx.Delete(&existing).Error
	})
}

// NOTE: Soft-delete with cleared payloads instead of hard-deleting so offline clients see tombstones and never resurrect expired chats.
func CleanupExpiredPlaygroundSessions(cutoffMs int64, batch int) (int64, error) {
	if cutoffMs <= 0 {
		return 0, nil
	}
	if batch <= 0 {
		batch = 200
	}
	var total int64
	for {
		var ids []int
		if err := DB.Model(&PlaygroundSession{}).
			Where("pinned = ? AND client_updated_at < ?", false, cutoffMs).
			Order("id ASC").
			Limit(batch).
			Pluck("id", &ids).Error; err != nil {
			return total, err
		}
		if len(ids) == 0 {
			break
		}
		now := gorm.DeletedAt{Time: time.Now(), Valid: true}
		// NOTE: Re-check pinned and client_updated_at in the update predicate to avoid reclaiming a session pinned or updated concurrently.
		res := DB.Model(&PlaygroundSession{}).
			Where("id IN ? AND pinned = ? AND client_updated_at < ?", ids, false, cutoffMs).
			Updates(map[string]any{
				"folder_id":     "",
				"config_json":   "",
				"messages_json": "",
				"message_count": 0,
				"deleted_at":    now,
			})
		if res.Error != nil {
			return total, res.Error
		}
		total += res.RowsAffected
		if len(ids) < batch || res.RowsAffected == 0 {
			break
		}
	}
	return total, nil
}

func deletePlaygroundSessionsByUserId(tx *gorm.DB, userId int) error {
	return tx.Unscoped().Where("user_id = ?", userId).Delete(&PlaygroundSession{}).Error
}
