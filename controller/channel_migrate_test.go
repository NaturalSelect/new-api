package controller

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupChannelMigrateControllerTestDB(t *testing.T) (*model.Channel, *model.Channel) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	origDB := model.DB
	origSQLite := common.UsingSQLite
	origMySQL := common.UsingMySQL
	origPostgres := common.UsingPostgreSQL

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.Ability{}))

	model.DB = db
	common.UsingSQLite = true
	common.UsingMySQL = false
	common.UsingPostgreSQL = false
	model.InitCol()

	t.Cleanup(func() {
		model.DB = origDB
		common.UsingSQLite = origSQLite
		common.UsingMySQL = origMySQL
		common.UsingPostgreSQL = origPostgres
	})

	source := &model.Channel{
		Name:   "src",
		Key:    "sk-src",
		Type:   14,
		Status: 1,
		Models: "claude-3-5-sonnet",
		Group:  "vip",
	}
	target := &model.Channel{
		Name:   "dst",
		Key:    "sk-dst-secret",
		Type:   1,
		Status: 2,
		Models: "gpt-4o",
		Group:  "default",
	}
	require.NoError(t, db.Create(source).Error)
	require.NoError(t, db.Create(target).Error)
	return source, target
}

func TestMigrateChannelConfigController(t *testing.T) {
	source, target := setupChannelMigrateControllerTestDB(t)

	t.Run("success and redacts key", func(t *testing.T) {
		body, err := common.Marshal(MigrateChannelConfigRequest{
			SourceChannelId: source.Id,
			TargetChannelId: target.Id,
			OverwriteName:   true,
		})
		require.NoError(t, err)

		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/channel/migrate", bytes.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")

		MigrateChannelConfig(c)
		require.Equal(t, http.StatusOK, recorder.Code)

		var resp struct {
			Success bool          `json:"success"`
			Data    model.Channel `json:"data"`
		}
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &resp))
		assert.True(t, resp.Success)
		assert.Equal(t, target.Id, resp.Data.Id)
		assert.Equal(t, "", resp.Data.Key)
		assert.Equal(t, "src", resp.Data.Name)
		assert.Equal(t, 14, resp.Data.Type)
		assert.Equal(t, "claude-3-5-sonnet", resp.Data.Models)
		assert.Equal(t, "vip", resp.Data.Group)

		var persisted model.Channel
		require.NoError(t, model.DB.First(&persisted, target.Id).Error)
		assert.Equal(t, "sk-dst-secret", persisted.Key)
	})

	t.Run("reject same channel", func(t *testing.T) {
		body, err := common.Marshal(MigrateChannelConfigRequest{
			SourceChannelId: source.Id,
			TargetChannelId: source.Id,
		})
		require.NoError(t, err)

		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/channel/migrate", bytes.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")

		MigrateChannelConfig(c)
		var resp struct {
			Success bool `json:"success"`
		}
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &resp))
		assert.False(t, resp.Success)
	})

	t.Run("missing channel", func(t *testing.T) {
		body, err := common.Marshal(MigrateChannelConfigRequest{
			SourceChannelId: source.Id,
			TargetChannelId: 99999,
		})
		require.NoError(t, err)

		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/channel/migrate", bytes.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")

		MigrateChannelConfig(c)
		var resp struct {
			Success bool `json:"success"`
		}
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &resp))
		assert.False(t, resp.Success)
	})
}
