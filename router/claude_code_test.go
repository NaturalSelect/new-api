package router

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestBlockClaudeCodeOnRelayRoutes(t *testing.T) {
	require.NoError(t, i18n.Init())
	const key = "global.block_claude_code"
	setOption := func(value string) {
		t.Helper()
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{key: value}))
		require.Equal(t, value, config.GlobalConfig.ExportAllConfigs()[key])
	}
	original := model_setting.ShouldBlockClaudeCode()
	t.Cleanup(func() { model_setting.GetGlobalSettings().BlockClaudeCode = original })
	router := gin.New()
	SetRelayRouter(router)
	router.GET("/console", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	request := func(method, path string, agents ...string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(`{"model":"claude-code","system":"Claude Code"}`))
		for _, agent := range agents {
			req.Header.Add("User-Agent", agent)
		}
		req.Header.Set("X-App", "claude-code")
		req.Header.Set("Anthropic-Beta", "claude-code-20250219")
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, req)
		return recorder
	}
	const cli = "claude-cli/2.1.50 (external, cli)"
	setOption("false")
	require.Equal(t, http.StatusUnauthorized, request("POST", "/v1/messages", cli).Code)
	setOption("true")
	for _, route := range router.Routes() {
		if route.Path == "/console" {
			continue
		}
		path := strings.NewReplacer(":model", "example", ":id", "1", "*path", "example:generateContent").Replace(route.Path)
		res := request(route.Method, path, cli)
		require.Equal(t, http.StatusForbidden, res.Code, route.Path)
		require.Contains(t, res.Body.String(), `"code":"claude_code_blocked"`)
	}
	for _, agent := range []string{"CLAUDE-CLI/1", "Claude-Code/2.0", "ClaudeCode/1", "client/1 (Claude Code)"} {
		require.Equal(t, http.StatusForbidden, request("POST", "/v1/messages", agent).Code, agent)
	}
	require.Equal(t, http.StatusForbidden, request("POST", "/v1/messages", "browser", cli).Code)
	for _, agent := range []string{"", "anthropic-sdk-python/0.1", "claude/3", "not-claude-cli/1", "claude-codec/1", "curl/8"} {
		require.Equal(t, http.StatusUnauthorized, request("POST", "/v1/messages", agent).Code, agent)
	}
	require.Equal(t, http.StatusUnauthorized, request("POST", "/v1/messages").Code)
	require.Equal(t, http.StatusNoContent, request("GET", "/console", cli).Code)
	setOption("false")
	require.Equal(t, http.StatusUnauthorized, request("POST", "/v1/messages", cli).Code)
}
