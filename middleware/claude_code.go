package middleware

import (
	"net/http"
	"regexp"
	"slices"

	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/gin-gonic/gin"
	"golang.org/x/net/http/httpguts"
)

var claudeCodeUserAgent = regexp.MustCompile(`(?i)(^|[\s(;,])claude(?:-cli|[ -]?code)(?:$|[/\s);,])`)

func isClaudeCodeRequest(header http.Header) bool {
	return httpguts.HeaderValuesContainsToken(header.Values("Anthropic-Beta"), "claude-code-20250219") ||
		slices.ContainsFunc(header.Values("User-Agent"), claudeCodeUserAgent.MatchString)
}

func BlockClaudeCode() gin.HandlerFunc {
	return func(c *gin.Context) {
		if model_setting.ShouldBlockClaudeCode() && isClaudeCodeRequest(c.Request.Header) {
			abortWithOpenAiMessage(c, http.StatusForbidden, i18n.T(c, i18n.MsgClaudeCodeBlocked), "claude_code_blocked")
			return
		}
		c.Next()
	}
}
