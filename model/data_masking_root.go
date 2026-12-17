package model

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	gormlogger "gorm.io/gorm/logger"
)

const (
	dataMaskingRootRowID   = 1
	dataMaskingRootKeySize = 32
)

type DataMaskingRoot struct {
	Id          int    `json:"-" gorm:"primaryKey;autoIncrement:false"`
	RootKey     string `json:"-" gorm:"type:varchar(128);not null"`
	CreatedTime int64  `json:"-" gorm:"bigint;not null;default:0"`
}

func (DataMaskingRoot) TableName() string {
	return "data_masking_roots"
}

func silentDataMaskingDB() *gorm.DB {
	// NOTE: Keep the root key out of SQL debug logs.
	return DB.Session(&gorm.Session{Logger: gormlogger.Default.LogMode(gormlogger.Silent)})
}

func decodeDataMaskingRootKey(encoded string) ([]byte, error) {
	if encoded == "" {
		return nil, errors.New("data masking root key is empty")
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, fmt.Errorf("invalid data masking root key encoding: %w", err)
	}
	if len(raw) != dataMaskingRootKeySize {
		return nil, fmt.Errorf("invalid data masking root key length: got %d, want %d", len(raw), dataMaskingRootKeySize)
	}
	return raw, nil
}

func LoadOrCreateDataMaskingRoot(isMaster bool) ([]byte, error) {
	if DB == nil {
		return nil, errors.New("database is not initialized")
	}
	db := silentDataMaskingDB()

	var row DataMaskingRoot
	err := db.Where("id = ?", dataMaskingRootRowID).First(&row).Error
	if err == nil {
		return decodeDataMaskingRootKey(row.RootKey)
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("failed to load data masking root key: %w", err)
	}
	if !isMaster {
		return nil, errors.New("data masking root key is not initialized on master node")
	}

	raw := make([]byte, dataMaskingRootKeySize)
	if _, err := rand.Read(raw); err != nil {
		return nil, fmt.Errorf("failed to generate data masking root key: %w", err)
	}
	candidate := DataMaskingRoot{
		Id:          dataMaskingRootRowID,
		RootKey:     base64.StdEncoding.EncodeToString(raw),
		CreatedTime: common.GetTimestamp(),
	}
	if err := db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "id"}},
		DoNothing: true,
	}).Create(&candidate).Error; err != nil {
		return nil, fmt.Errorf("failed to persist data masking root key: %w", err)
	}

	var winner DataMaskingRoot
	if err := db.Where("id = ?", dataMaskingRootRowID).First(&winner).Error; err != nil {
		return nil, fmt.Errorf("failed to reload data masking root key: %w", err)
	}
	return decodeDataMaskingRootKey(winner.RootKey)
}
