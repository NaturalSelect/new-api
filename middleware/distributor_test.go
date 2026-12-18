package middleware

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestIsEasterEggEligiblePath(t *testing.T) {
	eligible := []string{
		"/v1/chat/completions",
		"/pg/chat/completions",
		"/v1/messages",
		"/v1/responses",
		"/v1beta/models/nailong:generateContent",
		"/v1beta/models/nailong:streamGenerateContent",
		"/v1/models/nailong:generateContent",
	}
	for _, path := range eligible {
		t.Run("eligible "+path, func(t *testing.T) {
			require.True(t, isEasterEggEligiblePath(path))
		})
	}

	ineligible := []string{
		"/v1/completions",
		"/v1/moderations",
		"/v1/responses/compact",
		"/v1/embeddings",
		"/v1/images/generations",
		"/v1/images/edits",
		"/v1/audio/speech",
		"/v1/audio/transcriptions",
		"/v1/realtime",
		"/v1beta/models/nailong:countTokens",
		"/v1beta/models/nailong:embedContent",
		"/mj/submit/imagine",
		"/suno/submit/music",
	}
	for _, path := range ineligible {
		t.Run("ineligible "+path, func(t *testing.T) {
			require.False(t, isEasterEggEligiblePath(path))
		})
	}
}

func TestIsEasterEggRequest(t *testing.T) {
	orig := operation_setting.GetEasterEggSetting()
	origVal := *orig
	t.Cleanup(func() { *orig = origVal })

	*orig = operation_setting.EasterEggSetting{Enabled: true, ModelName: "nailong"}
	require.True(t, isEasterEggRequest("/v1/chat/completions", "nailong"))
	require.False(t, isEasterEggRequest("/v1/embeddings", "nailong"), "non chat-like endpoints must not be hijacked")
	require.False(t, isEasterEggRequest("/v1/chat/completions", "gpt-4o"), "unrelated model name must not match")

	*orig = operation_setting.EasterEggSetting{Enabled: false, ModelName: "nailong"}
	require.False(t, isEasterEggRequest("/v1/chat/completions", "nailong"), "disabled setting must never match")
}

func newTypeSafeModelContext(t *testing.T, path, contentType string, body []byte) *gin.Context {
	t.Helper()
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
	c.Request.Header.Set("Content-Type", contentType)
	return c
}

func TestDistributeResponsesCompact(t *testing.T) {
	require.NoError(t, i18n.Init())
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	defer sqlDB.Close()
	previousDB, previousCache := model.DB, common.MemoryCacheEnabled
	t.Cleanup(func() { model.DB, common.MemoryCacheEnabled = previousDB, previousCache })
	model.DB, common.MemoryCacheEnabled = db, false
	model.InitCol()
	require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.Ability{}))
	channel := &model.Channel{Type: constant.ChannelTypeOpenAI, Key: "test", Status: common.ChannelStatusEnabled, Group: "default", Models: "gpt,gpt-openai-compact"}
	require.NoError(t, channel.Insert())
	affinity := operation_setting.GetChannelAffinitySetting()
	original := *affinity
	affinity.Enabled = true
	affinity.Rules = []operation_setting.ChannelAffinityRule{{
		Name: t.Name(), IncludeRuleName: true, ModelRegex: []string{"^gpt-openai-compact$"},
		KeySources: []operation_setting.ChannelAffinityKeySource{{Type: "request_header", Key: "X-Session"}},
	}}
	t.Cleanup(func() {
		_, _ = service.ClearChannelAffinityCacheByRuleName(t.Name())
		*affinity = original
	})
	distribute := func(path string, force bool) *gin.Context {
		c := newTypeSafeModelContext(t, path, "application/json", []byte(`{"model":"gpt"}`))
		defer common.CleanupBodyStorage(c)
		c.Request.Header.Set("X-Session", "compact-test")
		common.SetContextKey(c, constant.ContextKeyUsingGroup, "default")
		if force {
			common.SetContextKey(c, constant.ContextKeyTokenSpecificChannelId, strconv.Itoa(channel.Id))
		}
		Distribute()(c)
		return c
	}
	const compact = "/v1/responses/compact"
	require.Equal(t, http.StatusForbidden, distribute(compact, true).Writer.Status())
	require.Equal(t, http.StatusServiceUnavailable, distribute(compact, false).Writer.Status())
	require.Equal(t, channel.Id, common.GetContextKeyInt(distribute("/v1/responses", false), constant.ContextKeyChannelId))
	_, err = model.BatchEditChannels([]int{channel.Id}, model.ChannelBatchEditParams{ResponsesCompactEnabled: common.GetPointer(true)})
	require.NoError(t, err)
	for _, force := range []bool{false, true} {
		c := distribute(compact, force)
		require.Equal(t, channel.Id, common.GetContextKeyInt(c, constant.ContextKeyChannelId))
		require.Equal(t, "gpt-openai-compact", common.GetContextKeyString(c, constant.ContextKeyOriginalModel))
	}
	fallback := &model.Channel{Type: channel.Type, Key: "fallback", Status: channel.Status, Group: channel.Group, Models: channel.Models}
	require.NoError(t, fallback.Insert())
	_, err = model.BatchEditChannels([]int{fallback.Id}, model.ChannelBatchEditParams{ResponsesCompactEnabled: common.GetPointer(true)})
	require.NoError(t, err)
	_, err = model.BatchEditChannels([]int{channel.Id}, model.ChannelBatchEditParams{ResponsesCompactEnabled: common.GetPointer(false)})
	require.NoError(t, err)
	ctx := newTypeSafeModelContext(t, compact, "application/json", nil)
	ctx.Request.Header.Set("X-Session", "compact-test")
	preferred, found := service.GetPreferredChannelByAffinity(ctx, "gpt-openai-compact", "default")
	require.True(t, found)
	require.Equal(t, channel.Id, preferred)
	require.Equal(t, fallback.Id, common.GetContextKeyInt(distribute(compact, false), constant.ContextKeyChannelId))
	common.SetContextKey(ctx, constant.ContextKeyUserGroup, "default")
	selected, group, err := service.CacheGetRandomSatisfiedChannel(&service.RetryParam{
		Ctx: ctx, ModelName: "gpt-openai-compact", TokenGroup: "auto", Retry: common.GetPointer(1),
	})
	require.NoError(t, err)
	require.Equal(t, "default", group)
	require.NotNil(t, selected)
	require.Equal(t, fallback.Id, selected.Id)
}

func TestDeepSeekFetchModelRouting(t *testing.T) {
	require.NoError(t, i18n.Init())
	for _, tc := range []struct {
		path, body, model, allowed string
	}{
		{"/v1/tools/fetch", `{"url":"https://example.test"}`, "deepseek-fetch", "deepseek-search"},
		{"/v1/tools/fetch", `{"url":"https://example.test","model":"deepseek-search","group":"other"}`, "deepseek-fetch", "deepseek-search"},
		{"/v1/tools/search", `{"query":"test","model":"deepseek-fetch"}`, "deepseek-search", "deepseek-fetch"},
	} {
		c := newTypeSafeModelContext(t, tc.path, "application/json", []byte(tc.body))
		request, selectChannel, err := getModelRequest(c)
		require.NoError(t, err)
		require.True(t, selectChannel)
		require.Equal(t, ModelRequest{Model: tc.model}, *request)
		c.Set("token_model_limit_enabled", true)
		c.Set("token_model_limit", map[string]bool{tc.allowed: true})
		Distribute()(c)
		require.Equal(t, http.StatusForbidden, c.Writer.Status())
	}
	c := newTypeSafeModelContext(t, "/v1/chat/completions", "application/json", []byte(`{"model":"deepseek-fetch"}`))
	defer common.CleanupBodyStorage(c)
	_, _, err := getModelRequest(c)
	require.ErrorContains(t, err, "/v1/tools/fetch")
}

func TestDeepSeekSearchModelRouting(t *testing.T) {
	require.NoError(t, i18n.Init())
	for _, body := range []string{`{"query":"test"}`, `{"query":"test","model":"deepseek-chat","group":"other"}`} {
		c := newTypeSafeModelContext(t, "/v1/tools/search", "application/json", []byte(body))
		request, selectChannel, err := getModelRequest(c)
		require.NoError(t, err)
		require.True(t, selectChannel)
		require.Equal(t, ModelRequest{Model: "deepseek-search"}, *request)
		c.Set("token_model_limit_enabled", true)
		c.Set("token_model_limit", map[string]bool{"deepseek-chat": true})
		Distribute()(c)
		require.Equal(t, http.StatusForbidden, c.Writer.Status())
	}
	c := newTypeSafeModelContext(t, "/v1/chat/completions", "application/json", []byte(`{"model":"deepseek-search"}`))
	defer common.CleanupBodyStorage(c)
	_, _, err := getModelRequest(c)
	require.ErrorContains(t, err, "/v1/tools/search")
}

func TestGetModelRequestTypeSafe(t *testing.T) {
	const jsonBody = `{"state":{"z":1,"a":2},"model":"jev-latest","questions":{"q":{"type":"noul"}}}`

	var multipartBody bytes.Buffer
	writer := multipart.NewWriter(&multipartBody)
	require.NoError(t, writer.WriteField("request", jsonBody))
	file, err := writer.CreateFormFile("img", "a.png")
	require.NoError(t, err)
	_, err = file.Write([]byte("PNG"))
	require.NoError(t, err)
	require.NoError(t, writer.Close())

	for _, path := range []string{"/v1/systemone", "/typesafe/v1/systemone"} {
		t.Run("json "+path, func(t *testing.T) {
			c := newTypeSafeModelContext(t, path, "application/json", []byte(jsonBody))

			modelRequest, shouldSelect, err := getModelRequest(c)
			require.NoError(t, err)
			require.True(t, shouldSelect)
			require.Equal(t, "jev-latest", modelRequest.Model)
			require.Equal(t, relayconstant.RelayModeTypeSafeSystemOne, c.GetInt("relay_mode"))
		})
		t.Run("multipart "+path, func(t *testing.T) {
			c := newTypeSafeModelContext(t, path, writer.FormDataContentType(), multipartBody.Bytes())

			modelRequest, shouldSelect, err := getModelRequest(c)
			require.NoError(t, err)
			require.True(t, shouldSelect)
			require.Equal(t, "jev-latest", modelRequest.Model)
			require.Equal(t, relayconstant.RelayModeTypeSafeSystemOne, c.GetInt("relay_mode"))
		})
	}

	t.Run("multipart without a request field", func(t *testing.T) {
		var empty bytes.Buffer
		w := multipart.NewWriter(&empty)
		require.NoError(t, w.WriteField("other", "x"))
		require.NoError(t, w.Close())
		c := newTypeSafeModelContext(t, "/v1/systemone", w.FormDataContentType(), empty.Bytes())

		_, _, err := getModelRequest(c)
		require.Error(t, err)
	})

	t.Run("model must be a string", func(t *testing.T) {
		c := newTypeSafeModelContext(t, "/v1/systemone", "application/json", []byte(`{"model":7}`))

		_, _, err := getModelRequest(c)
		require.ErrorContains(t, err, "model")
	})
}

func TestGetModelRequestGeminiDecision(t *testing.T) {
	const body = `{"model":"gemini-decision-1","input":"hi","questions":{"q":{"type":"noul","instructions":"ok?"}}}`

	c := newTypeSafeModelContext(t, "/v1beta/decisions", "application/json", []byte(body))

	modelRequest, shouldSelect, err := getModelRequest(c)
	require.NoError(t, err)
	require.True(t, shouldSelect)
	require.Equal(t, "gemini-decision-1", modelRequest.Model)
}

func TestGetModelRequestPlaygroundPaths(t *testing.T) {
	t.Run("pg images generations explicit model", func(t *testing.T) {
		c := newTypeSafeModelContext(t, "/pg/images/generations", "application/json", []byte(`{"model":"imagen-3.0-generate-002","prompt":"sunset"}`))
		req, shouldSelect, err := getModelRequest(c)
		require.NoError(t, err)
		require.True(t, shouldSelect)
		require.Equal(t, "imagen-3.0-generate-002", req.Model)
	})

	t.Run("pg images generations default model fallback", func(t *testing.T) {
		c := newTypeSafeModelContext(t, "/pg/images/generations", "application/json", []byte(`{"prompt":"sunset"}`))
		req, shouldSelect, err := getModelRequest(c)
		require.NoError(t, err)
		require.True(t, shouldSelect)
		require.Equal(t, "dall-e", req.Model)
	})

	t.Run("pg images edits multipart form", func(t *testing.T) {
		var body bytes.Buffer
		w := multipart.NewWriter(&body)
		require.NoError(t, w.WriteField("model", "gpt-image-1"))
		require.NoError(t, w.WriteField("prompt", "add clouds"))
		part, err := w.CreateFormFile("image", "src.png")
		require.NoError(t, err)
		_, err = part.Write([]byte("PNG"))
		require.NoError(t, err)
		require.NoError(t, w.Close())

		c := newTypeSafeModelContext(t, "/pg/images/edits", w.FormDataContentType(), body.Bytes())
		req, shouldSelect, err := getModelRequest(c)
		require.NoError(t, err)
		require.True(t, shouldSelect)
		require.Equal(t, "gpt-image-1", req.Model)
	})

	t.Run("pg chat completions model extraction", func(t *testing.T) {
		c := newTypeSafeModelContext(t, "/pg/chat/completions", "application/json", []byte(`{"model":"gemini-2.5-pro","messages":[]}`))
		req, shouldSelect, err := getModelRequest(c)
		require.NoError(t, err)
		require.True(t, shouldSelect)
		require.Equal(t, "gemini-2.5-pro", req.Model)
	})
}

func TestResolvePlaygroundGroup(t *testing.T) {
	require.NoError(t, i18n.Init())
	origJSON := setting.UserUsableGroups2JSONString()
	t.Cleanup(func() {
		_ = setting.UpdateUserUsableGroupsByJSONString(origJSON)
	})
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"default group","vip":"vip group"}`))

	t.Run("header selects allowed group for image route", func(t *testing.T) {
		c := newTypeSafeModelContext(t, "/pg/images/generations", "application/json", []byte(`{"model":"gpt-image-1","prompt":"cat"}`))
		c.Request.Header.Set("New-Api-Group", "vip")

		group, statusCode, errMsg := resolvePlaygroundGroup(c, "default")
		require.Equal(t, 0, statusCode)
		require.Empty(t, errMsg)
		require.Equal(t, "vip", group)
		require.Equal(t, "vip", common.GetContextKeyString(c, constant.ContextKeyUsingGroup))
		require.Equal(t, "vip", common.GetContextKeyString(c, constant.ContextKeyTokenGroup))
	})

	t.Run("header rejects forbidden group", func(t *testing.T) {
		c := newTypeSafeModelContext(t, "/pg/images/edits", "multipart/form-data; boundary=x", nil)
		c.Request.Header.Set("New-Api-Group", "secret-admin-group")

		_, statusCode, errMsg := resolvePlaygroundGroup(c, "default")
		require.Equal(t, http.StatusForbidden, statusCode)
		require.NotEmpty(t, errMsg)
	})

	t.Run("header takes precedence over body group on chat route", func(t *testing.T) {
		c := newTypeSafeModelContext(t, "/pg/chat/completions", "application/json", []byte(`{"model":"gpt-4o","group":"default"}`))
		c.Request.Header.Set("New-Api-Group", "vip")

		group, statusCode, errMsg := resolvePlaygroundGroup(c, "default")
		require.Equal(t, 0, statusCode)
		require.Empty(t, errMsg)
		require.Equal(t, "vip", group)
	})

	t.Run("falls back to body group on chat route when header absent", func(t *testing.T) {
		c := newTypeSafeModelContext(t, "/pg/chat/completions", "application/json", []byte(`{"model":"gpt-4o","group":"vip"}`))

		group, statusCode, errMsg := resolvePlaygroundGroup(c, "default")
		require.Equal(t, 0, statusCode)
		require.Empty(t, errMsg)
		require.Equal(t, "vip", group)
		require.Equal(t, "vip", common.GetContextKeyString(c, constant.ContextKeyUsingGroup))
	})

	t.Run("keeps default group when neither header nor body group is set", func(t *testing.T) {
		c := newTypeSafeModelContext(t, "/pg/images/generations", "application/json", []byte(`{"model":"gpt-image-1"}`))

		group, statusCode, errMsg := resolvePlaygroundGroup(c, "default")
		require.Equal(t, 0, statusCode)
		require.Empty(t, errMsg)
		require.Equal(t, "default", group)
	})
}

func TestPath2RelayModePlaygroundPaths(t *testing.T) {
	require.Equal(t, relayconstant.RelayModeChatCompletions, relayconstant.Path2RelayMode("/pg/chat/completions"))
	require.Equal(t, relayconstant.RelayModeImagesGenerations, relayconstant.Path2RelayMode("/pg/images/generations"))
	require.Equal(t, relayconstant.RelayModeImagesEdits, relayconstant.Path2RelayMode("/pg/images/edits"))
}
