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
	"github.com/QuantumNous/new-api/setting/operation_setting"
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

func isPlaygroundToken(c *gin.Context) bool {
	return c.GetInt("token_id") == 0 && common.GetContextKeyBool(c, constant.ContextKeyPlaygroundToken)
}

func ResolveTokenDataMasking(c *gin.Context, relayFormat types.RelayFormat, relayMode int) (bool, *types.NewAPIError) {
	path := ""
	if c.Request != nil && c.Request.URL != nil {
		path = c.Request.URL.Path
	}
	if !SupportsDataMasking(relayFormat, relayMode, path) {
		return false, nil
	}
	return ResolveDataMaskingSetting(c)
}

func ResolveDataMaskingSetting(c *gin.Context) (bool, *types.NewAPIError) {
	playground := isPlaygroundToken(c)
	if !playground && !common.RedisEnabled {
		return common.GetContextKeyBool(c, constant.ContextKeyTokenDataMaskingEnabled), nil
	}
	// NOTE: Do not expose request bodies to capture if the authoritative masking lookup fails.
	common.SetContextKey(c, constant.ContextKeyTokenDataMaskingEnabled, true)
	tokenID := c.GetInt("token_id")
	userID := c.GetInt("id")
	if userID <= 0 || (!playground && tokenID <= 0) {
		return false, types.NewErrorWithStatusCode(errors.New("missing token identity for data masking check"), types.ErrorCodeInvalidRequest, http.StatusUnauthorized, types.ErrOptionWithSkipRetry())
	}

	var enabled bool
	if playground {
		enabled = operation_setting.IsPlaygroundDataMaskingEnabled()
	} else {
		// NOTE: Redis may have a stale token, so verify masking against the primary database.
		dbToken, err := model.GetTokenByIds(tokenID, userID)
		if err != nil {
			return false, types.NewErrorWithStatusCode(err, types.ErrorCodeQueryDataError, http.StatusServiceUnavailable, types.ErrOptionWithSkipRetry())
		}
		enabled = dbToken.DataMaskingEnabled
	}
	common.SetContextKey(c, constant.ContextKeyTokenDataMaskingEnabled, enabled)
	return enabled, nil
}

func NewRelayMaskingForRequest(c *gin.Context, format types.RelayFormat) (*RelayMasking, error) {
	if !isPlaygroundToken(c) {
		return NewRelayMasking(c.GetInt("token_id"), format)
	}
	root, err := getDataMaskingRootKey()
	if err != nil {
		return nil, err
	}
	masker, err := datamasking.NewPlaygroundMasker(root, c.GetInt("id"))
	if err != nil {
		return nil, err
	}
	return &RelayMasking{Masker: masker, RelayFormat: format}, nil
}

func NewTokenMasker(tokenID int) (*datamasking.Masker, error) {
	root, err := getDataMaskingRootKey()
	if err != nil {
		return nil, err
	}
	return datamasking.NewMasker(root, tokenID)
}
