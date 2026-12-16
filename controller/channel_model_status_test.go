package controller

import (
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

func setupChannelModelStatusControllerTestDB(t *testing.T) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	origDB := model.DB
	origSQLite := common.UsingSQLite
	origMySQL := common.UsingMySQL
	origPostgres := common.UsingPostgreSQL

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Channel{}))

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

	tagA := "tag-a"
	tagB := "tag-b"
	channels := []*model.Channel{
		{Name: "ch-empty", Key: "k1", Type: 1, Status: common.ChannelStatusEnabled, Models: "", Group: "default", Tag: &tagA},
		{Name: "ch-comma", Key: "k2", Type: 2, Status: common.ChannelStatusEnabled, Models: " , ", Group: "default", Tag: &tagB},
		{Name: "ch-configured", Key: "k3", Type: 1, Status: common.ChannelStatusEnabled, Models: "gpt-4o", Group: "default", Tag: &tagA},
	}
	for _, ch := range channels {
		require.NoError(t, db.Create(ch).Error)
	}
}

func TestGetAllChannels_ModelStatusFilter(t *testing.T) {
	setupChannelModelStatusControllerTestDB(t)

	t.Run("flat mode empty", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/channel/?model_status=empty", nil)

		GetAllChannels(c)
		require.Equal(t, http.StatusOK, recorder.Code)

		var resp struct {
			Success bool `json:"success"`
			Data    struct {
				Items      []model.Channel `json:"items"`
				Total      int64           `json:"total"`
				TypeCounts map[string]int  `json:"type_counts"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &resp))
		assert.True(t, resp.Success)
		assert.Equal(t, int64(2), resp.Data.Total)
		assert.Len(t, resp.Data.Items, 2)
		assert.Equal(t, 1, resp.Data.TypeCounts["1"])
		assert.Equal(t, 1, resp.Data.TypeCounts["2"])
	})

	t.Run("tag mode configured", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/channel/?model_status=configured&tag_mode=true", nil)

		GetAllChannels(c)
		require.Equal(t, http.StatusOK, recorder.Code)

		var resp struct {
			Success bool `json:"success"`
			Data    struct {
				Items []model.Channel `json:"items"`
				Total int64           `json:"total"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &resp))
		assert.True(t, resp.Success)
		assert.Equal(t, int64(1), resp.Data.Total)
		require.Len(t, resp.Data.Items, 1)
		assert.Equal(t, "ch-configured", resp.Data.Items[0].Name)
	})
}

func TestSearchChannels_ModelStatusFilter(t *testing.T) {
	setupChannelModelStatusControllerTestDB(t)

	t.Run("flat search empty", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/channel/search?keyword=ch-&model_status=empty", nil)

		SearchChannels(c)
		require.Equal(t, http.StatusOK, recorder.Code)

		var resp struct {
			Success bool `json:"success"`
			Data    struct {
				Items []model.Channel `json:"items"`
				Total int             `json:"total"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &resp))
		assert.True(t, resp.Success)
		assert.Equal(t, 2, resp.Data.Total)
		assert.Len(t, resp.Data.Items, 2)
	})

	t.Run("tag mode search empty", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/channel/search?keyword=ch-&model_status=empty&tag_mode=true", nil)

		SearchChannels(c)
		require.Equal(t, http.StatusOK, recorder.Code)

		var resp struct {
			Success bool `json:"success"`
			Data    struct {
				Items []model.Channel `json:"items"`
				Total int             `json:"total"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &resp))
		assert.True(t, resp.Success)
		assert.Equal(t, 2, resp.Data.Total)
		for _, item := range resp.Data.Items {
			assert.NotEqual(t, "ch-configured", item.Name)
		}
	})
}
