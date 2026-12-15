package middleware

import (
	"net/http"
	"regexp"

	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/gin-gonic/gin"
)

var claudeCodeUserAgent = regexp.MustCompile(`(?i)(^|[\s(;,])claude(?:-cli|[ -]?code)(?:$|[/\s);,])`)

func BlockClaudeCode() gin.HandlerFunc {
	return func(c *gin.Context) {
		if model_setting.ShouldBlockClaudeCode() {
			for _, agent := range c.Request.Header.Values("User-Agent") {
				if claudeCodeUserAgent.MatchString(agent) {
					abortWithOpenAiMessage(c, http.StatusForbidden, i18n.T(c, i18n.MsgClaudeCodeBlocked), "claude_code_blocked")
					return
				}
			}
		}
		c.Next()
	}
}
