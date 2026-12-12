package controller

import (
	"bytes"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/performance_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestServerLogOptions(t *testing.T) {
	const levelKey = "performance_setting.log_level"
	const limitKey = "performance_setting.log_max_files"
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Option{}))
	sqlDB, err := db.DB()
	require.NoError(t, err)
	settings := performance_setting.GetPerformanceSetting()
	original := *settings
	oldDB, oldOptions := model.DB, common.OptionMap
	model.DB = db
	t.Cleanup(func() {
		model.DB, common.OptionMap = oldDB, oldOptions
		*settings = original
		performance_setting.UpdateAndSync()
		_ = sqlDB.Close()
	})
	model.InitOptionMap()
	require.Equal(t, "auto", common.OptionMap[levelKey])
	require.Equal(t, "0", common.OptionMap[limitKey])
	r := gin.New()
	r.PUT("/api/option/", UpdateOption)
	update := func(key string, value any) bool {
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
