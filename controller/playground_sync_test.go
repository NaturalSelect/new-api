package controller

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type playgroundSyncAPIEnvelope struct {
	Success bool            `json:"success"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

func setupPlaygroundSyncTestRouter(t *testing.T) (*gin.Engine, func()) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	origDB := model.DB
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.PlaygroundSession{}, &model.PlaygroundFolder{}))
	model.DB = db

	r := gin.New()
	r.Use(func(c *gin.Context) {
		if uid := c.GetHeader("X-Test-User-Id"); uid != "" {
			var id int
			if err := common.UnmarshalJsonStr(uid, &id); err == nil {
				c.Set("id", id)
			}
		}
		c.Next()
	})
	r.GET("/api/user/playground/sessions", ListPlaygroundSessions)
	r.GET("/api/user/playground/sessions/:id", GetPlaygroundSession)
	r.PUT("/api/user/playground/sessions/:id", UpsertPlaygroundSession)
	r.DELETE("/api/user/playground/sessions/:id", DeletePlaygroundSession)
	r.PUT("/api/user/playground/folders/:id", UpsertPlaygroundFolder)
	r.DELETE("/api/user/playground/folders/:id", DeletePlaygroundFolder)

	return r, func() {
		model.DB = origDB
	}
}

func performSyncReq(t *testing.T, r *gin.Engine, method, path, userId, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	if userId != "" {
		req.Header.Set("X-Test-User-Id", userId)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestPlaygroundSyncFullLifecycleAndBase64Preservation(t *testing.T) {
	r, cleanup := setupPlaygroundSyncTestRouter(t)
	defer cleanup()

	now := time.Now().UnixMilli()
	base64Payload := "data:image/png;base64," + strings.Repeat("AAAA", 1024)
	upsertBody := `{
		"title": "Multimodal test",
		"pinned": true,
		"created_at": ` + strconv.FormatInt(now-2000, 10) + `,
		"updated_at": ` + strconv.FormatInt(now-1000, 10) + `,
		"config": {"model": "gemini-2.5-pro", "stream": true},
		"messages": [{"id": "m1", "role": "user", "versions": [{"id": "v1", "content": "hi", "attachments": [{"id": "a1", "dataUrl": "` + base64Payload + `"}]}]}]
	}`

	// Upsert session
	w := performSyncReq(t, r, http.MethodPut, "/api/user/playground/sessions/s-alpha", "10", upsertBody)
	require.Equal(t, http.StatusOK, w.Code)
	var env playgroundSyncAPIEnvelope
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &env))
	require.True(t, env.Success, env.Message)

	var upsertRes playgroundSessionUpsertResponse
	require.NoError(t, common.Unmarshal(env.Data, &upsertRes))
	assert.Equal(t, "s-alpha", upsertRes.Id)
	assert.True(t, upsertRes.Applied)
	assert.False(t, upsertRes.Deleted)

	// List summaries (must extract model & message_count without returning heavy message bodies)
	w = performSyncReq(t, r, http.MethodGet, "/api/user/playground/sessions", "10", "")
	require.Equal(t, http.StatusOK, w.Code)
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &env))
	require.True(t, env.Success)
	assert.NotContains(t, w.Body.String(), base64Payload)

	var listRes playgroundSessionListResponse
	require.NoError(t, common.Unmarshal(env.Data, &listRes))
	require.Len(t, listRes.Sessions, 1)
	assert.Equal(t, "s-alpha", listRes.Sessions[0].Id)
	assert.Equal(t, "gemini-2.5-pro", listRes.Sessions[0].Model)
	assert.Equal(t, 1, listRes.Sessions[0].MessageCount)
	assert.True(t, listRes.Sessions[0].Pinned)

	// Get detail (must preserve full base64 attachment verbatim)
	w = performSyncReq(t, r, http.MethodGet, "/api/user/playground/sessions/s-alpha", "10", "")
	require.Equal(t, http.StatusOK, w.Code)
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &env))
	require.True(t, env.Success)
	var detailRes playgroundSessionDetailResponse
	require.NoError(t, common.Unmarshal(env.Data, &detailRes))
	assert.Equal(t, "s-alpha", detailRes.Id)
	assert.Contains(t, string(detailRes.Messages), base64Payload)

	// Cross-user isolation: user 20 cannot read user 10's session
	w = performSyncReq(t, r, http.MethodGet, "/api/user/playground/sessions/s-alpha", "20", "")
	assert.Equal(t, http.StatusNotFound, w.Code)

	// Delete session
	w = performSyncReq(t, r, http.MethodDelete, "/api/user/playground/sessions/s-alpha", "10", "")
	require.Equal(t, http.StatusOK, w.Code)
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &env))
	require.True(t, env.Success)

	// Subsequent GET returns 404
	w = performSyncReq(t, r, http.MethodGet, "/api/user/playground/sessions/s-alpha", "10", "")
	assert.Equal(t, http.StatusNotFound, w.Code)

	// Stale PUT against tombstone reports deleted=true, applied=false
	w = performSyncReq(t, r, http.MethodPut, "/api/user/playground/sessions/s-alpha", "10", upsertBody)
	require.Equal(t, http.StatusOK, w.Code)
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &env))
	require.True(t, env.Success)
	require.NoError(t, common.Unmarshal(env.Data, &upsertRes))
	assert.False(t, upsertRes.Applied)
	assert.True(t, upsertRes.Deleted)
}

func TestPlaygroundSyncValidationAndAuth(t *testing.T) {
	r, cleanup := setupPlaygroundSyncTestRouter(t)
	defer cleanup()

	// Unauthenticated request fails
	w := performSyncReq(t, r, http.MethodGet, "/api/user/playground/sessions", "", "")
	var env playgroundSyncAPIEnvelope
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &env))
	assert.False(t, env.Success)

	// Invalid JSON body
	w = performSyncReq(t, r, http.MethodPut, "/api/user/playground/sessions/s1", "10", "{not-json")
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &env))
	assert.False(t, env.Success)

	// Non-object config
	w = performSyncReq(t, r, http.MethodPut, "/api/user/playground/sessions/s1", "10", `{"config":[1,2,3],"messages":[]}`)
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &env))
	assert.False(t, env.Success)

	// Non-array messages
	w = performSyncReq(t, r, http.MethodPut, "/api/user/playground/sessions/s1", "10", `{"config":{},"messages":{"bad":true}}`)
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &env))
	assert.False(t, env.Success)

	// Session ID > 64 chars
	longId := strings.Repeat("x", 65)
	w = performSyncReq(t, r, http.MethodPut, "/api/user/playground/sessions/"+longId, "10", `{"config":{},"messages":[]}`)
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &env))
	assert.False(t, env.Success)
}

func TestPlaygroundSyncEnforcesConfiguredSessionSizeLimit(t *testing.T) {
	r, cleanup := setupPlaygroundSyncTestRouter(t)
	defer cleanup()

	setting := operation_setting.GetPlaygroundSetting()
	origSizeMB := setting.MaxSessionSizeMB
	t.Cleanup(func() { setting.MaxSessionSizeMB = origSizeMB })

	now := strconv.FormatInt(time.Now().UnixMilli(), 10)
	body := `{"title":"big","created_at":` + now + `,"updated_at":` + now +
		`,"config":{"model":"dall-e-3"},"messages":[{"id":"m1","role":"assistant","versions":[{"id":"v1","content":"` +
		strings.Repeat("A", 3<<19) + `"}]}]}`
	var env playgroundSyncAPIEnvelope

	setting.MaxSessionSizeMB = 1
	w := performSyncReq(t, r, http.MethodPut, "/api/user/playground/sessions/s-big", "10", body)
	require.Equal(t, http.StatusRequestEntityTooLarge, w.Code)
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &env))
	assert.False(t, env.Success)
	assert.Contains(t, env.Message, "(1MB)")

	setting.MaxSessionSizeMB = 2
	w = performSyncReq(t, r, http.MethodPut, "/api/user/playground/sessions/s-big", "10", body)
	require.Equal(t, http.StatusOK, w.Code)
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &env))
	assert.True(t, env.Success, env.Message)
}

func TestPlaygroundSyncFolderLifecycle(t *testing.T) {
	r, cleanup := setupPlaygroundSyncTestRouter(t)
	defer cleanup()

	now := time.Now().UnixMilli()
	var env playgroundSyncAPIEnvelope

	// Empty folder name is rejected.
	w := performSyncReq(t, r, http.MethodPut, "/api/user/playground/folders/f-1", "10", `{"name":"   ","created_at":1000,"updated_at":1000}`)
	require.Equal(t, http.StatusOK, w.Code)
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &env))
	assert.False(t, env.Success)

	// Create folder.
	folderBody := `{"name":"Research","created_at":` + strconv.FormatInt(now-2000, 10) + `,"updated_at":` + strconv.FormatInt(now-1500, 10) + `}`
	w = performSyncReq(t, r, http.MethodPut, "/api/user/playground/folders/f-1", "10", folderBody)
	require.Equal(t, http.StatusOK, w.Code)
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &env))
	require.True(t, env.Success, env.Message)

	// Assign session to folder.
	sessBody := `{"title":"Paper notes","folder_id":"f-1","pinned":false,"created_at":` + strconv.FormatInt(now-2000, 10) + `,"updated_at":` + strconv.FormatInt(now-1000, 10) + `,"config":{"model":"gpt-5"},"messages":[]}`
	w = performSyncReq(t, r, http.MethodPut, "/api/user/playground/sessions/s-1", "10", sessBody)
	require.Equal(t, http.StatusOK, w.Code)
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &env))
	require.True(t, env.Success, env.Message)

	// List returns folder and session folder_id.
	w = performSyncReq(t, r, http.MethodGet, "/api/user/playground/sessions", "10", "")
	require.Equal(t, http.StatusOK, w.Code)
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &env))
	require.True(t, env.Success)
	var listRes playgroundSessionListResponse
	require.NoError(t, common.Unmarshal(env.Data, &listRes))
	require.Len(t, listRes.Folders, 1)
	assert.Equal(t, "f-1", listRes.Folders[0].Id)
	assert.Equal(t, "Research", listRes.Folders[0].Name)
	require.Len(t, listRes.Sessions, 1)
	assert.Equal(t, "f-1", listRes.Sessions[0].FolderId)

	// Get detail returns folder_id.
	w = performSyncReq(t, r, http.MethodGet, "/api/user/playground/sessions/s-1", "10", "")
	require.Equal(t, http.StatusOK, w.Code)
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &env))
	var detailRes playgroundSessionDetailResponse
	require.NoError(t, common.Unmarshal(env.Data, &detailRes))
	assert.Equal(t, "f-1", detailRes.FolderId)

	// Delete folder dissolves session and leaves folder tombstone.
	w = performSyncReq(t, r, http.MethodDelete, "/api/user/playground/folders/f-1", "10", "")
	require.Equal(t, http.StatusOK, w.Code)
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &env))
	require.True(t, env.Success)

	w = performSyncReq(t, r, http.MethodGet, "/api/user/playground/sessions", "10", "")
	require.Equal(t, http.StatusOK, w.Code)
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &env))
	require.NoError(t, common.Unmarshal(env.Data, &listRes))
	assert.Empty(t, listRes.Folders)
	require.Len(t, listRes.DeletedFolders, 1)
	assert.Equal(t, "f-1", listRes.DeletedFolders[0].Id)
	require.Len(t, listRes.Sessions, 1)
	assert.Equal(t, "", listRes.Sessions[0].FolderId)

	// Stale PUT against deleted folder returns deleted=true.
	w = performSyncReq(t, r, http.MethodPut, "/api/user/playground/folders/f-1", "10", folderBody)
	require.Equal(t, http.StatusOK, w.Code)
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &env))
	var upsertRes playgroundSessionUpsertResponse
	require.NoError(t, common.Unmarshal(env.Data, &upsertRes))
	assert.False(t, upsertRes.Applied)
	assert.True(t, upsertRes.Deleted)
}

func TestPlaygroundSettingOptionValidationAndHotReload(t *testing.T) {
	gin.SetMode(gin.TestMode)
	origDB := model.DB
	origMax := operation_setting.GetPlaygroundSetting().MaxSessionsPerUser
	origTTL := operation_setting.GetPlaygroundSetting().SessionTTLDays
	origSizeMB := operation_setting.GetPlaygroundSetting().MaxSessionSizeMB
	origMasking := operation_setting.IsPlaygroundDataMaskingEnabled()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Option{}))
	model.DB = db

	common.OptionMapRWMutex.Lock()
	origOptionMap := common.OptionMap
	common.OptionMap = make(map[string]string)
	common.OptionMapRWMutex.Unlock()

	t.Cleanup(func() {
		model.DB = origDB
		operation_setting.GetPlaygroundSetting().MaxSessionsPerUser = origMax
		operation_setting.GetPlaygroundSetting().SessionTTLDays = origTTL
		operation_setting.GetPlaygroundSetting().MaxSessionSizeMB = origSizeMB
		operation_setting.GetPlaygroundSetting().DataMaskingEnabled = origMasking
		common.OptionMapRWMutex.Lock()
		common.OptionMap = origOptionMap
		common.OptionMapRWMutex.Unlock()
	})

	r := gin.New()
	r.PUT("/api/option/", UpdateOption)
	r.GET("/api/option/", GetOptions)
	const maskingKey = "playground_setting.data_masking_enabled"

	// Invalid values are rejected and do not mutate live config.
	for _, tc := range []struct {
		key   string
		value any
	}{
		{"playground_setting.max_sessions_per_user", -1},
		{"playground_setting.max_sessions_per_user", "12.5"},
		{"playground_setting.max_sessions_per_user", "abc"},
		{"playground_setting.session_ttl_days", -5},
		{"playground_setting.session_ttl_days", "3.14"},
		{"playground_setting.session_ttl_days", "never"},
		{"playground_setting.max_session_size_mb", 0},
		{"playground_setting.max_session_size_mb", -8},
		{"playground_setting.max_session_size_mb", operation_setting.MaxPlaygroundMaxSessionSizeMB + 1},
		{"playground_setting.max_session_size_mb", "6.5"},
		{"playground_setting.max_session_size_mb", "big"},
		{maskingKey, "invalid"},
	} {
		payload, err := common.Marshal(map[string]any{"key": tc.key, "value": tc.value})
		require.NoError(t, err)
		w := performSyncReq(t, r, http.MethodPut, "/api/option/", "", string(payload))
		require.Equal(t, http.StatusOK, w.Code)
		var env playgroundSyncAPIEnvelope
		require.NoError(t, common.Unmarshal(w.Body.Bytes(), &env))
		assert.False(t, env.Success, "expected rejection for %s=%v", tc.key, tc.value)
	}

	// Valid positive values persist and hot-reload into operation_setting.
	for _, tc := range []struct {
		key   string
		value any
	}{
		{"playground_setting.max_sessions_per_user", 120},
		{"playground_setting.session_ttl_days", 30},
		{"playground_setting.max_session_size_mb", 64},
		{maskingKey, true},
	} {
		payload, err := common.Marshal(map[string]any{"key": tc.key, "value": tc.value})
		require.NoError(t, err)
		w := performSyncReq(t, r, http.MethodPut, "/api/option/", "", string(payload))
		require.Equal(t, http.StatusOK, w.Code)
		var env playgroundSyncAPIEnvelope
		require.NoError(t, common.Unmarshal(w.Body.Bytes(), &env))
		assert.True(t, env.Success, env.Message)
	}
	assert.Equal(t, 120, operation_setting.GetPlaygroundMaxSessionsPerUser())
	assert.Equal(t, 30, operation_setting.GetPlaygroundSessionTTLDays())
	assert.Equal(t, 30*24*time.Hour, operation_setting.GetPlaygroundSessionTTL())
	assert.Equal(t, 64, operation_setting.GetPlaygroundMaxSessionSizeMB())
	assert.True(t, operation_setting.IsPlaygroundDataMaskingEnabled())
	w := performSyncReq(t, r, http.MethodGet, "/api/option/", "", "")
	var options struct {
		Data []model.Option `json:"data"`
	}
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &options))
	require.Contains(t, options.Data, model.Option{Key: maskingKey, Value: "true"})

	// Zero values disable limit and TTL cleanly.
	for _, tc := range []struct {
		key   string
		value any
	}{
		{"playground_setting.max_sessions_per_user", 0},
		{"playground_setting.session_ttl_days", 0},
		{maskingKey, false},
	} {
		payload, err := common.Marshal(map[string]any{"key": tc.key, "value": tc.value})
		require.NoError(t, err)
		w := performSyncReq(t, r, http.MethodPut, "/api/option/", "", string(payload))
		require.Equal(t, http.StatusOK, w.Code)
		var env playgroundSyncAPIEnvelope
		require.NoError(t, common.Unmarshal(w.Body.Bytes(), &env))
		assert.True(t, env.Success, env.Message)
	}
	assert.Equal(t, 0, operation_setting.GetPlaygroundMaxSessionsPerUser())
	assert.Equal(t, 0, operation_setting.GetPlaygroundSessionTTLDays())
	assert.Equal(t, time.Duration(0), operation_setting.GetPlaygroundSessionTTL())
	assert.False(t, operation_setting.IsPlaygroundDataMaskingEnabled())
	var saved model.Option
	require.NoError(t, db.First(&saved, model.Option{Key: maskingKey}).Error)
	assert.Equal(t, "false", saved.Value)
}
