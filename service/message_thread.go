package service

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const messageThreadsBeta = "message-threads-2026-08-12"

type messageThreadField struct {
	Type              string `json:"type"`
	PreviousMessageID string `json:"previous_message_id,omitempty"`
}

// MessageThreadTurn follows one /v1/messages request that carries a thread, from its body to the message it completes.
type MessageThreadTurn struct {
	store             *responsesConversationStore
	userID            int
	tokenID           int
	dataMasking       bool
	known             bool
	continued         bool
	previousMessageID string
	newMessages       []byte
	newMessageCount   int
	system            []byte
	tools             []byte
	holder            conversationUpstream
	reply             messageThreadReply

	acceptsThread   bool
	attemptUpstream conversationUpstream
}

// BeginMessageThreadTurn rewrites a request that carries the message-threads beta and a thread into a plain request with
// the full conversation. It returns nil when the request is not a thread request, which then goes through untouched.
func BeginMessageThreadTurn(c *gin.Context) (*MessageThreadTurn, *types.NewAPIError) {
	if !slices.Contains(messageThreadBetaTokens(c.Request.Header), messageThreadsBeta) {
		return nil, nil
	}
	storage, err := common.GetBodyStorage(c)
	if err != nil {
		return nil, nil
	}
	body, err := storage.Bytes()
	if err != nil {
		return nil, nil
	}
	turn, rewritten, apiErr := beginMessageThreadTurnWithScope(
		getResponsesConversationStore(),
		common.GetContextKeyInt(c, constant.ContextKeyUserId),
		c.GetInt("token_id"),
		common.GetContextKeyBool(c, constant.ContextKeyTokenDataMaskingEnabled),
		body,
	)
	if apiErr != nil || turn == nil {
		return nil, apiErr
	}
	if err := common.ReplaceRequestBody(c, rewritten); err != nil {
		return nil, types.NewErrorWithStatusCode(err, types.ErrorCodeReadRequestBodyFailed, http.StatusInternalServerError, types.ErrOptionWithSkipRetry())
	}
	// NOTE: The beta moves upstream only when the chosen channel takes the thread, see SetUpstreamBeta.
	removeMessageThreadsBeta(c.Request.Header)
	common.SetContextKey(c, constant.ContextKeyMessageThreadTurn, turn)
	return turn, nil
}

// MessageThreadTurnFrom returns the turn BeginMessageThreadTurn stored for this request, or nil.
func MessageThreadTurnFrom(c *gin.Context) *MessageThreadTurn {
	turn, _ := common.GetContextKeyType[*MessageThreadTurn](c, constant.ContextKeyMessageThreadTurn)
	return turn
}

func beginMessageThreadTurn(store *responsesConversationStore, userID int, body []byte) (*MessageThreadTurn, []byte, *types.NewAPIError) {
	return beginMessageThreadTurnWithScope(store, userID, 0, false, body)
}

func beginMessageThreadTurnWithScope(store *responsesConversationStore, userID int, tokenID int, dataMasking bool, body []byte) (*MessageThreadTurn, []byte, *types.NewAPIError) {
	thread := gjson.GetBytes(body, "thread")
	if !thread.Exists() || thread.Type == gjson.Null {
		return nil, nil, nil
	}
	rest, err := sjson.DeleteBytes(body, "thread")
	if err != nil {
		return nil, nil, messageThreadRequestError("The request body could not be read.")
	}
	messages := gjson.GetBytes(rest, "messages")
	if messages.Exists() && !messages.IsArray() {
		return nil, nil, messageThreadRequestError("messages must be an array.")
	}
	turn := &MessageThreadTurn{store: store, userID: userID, tokenID: tokenID, dataMasking: dataMasking}
	messages.ForEach(func(_, message gjson.Result) bool {
		turn.newMessages = appendCommaSeparated(turn.newMessages, message.Raw)
		turn.newMessageCount++
		return true
	})

	switch thread.Get("type").String() {
	case "create":
		turn.known = true
		turn.system = presentField(rest, "system")
		turn.tools = presentField(rest, "tools")
		return turn, rest, nil
	case "continue":
		return turn.beginContinue(thread, rest)
	}
	return nil, nil, messageThreadRequestError(`thread.type must be "create" or "continue".`)
}

func (t *MessageThreadTurn) beginContinue(thread gjson.Result, body []byte) (*MessageThreadTurn, []byte, *types.NewAPIError) {
	t.previousMessageID = thread.Get("previous_message_id").String()
	if t.previousMessageID == "" {
		return nil, nil, messageThreadRequestError("thread.previous_message_id is required to continue a thread.")
	}
	if gjson.GetBytes(body, "system").Exists() || gjson.GetBytes(body, "tools").Exists() {
		return nil, nil, messageThreadRequestError("A request that continues a thread must not carry system or tools.")
	}
	t.continued = true

	history, holder, found := t.store.load(messageThreadKey(t.userID, t.tokenID, t.dataMasking, t.previousMessageID))
	if found {
		expanded, err := expandMessageThreadBody(body, history, t.newMessages)
		if err == nil {
			t.known = true
			t.holder = holder
			return t, expanded, nil
		}
		common.SysError("failed to expand message thread: " + err.Error())
	}
	// NOTE: Without a cached conversation only an upstream that holds the thread can continue it, and it needs a new message to do so.
	if t.newMessageCount == 0 {
		return nil, nil, messageThreadNotFoundError()
	}
	return t, body, nil
}

// BeginAttempt records whether the channel of this attempt takes the thread upstream. It fails when only such a channel could continue the thread.
func (t *MessageThreadTurn) BeginAttempt(info *relaycommon.RelayInfo) *types.NewAPIError {
	if t == nil {
		return nil
	}
	t.acceptsThread = acceptsMessageThread(info)
	t.attemptUpstream = conversationUpstream{}
	if t.acceptsThread {
		t.attemptUpstream = conversationUpstream{ChannelID: info.ChannelId, KeyHash: common.GenerateHMAC(info.ApiKey)}
	}
	if !t.known && !t.acceptsThread {
		return messageThreadNotFoundError()
	}
	return nil
}

// SendsThread reports whether the channel of this attempt takes the request upstream as a thread.
func (t *MessageThreadTurn) SendsThread() bool {
	return t != nil && t.acceptsThread
}

// Continues reports whether this request continues a thread.
func (t *MessageThreadTurn) Continues() bool {
	return t != nil && t.continued
}

// ShapeUpstreamBody turns the full request body of this attempt into the body to send upstream. incremental is true when
// only the new messages go out because the upstream channel already holds the previous message.
func (t *MessageThreadTurn) ShapeUpstreamBody(fullBody []byte) (body []byte, incremental bool, err error) {
	if t == nil || !t.acceptsThread {
		return fullBody, false, nil
	}
	// NOTE: A continue request with no new message would send an empty list, so the thread is created from the full conversation.
	if t.continued && t.newMessageCount > 0 && (!t.known || t.holder == t.attemptUpstream) {
		body, err = t.incrementalBody(fullBody)
		return body, err == nil, err
	}
	body, err = setMessageThreadField(fullBody, messageThreadField{Type: "create"})
	return body, false, err
}

func (t *MessageThreadTurn) incrementalBody(fullBody []byte) ([]byte, error) {
	messages := gjson.GetBytes(fullBody, "messages").Array()
	if len(messages) > t.newMessageCount {
		messages = messages[len(messages)-t.newMessageCount:]
	}
	var items []byte
	for _, message := range messages {
		items = appendCommaSeparated(items, message.Raw)
	}
	body, err := sjson.SetRawBytes(fullBody, "messages", bracketConversationItems(items))
	if err != nil {
		return nil, err
	}
	// NOTE: A continue request must not carry system or tools, the thread already holds them.
	for _, field := range []string{"system", "tools"} {
		if body, err = sjson.DeleteBytes(body, field); err != nil {
			return nil, err
		}
	}
	return setMessageThreadField(body, messageThreadField{Type: "continue", PreviousMessageID: t.previousMessageID})
}

// RecoverRejectedContinue decides what to do when the upstream refused an incremental request. resendInFull asks for
// one more attempt with the full conversation, and apiErr is the error to return instead when the gateway cannot do that.
func (t *MessageThreadTurn) RecoverRejectedContinue(statusCode int) (resendInFull bool, apiErr *types.NewAPIError) {
	if t == nil || !relaycommon.IsRejectedContinuationStatus(statusCode) {
		return false, nil
	}
	if t.known {
		t.holder = conversationUpstream{}
		return true, nil
	}
	if statusCode == http.StatusNotFound {
		return false, messageThreadNotFoundError()
	}
	return false, nil
}

func (t *MessageThreadTurn) RecoverUnsupportedThread(resp *http.Response, fullBody []byte) ([]byte, *types.NewAPIError) {
	if !t.SendsThread() || resp.StatusCode != http.StatusBadRequest || !rejectsThreadField(resp) {
		return nil, nil
	}
	if !t.known {
		return nil, messageThreadNotFoundError()
	}
	// NOTE: Channel parameter overrides can add thread back to the expanded body.
	plain, err := sjson.DeleteBytes(fullBody, "thread")
	if err != nil {
		return nil, types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
	}
	// NOTE: A plain Messages reply is continuable locally, but the upstream won't hold its thread.
	t.acceptsThread = false
	t.attemptUpstream = conversationUpstream{}
	return plain, nil
}

func rejectsThreadField(resp *http.Response) bool {
	// NOTE: Leave the original error readable for normal handling if the rejection is unrelated.
	preview, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	resp.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(preview), resp.Body), resp.Body}
	if err != nil {
		return false
	}
	var rejection dto.GeneralErrorResponse
	message := string(preview)
	if common.Unmarshal(preview, &rejection) == nil {
		message = rejection.ToMessage()
	}
	return strings.EqualFold(strings.TrimSpace(message), "thread: Extra inputs are not permitted")
}

// SetUpstreamBeta adds the message-threads beta to the headers of an upstream request that carries a thread.
func (t *MessageThreadTurn) SetUpstreamBeta(header http.Header) {
	if t == nil {
		return
	}
	if !t.acceptsThread {
		removeMessageThreadsBeta(header)
		return
	}
	tokens := messageThreadBetaTokens(header)
	if slices.Contains(tokens, messageThreadsBeta) {
		return
	}
	header.Set("anthropic-beta", strings.Join(append(tokens, messageThreadsBeta), ","))
}

// Observe takes every response payload the client received.
func (t *MessageThreadTurn) Observe(payload []byte) {
	if t == nil || !t.known {
		return
	}
	t.reply.observe(payload)
}

// Commit caches the conversation under the id of the completed message; nothing is cached when the reply was not complete.
func (t *MessageThreadTurn) Commit() {
	if t == nil || !t.known {
		return
	}
	messageID, assistant, ok := t.reply.message()
	if !ok {
		return
	}
	record := t.buildRecord(assistant)
	key := messageThreadKey(t.userID, t.tokenID, t.dataMasking, messageID)
	if !t.continued {
		t.store.create(key, record, t.attemptUpstream)
		return
	}
	t.store.extend(messageThreadKey(t.userID, t.tokenID, t.dataMasking, t.previousMessageID), key, record, t.attemptUpstream)
}

func (t *MessageThreadTurn) buildRecord(assistant []byte) []byte {
	record := []byte{'{'}
	if len(t.system) > 0 {
		record = append(append(record, `"system":`...), t.system...)
		record = append(record, ',')
	}
	if len(t.tools) > 0 {
		record = append(append(record, `"tools":`...), t.tools...)
		record = append(record, ',')
	}
	// NOTE: A request that sends the conversation in full may carry only 4 cache breakpoints, so stored messages keep none.
	messages := joinConversationItems(withoutCacheBreakpoints(t.newMessages), assistant)
	record = append(append(record, `"messages":`...), bracketConversationItems(messages)...)
	return append(record, '}')
}

func acceptsMessageThread(info *relaycommon.RelayInfo) bool {
	return info.ChannelMeta != nil &&
		info.ChannelSetting.MessageThreadsEnabled &&
		info.ApiType == constant.APITypeAnthropic &&
		!model_setting.GetGlobalSettings().PassThroughRequestEnabled &&
		!info.ChannelSetting.PassThroughBodyEnabled
}

// expandMessageThreadBody puts the cached conversation in front of the new messages, and restores the system and tools
// the thread was created with.
func expandMessageThreadBody(body, history, newMessages []byte) ([]byte, error) {
	var messages []byte
	var system, tools gjson.Result
	for i, record := range gjson.ParseBytes(bracketConversationItems(history)).Array() {
		if i == 0 {
			system, tools = record.Get("system"), record.Get("tools")
		}
		record.Get("messages").ForEach(func(_, message gjson.Result) bool {
			messages = appendCommaSeparated(messages, message.Raw)
			return true
		})
	}
	expanded, err := sjson.SetRawBytes(body, "messages", bracketConversationItems(joinConversationItems(messages, newMessages)))
	if err != nil {
		return nil, err
	}
	for _, field := range []struct {
		name  string
		value gjson.Result
	}{{"system", system}, {"tools", tools}} {
		if !field.value.Exists() {
			continue
		}
		if expanded, err = sjson.SetRawBytes(expanded, field.name, []byte(field.value.Raw)); err != nil {
			return nil, err
		}
	}
	return expanded, nil
}

func withoutCacheBreakpoints(messages []byte) []byte {
	if !bytes.Contains(messages, []byte(`"cache_control"`)) {
		return messages
	}
	var stripped []byte
	for _, message := range gjson.ParseBytes(bracketConversationItems(messages)).Array() {
		raw := deleteCacheControl([]byte(message.Raw), message.Get("content"), "content")
		stripped = appendCommaSeparated(stripped, string(raw))
	}
	return stripped
}

// deleteCacheControl removes cache_control from the blocks of the content array at path and from the blocks nested in them.
func deleteCacheControl(raw []byte, content gjson.Result, path string) []byte {
	if !content.IsArray() {
		return raw
	}
	for i, block := range content.Array() {
		blockPath := path + "." + strconv.Itoa(i)
		if block.Get("cache_control").Exists() {
			if deleted, err := sjson.DeleteBytes(raw, blockPath+".cache_control"); err == nil {
				raw = deleted
			}
		}
		raw = deleteCacheControl(raw, block.Get("content"), blockPath+".content")
	}
	return raw
}

func setMessageThreadField(body []byte, field messageThreadField) ([]byte, error) {
	raw, err := common.Marshal(field)
	if err != nil {
		return nil, err
	}
	return sjson.SetRawBytes(body, "thread", raw)
}

func messageThreadKey(userID int, tokenID int, dataMasking bool, messageID string) string {
	if dataMasking {
		return strconv.Itoa(userID) + ":dm:" + strconv.Itoa(tokenID) + ":thread:" + messageID
	}
	return strconv.Itoa(userID) + ":thread:" + messageID
}

// presentField returns the raw JSON of a request field, or nil when it is absent or null.
func presentField(body []byte, path string) []byte {
	field := gjson.GetBytes(body, path)
	if !field.Exists() || field.Type == gjson.Null {
		return nil
	}
	return []byte(field.Raw)
}

// messageThreadBetaTokens lists the beta names of every anthropic-beta header value.
func messageThreadBetaTokens(header http.Header) []string {
	var tokens []string
	for _, value := range header.Values("anthropic-beta") {
		for _, token := range strings.Split(value, ",") {
			if token = strings.TrimSpace(token); token != "" {
				tokens = append(tokens, token)
			}
		}
	}
	return tokens
}

func removeMessageThreadsBeta(header http.Header) {
	remaining := slices.DeleteFunc(messageThreadBetaTokens(header), func(token string) bool { return token == messageThreadsBeta })
	header.Del("anthropic-beta")
	if len(remaining) > 0 {
		header.Set("anthropic-beta", strings.Join(remaining, ","))
	}
}

func messageThreadNotFoundError() *types.NewAPIError {
	return types.WithClaudeError(types.ClaudeError{
		Type:    "not_found_error",
		Message: "The thread to continue is not available. Resend the full conversation with thread type create.",
		Details: json.RawMessage(`{"error_code":"thread_not_found"}`),
	}, http.StatusNotFound, types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
}

func messageThreadRequestError(message string) *types.NewAPIError {
	return types.WithClaudeError(types.ClaudeError{
		Type:    "invalid_request_error",
		Message: message,
		Details: json.RawMessage(`{"error_code":"thread_unsupported_request"}`),
	}, http.StatusBadRequest, types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
}
