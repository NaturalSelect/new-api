package service

import (
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// BeginResponsesHTTPConversationTurn expands the cached conversation behind previous_response_id into the input of a
// /v1/responses request. It returns nil when the request is not cached, which then goes through untouched.
func BeginResponsesHTTPConversationTurn(c *gin.Context) (*ResponsesConversationTurn, *types.NewAPIError) {
	// NOTE: A socket turn is already expanded and committed by its own session.
	if relaycommon.GetResponsesSocketTurn(c.Request.Context()) != nil {
		return nil, nil
	}
	storage, err := common.GetBodyStorage(c)
	// NOTE: A body over the size of one cached conversation is never cached, so it is not read into memory for that.
	if err != nil || storage.Size() > responsesConversationMaxBytes {
		return nil, nil
	}
	body, err := storage.Bytes()
	if err != nil || !isCachedResponsesRequest(body) {
		return nil, nil
	}
	expandedBody, turn := BeginResponsesConversationTurnWithScope(
		common.GetContextKeyInt(c, constant.ContextKeyUserId),
		c.GetInt("token_id"),
		common.GetContextKeyBool(c, constant.ContextKeyTokenDataMaskingEnabled),
		body,
	)
	if !turn.known {
		return nil, nil
	}
	if turn.previousResponseID != "" {
		if err := common.ReplaceRequestBody(c, expandedBody); err != nil {
			return nil, types.NewErrorWithStatusCode(err, types.ErrorCodeReadRequestBodyFailed, http.StatusInternalServerError, types.ErrOptionWithSkipRetry())
		}
	}
	common.SetContextKey(c, constant.ContextKeyResponsesConversationTurn, turn)
	return turn, nil
}

// ResponsesConversationTurnFrom returns the turn BeginResponsesHTTPConversationTurn stored for this request, or nil.
func ResponsesConversationTurnFrom(c *gin.Context) *ResponsesConversationTurn {
	turn, _ := common.GetContextKeyType[*ResponsesConversationTurn](c, constant.ContextKeyResponsesConversationTurn)
	return turn
}

// NOTE: A response that is not stored, runs in the background or belongs to a conversation object has no cached history to continue from.
func isCachedResponsesRequest(body []byte) bool {
	return gjson.GetBytes(body, "store").Type != gjson.False &&
		!gjson.GetBytes(body, "background").Bool() &&
		presentField(body, "conversation") == nil
}

// BeginAttempt records whether the channel of this attempt keeps the response upstream, so the next turn can continue it there.
func (t *ResponsesConversationTurn) BeginAttempt(info *relaycommon.RelayInfo, upstreamKeepsResponses bool) {
	if t == nil {
		return
	}
	t.attemptUpstream = conversationUpstream{}
	if upstreamKeepsResponses {
		t.attemptUpstream = conversationUpstream{ChannelID: info.ChannelId, KeyHash: common.GenerateHMAC(info.ApiKey)}
	}
}

// ShapeUpstreamBody turns the full request body of this attempt into the body to send upstream. incremental is true when
// only the new input goes out because the upstream channel already holds the previous response.
func (t *ResponsesConversationTurn) ShapeUpstreamBody(fullBody []byte) (body []byte, incremental bool, err error) {
	if t == nil || !t.attemptUpstream.isSet() {
		return fullBody, false, nil
	}
	// NOTE: The upstream does not keep a response it was asked not to store, so nothing can continue it there.
	if gjson.GetBytes(fullBody, "store").Type == gjson.False {
		t.attemptUpstream = conversationUpstream{}
		return fullBody, false, nil
	}
	if t.previousResponseID == "" || t.newItemCount == 0 || t.holder != t.attemptUpstream {
		return fullBody, false, nil
	}
	newInput, ok := LastResponsesInputItems(fullBody, t.newItemCount)
	if !ok {
		return fullBody, false, nil
	}
	if body, err = sjson.SetRawBytes(fullBody, "input", newInput); err != nil {
		return nil, false, err
	}
	if body, err = sjson.SetBytes(body, "previous_response_id", t.previousResponseID); err != nil {
		return nil, false, err
	}
	return body, true, nil
}

// LastResponsesInputItems slices the trailing count items from input as a JSON array.
func LastResponsesInputItems(fullBody []byte, count int) ([]byte, bool) {
	if count <= 0 {
		return nil, false
	}
	items := gjson.GetBytes(fullBody, "input").Array()
	if len(items) < count {
		return nil, false
	}
	var newItems []byte
	for _, item := range items[len(items)-count:] {
		newItems = appendCommaSeparated(newItems, item.Raw)
	}
	return bracketConversationItems(newItems), true
}

// RecoverRejectedContinue decides what to do when the upstream refused an incremental request. resendInFull asks for
// one more attempt with the full input, and apiErr is the error to return instead when the gateway cannot do that.
func (t *ResponsesConversationTurn) RecoverRejectedContinue(statusCode int) (resendInFull bool, apiErr *types.NewAPIError) {
	if t == nil || !relaycommon.IsRejectedContinuationStatus(statusCode) {
		return false, nil
	}
	t.holder = conversationUpstream{}
	return true, nil
}
