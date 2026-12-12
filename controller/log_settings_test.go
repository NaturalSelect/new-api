package controller

import (
	"bytes"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/performance_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupLogOptions(t *testing.T) func(string, any) bool {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Option{}))
	sqlDB, err := db.DB()
	require.NoError(t, err)
	oldDB, oldOptions := model.DB, common.OptionMap
	model.DB = db
	t.Cleanup(func() {
		model.DB, common.OptionMap = oldDB, oldOptions
		_ = sqlDB.Close()
	})
	model.InitOptionMap()
	r := gin.New()
	r.PUT("/api/option/", UpdateOption)
	return func(key string, value any) bool {
		t.Helper()
		body, err := common.Marshal(OptionUpdateRequest{Key: key, Value: value})
		require.NoError(t, err)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("PUT", "/api/option/", bytes.NewReader(body)))
		var response struct {
			Success bool `json:"success"`
		}
		require.NoError(t, common.Unmarshal(w.Body.Bytes(), &response))
		return response.Success
	}
}

func TestLogRetentionOptions(t *testing.T) {
	update := setupLogOptions(t)
	keys := []string{"log_retention_setting.consume_days", "log_retention_setting.warning_days", "log_retention_setting.poe_days"}
	for _, key := range keys {
		require.Equal(t, "0", common.OptionMap[key])
		for _, value := range []any{-1, 0.5, "invalid", "9223372036854775808"} {
			require.False(t, update(key, value))
		}
		require.Equal(t, "0", common.OptionMap[key])
	}
	t.Cleanup(func() {
		for _, key := range keys {
			require.NoError(t, model.UpdateOption(key, "0"))
		}
	})
	require.True(t, update(keys[0], " 030 "))
	require.True(t, update(keys[1], 7))
	require.True(t, update(keys[2], 15))
	want := operation_setting.LogRetentionSetting{ConsumeDays: 30, WarningDays: 7, PoeDays: 15}
	require.Equal(t, want, operation_setting.GetLogRetentionSetting())
	model.InitOptionMap()
	require.Equal(t, "30", common.OptionMap[keys[0]])
	require.True(t, update(keys[1], 0))
	want.WarningDays = 0
	require.Equal(t, want, operation_setting.GetLogRetentionSetting())
}

func TestServerLogOptions(t *testing.T) {
	const levelKey = "performance_setting.log_level"
	const limitKey = "performance_setting.log_max_files"
	update := setupLogOptions(t)
	db := model.DB
	settings := performance_setting.GetPerformanceSetting()
	original := *settings
	t.Cleanup(func() {
		*settings = original
		performance_setting.UpdateAndSync()
	})
	require.Equal(t, "auto", common.OptionMap[levelKey])
	require.Equal(t, "0", common.OptionMap[limitKey])
	require.False(t, update(levelKey, "verbose"))
	for _, value := range []any{-1, 1.5, "invalid"} {
		require.False(t, update(limitKey, value))
	}
	options, err := model.AllOption()
	require.NoError(t, err)
	require.Empty(t, options)
	require.True(t, update(levelKey, "warn"))
	require.False(t, common.ShouldLog(common.LogInfo))
	require.True(t, common.ShouldLog(common.LogWarn))
	require.True(t, update(limitKey, 3))
	require.Equal(t, 3, common.LogMaxFiles())
	*settings = original
	performance_setting.UpdateAndSync()
	model.InitOptionMap()
	require.Equal(t, "warn", settings.LogLevel)
	require.Equal(t, 3, common.LogMaxFiles())
	require.True(t, update(limitKey, 0))
	require.NoError(t, db.Exec("PRAGMA query_only=ON").Error)
	require.False(t, update(limitKey, 1))
	require.Zero(t, common.LogMaxFiles())
	require.Equal(t, "0", common.OptionMap[limitKey])
}
