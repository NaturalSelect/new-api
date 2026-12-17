package model

import (
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupDataMaskingRootTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	oldDB := DB
	DB = db
	t.Cleanup(func() {
		DB = oldDB
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	require.NoError(t, db.AutoMigrate(&DataMaskingRoot{}))
	return db
}

func TestLoadOrCreateDataMaskingRoot_ConcurrentAndRestart(t *testing.T) {
	setupDataMaskingRootTestDB(t)

	const workers = 8
	results := make([][]byte, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx], errs[idx] = LoadOrCreateDataMaskingRoot(true)
		}(i)
	}
	wg.Wait()

	for i := 0; i < workers; i++ {
		require.NoError(t, errs[i])
		require.Len(t, results[i], 32)
		require.Equal(t, results[0], results[i])
	}

	reloaded, err := LoadOrCreateDataMaskingRoot(false)
	require.NoError(t, err)
	require.Equal(t, results[0], reloaded)
}

func TestLoadOrCreateDataMaskingRoot_NonMasterFailsWhenMissing(t *testing.T) {
	setupDataMaskingRootTestDB(t)

	_, err := LoadOrCreateDataMaskingRoot(false)
	require.Error(t, err)
}

func TestLoadOrCreateDataMaskingRoot_CorruptedKeyFails(t *testing.T) {
	db := setupDataMaskingRootTestDB(t)
	require.NoError(t, db.Create(&DataMaskingRoot{
		Id:      1,
		RootKey: "not-valid-base64!!!",
	}).Error)

	_, err := LoadOrCreateDataMaskingRoot(true)
	require.Error(t, err)
}
