package model

import (
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const MaxPlaygroundFoldersPerUser = 100

var (
	ErrPlaygroundFolderDeleted       = errors.New("playground folder has been deleted")
	ErrPlaygroundFolderLimitExceeded = errors.New("maximum number of playground folders reached")
)

type PlaygroundFolder struct {
	Id              int            `json:"-" gorm:"primaryKey"`
	UserId          int            `json:"-" gorm:"not null;uniqueIndex:idx_playground_user_folder,priority:1;index:idx_playground_folder_user_updated,priority:1"`
	FolderId        string         `json:"id" gorm:"type:varchar(64);not null;uniqueIndex:idx_playground_user_folder,priority:2"`
	Name            string         `json:"name" gorm:"type:varchar(255);not null;default:''"`
	ClientCreatedAt int64          `json:"created_at" gorm:"type:bigint;not null;default:0"`
	ClientUpdatedAt int64          `json:"updated_at" gorm:"type:bigint;not null;default:0;index:idx_playground_folder_user_updated,priority:2"`
	DeletedAt       gorm.DeletedAt `json:"-" gorm:"index"`
}

func (PlaygroundFolder) TableName() string {
	return "playground_folders"
}

type PlaygroundFolderSummary struct {
	Id        string `json:"id" gorm:"column:folder_id"`
	Name      string `json:"name" gorm:"column:name"`
	CreatedAt int64  `json:"created_at" gorm:"column:client_created_at"`
	UpdatedAt int64  `json:"updated_at" gorm:"column:client_updated_at"`
}

type PlaygroundDeletedFolder struct {
	Id        string `json:"id"`
	DeletedAt int64  `json:"deleted_at"`
}

func ListPlaygroundFolders(userId int) ([]PlaygroundFolderSummary, []PlaygroundDeletedFolder, error) {
	folders := make([]PlaygroundFolderSummary, 0)
	if err := DB.Model(&PlaygroundFolder{}).
		Select("folder_id, name, client_created_at, client_updated_at").
		Where("user_id = ?", userId).
		Order("client_created_at ASC, id ASC").
		Scan(&folders).Error; err != nil {
		return nil, nil, err
	}

	type deletedRow struct {
		FolderId  string         `gorm:"column:folder_id"`
		DeletedAt gorm.DeletedAt `gorm:"column:deleted_at"`
	}
	var deletedRows []deletedRow
	if err := DB.Unscoped().
		Model(&PlaygroundFolder{}).
		Select("folder_id, deleted_at").
		Where("user_id = ? AND deleted_at IS NOT NULL", userId).
		Scan(&deletedRows).Error; err != nil {
		return nil, nil, err
	}

	deleted := make([]PlaygroundDeletedFolder, 0, len(deletedRows))
	for _, row := range deletedRows {
		if row.DeletedAt.Valid {
			deleted = append(deleted, PlaygroundDeletedFolder{
				Id:        row.FolderId,
				DeletedAt: row.DeletedAt.Time.UnixMilli(),
			})
		}
	}

	return folders, deleted, nil
}

func checkPlaygroundFolderLimit(tx *gorm.DB, userId int) error {
	if MaxPlaygroundFoldersPerUser <= 0 {
		return nil
	}
	var count int64
	if err := tx.Model(&PlaygroundFolder{}).Where("user_id = ?", userId).Count(&count).Error; err != nil {
		return err
	}
	if count >= int64(MaxPlaygroundFoldersPerUser) {
		return fmt.Errorf("%w (%d)", ErrPlaygroundFolderLimitExceeded, MaxPlaygroundFoldersPerUser)
	}
	return nil
}

func UpsertPlaygroundFolder(folder *PlaygroundFolder) (applied bool, currentUpdatedAt int64, err error) {
	nowMs := time.Now().UnixMilli()
	if folder.ClientUpdatedAt <= 0 {
		folder.ClientUpdatedAt = nowMs
	}
	if folder.ClientCreatedAt <= 0 {
		folder.ClientCreatedAt = folder.ClientUpdatedAt
	}

	const maxAttempts = 3
	for attempt := 0; attempt < maxAttempts; attempt++ {
		applied = false
		currentUpdatedAt = 0
		var deletedConflict bool
		var conflictRetry bool

		txErr := DB.Transaction(func(tx *gorm.DB) error {
			var existing PlaygroundFolder
			findErr := tx.Unscoped().
				Where("user_id = ? AND folder_id = ?", folder.UserId, folder.FolderId).
				First(&existing).Error

			if errors.Is(findErr, gorm.ErrRecordNotFound) {
				if err := checkPlaygroundFolderLimit(tx, folder.UserId); err != nil {
					return err
				}
				toInsert := *folder
				// NOTE: Use DoNothing + retry so concurrent inserts do not abort PostgreSQL transactions or hit stale snapshots on MySQL REPEATABLE READ.
				res := tx.Clauses(clause.OnConflict{
					Columns:   []clause.Column{{Name: "user_id"}, {Name: "folder_id"}},
					DoNothing: true,
				}).Create(&toInsert)
				if res.Error != nil {
					return res.Error
				}
				if res.RowsAffected == 0 {
					conflictRetry = true
					return nil
				}
				folder.Id = toInsert.Id
				applied = true
				currentUpdatedAt = folder.ClientUpdatedAt
				return nil
			}
			if findErr != nil {
				return findErr
			}

			if existing.DeletedAt.Valid {
				deletedAtMs := existing.DeletedAt.Time.UnixMilli()
				// NOTE: Reject stale pushes against a newer delete tombstone so deleted folders stay deleted.
				if deletedAtMs >= folder.ClientUpdatedAt {
					deletedConflict = true
					applied = false
					currentUpdatedAt = deletedAtMs
					return nil
				}
				if err := checkPlaygroundFolderLimit(tx, folder.UserId); err != nil {
					return err
				}
				if err := tx.Unscoped().
					Model(&PlaygroundFolder{}).
					Where("id = ?", existing.Id).
					Updates(map[string]any{
						"name":              folder.Name,
						"client_created_at": folder.ClientCreatedAt,
						"client_updated_at": folder.ClientUpdatedAt,
						"deleted_at":        nil,
					}).Error; err != nil {
					return err
				}
				applied = true
				currentUpdatedAt = folder.ClientUpdatedAt
				return nil
			}

			if existing.ClientUpdatedAt > folder.ClientUpdatedAt {
				applied = false
				currentUpdatedAt = existing.ClientUpdatedAt
				return nil
			}

			res := tx.Model(&PlaygroundFolder{}).
				Where("id = ? AND client_updated_at <= ?", existing.Id, folder.ClientUpdatedAt).
				Updates(map[string]any{
					"name":              folder.Name,
					"client_created_at": folder.ClientCreatedAt,
					"client_updated_at": folder.ClientUpdatedAt,
				})
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected == 0 {
				var latest PlaygroundFolder
				if reErr := tx.Unscoped().Where("id = ?", existing.Id).First(&latest).Error; reErr == nil {
					if latest.DeletedAt.Valid && latest.DeletedAt.Time.UnixMilli() >= folder.ClientUpdatedAt {
						deletedConflict = true
						applied = false
						currentUpdatedAt = latest.DeletedAt.Time.UnixMilli()
						return nil
					}
					if latest.ClientUpdatedAt > folder.ClientUpdatedAt {
						applied = false
						currentUpdatedAt = latest.ClientUpdatedAt
						return nil
					}
				}
			}
			applied = true
			currentUpdatedAt = folder.ClientUpdatedAt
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
			return false, currentUpdatedAt, ErrPlaygroundFolderDeleted
		}
		return applied, currentUpdatedAt, nil
	}
	return false, 0, errors.New("concurrent playground folder upsert conflict")
}

func DeletePlaygroundFolder(userId int, folderId string) error {
	nowMs := time.Now().UnixMilli()
	return DB.Transaction(func(tx *gorm.DB) error {
		// NOTE: Dissolve contained sessions into uncategorized and advance client_updated_at using ANSI SQL compatible with SQLite, MySQL, and PostgreSQL.
		if err := tx.Model(&PlaygroundSession{}).
			Where("user_id = ? AND folder_id = ? AND client_updated_at < ?", userId, folderId, nowMs).
			Updates(map[string]any{
				"folder_id":         "",
				"client_updated_at": nowMs,
			}).Error; err != nil {
			return err
		}
		if err := tx.Model(&PlaygroundSession{}).
			Where("user_id = ? AND folder_id = ? AND client_updated_at >= ?", userId, folderId, nowMs).
			Updates(map[string]any{
				"folder_id":         "",
				"client_updated_at": gorm.Expr("client_updated_at + 1"),
			}).Error; err != nil {
			return err
		}

		var existing PlaygroundFolder
		err := tx.Where("user_id = ? AND folder_id = ?", userId, folderId).First(&existing).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		return tx.Delete(&existing).Error
	})
}

func deletePlaygroundFoldersByUserId(tx *gorm.DB, userId int) error {
	return tx.Unscoped().Where("user_id = ?", userId).Delete(&PlaygroundFolder{}).Error
}
