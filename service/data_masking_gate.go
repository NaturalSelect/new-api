package service

import (
	"errors"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/datamasking"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
)

func SupportsDataMasking(relayFormat types.RelayFormat, relayMode int, path string) bool {
	switch relayFormat {
	case types.RelayFormatOpenAI:
		return relayMode == relayconstant.RelayModeChatCompletions
	case types.RelayFormatOpenAIResponses, types.RelayFormatOpenAIResponsesCompaction:
		return relayMode == relayconstant.RelayModeResponses || relayMode == relayconstant.RelayModeResponsesCompact
	case types.RelayFormatClaude:
		return relayMode == relayconstant.RelayModeUnknown || relayMode == relayconstant.RelayModeChatCompletions || strings.HasPrefix(path, "/v1/messages")
	case types.RelayFormatGemini:
		if relayMode != relayconstant.RelayModeGemini {
			return false
		}
		return strings.HasSuffix(path, ":generateContent") || strings.HasSuffix(path, ":streamGenerateContent")
	default:
		return false
	}
}

// ResolveTokenDataMasking verifies whether data masking is enabled for the current token on supported paths.
// When Redis is enabled, it verifies against the primary DB by token ID and user ID and fails closed on error.
func ResolveTokenDataMasking(c *gin.Context, relayFormat types.RelayFormat, relayMode int) (bool, *types.NewAPIError) {
	path := ""
	if c.Request != nil && c.Request.URL != nil {
		path = c.Request.URL.Path
	}
	if !SupportsDataMasking(relayFormat, relayMode, path) {
		return false, nil
	}

	enabled := common.GetContextKeyBool(c, constant.ContextKeyTokenDataMaskingEnabled)
	if common.RedisEnabled {
		tokenID := c.GetInt("token_id")
		userID := c.GetInt("id")
		// NOTE: Playground uses a session-authenticated temporary token with no database row.
		if tokenID == 0 && userID > 0 && !enabled && common.GetContextKeyBool(c, constant.ContextKeyPlaygroundToken) {
			return false, nil
		}
		if tokenID <= 0 || userID <= 0 {
			return false, types.NewErrorWithStatusCode(errors.New("missing token identity for data masking check"), types.ErrorCodeInvalidRequest, http.StatusUnauthorized, types.ErrOptionWithSkipRetry())
		}
		dbToken, err := model.GetTokenByIds(tokenID, userID)
		if err != nil {
			return false, types.NewErrorWithStatusCode(err, types.ErrorCodeQueryDataError, http.StatusServiceUnavailable, types.ErrOptionWithSkipRetry())
		}
		enabled = dbToken.DataMaskingEnabled
		common.SetContextKey(c, constant.ContextKeyTokenDataMaskingEnabled, enabled)
	}
	return enabled, nil
}

func NewTokenMasker(tokenID int) (*datamasking.Masker, error) {
	root, err := getDataMaskingRootKey()
	if err != nil {
		return nil, err
	}
	return datamasking.NewMasker(root, tokenID)
}
