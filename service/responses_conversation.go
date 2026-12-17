package service

import (
	"encoding/json"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const ResponsesConversationKeepAliveInterval = responsesConversationTTL / 2

// ResponsesConversationTurn follows one Responses request from its body to the response it completes.
type ResponsesConversationTurn struct {
	userID             int
	tokenID            int
	dataMasking        bool
	known              bool
	previousResponseID string
	newItems           []byte
	newItemCount       int
	holder             conversationUpstream
	outputItems        [][]byte
	responseID         string

	attemptUpstream conversationUpstream
}

// BeginResponsesConversationTurn returns the request body with the cached conversation behind previous_response_id
// expanded into input, or body untouched when there is nothing to expand.
func BeginResponsesConversationTurn(userID int, body []byte) ([]byte, *ResponsesConversationTurn) {
	return BeginResponsesConversationTurnWithScope(userID, 0, false, body)
}

func BeginResponsesConversationTurnWithScope(userID int, tokenID int, dataMasking bool, body []byte) ([]byte, *ResponsesConversationTurn) {
	turn := &ResponsesConversationTurn{userID: userID, tokenID: tokenID, dataMasking: dataMasking}
	newItems, newItemCount, ok := responsesInputItems(gjson.GetBytes(body, "input"))
	if !ok {
		return body, turn
	}
	previousResponseID := gjson.GetBytes(body, "previous_response_id").String()
	if previousResponseID == "" {
		turn.known = true
		turn.newItems = newItems
		turn.newItemCount = newItemCount
		return body, turn
	}
	history, holder, found := getResponsesConversationStore().load(responsesConversationKey(userID, tokenID, dataMasking, previousResponseID))
	if !found {
		return body, turn
	}
	expanded, err := expandResponsesConversationBody(body, joinConversationItems(history, newItems))
	if err != nil {
		common.SysError("failed to expand responses conversation: " + err.Error())
		return body, turn
	}
	turn.known = true
	turn.previousResponseID = previousResponseID
	turn.newItems = newItems
	turn.newItemCount = newItemCount
	turn.holder = holder
	return expanded, turn
}

// Continuation reports which cached response this turn was expanded from and the items the client added on top of it.
func (t *ResponsesConversationTurn) Continuation() (previousResponseID string, newInput json.RawMessage, ok bool) {
	if t.previousResponseID == "" {
		return "", nil, false
	}
	return t.previousResponseID, bracketConversationItems(t.newItems), true
}

// Continues reports whether this turn was expanded from a cached response.
func (t *ResponsesConversationTurn) Continues() bool {
	return t != nil && t.previousResponseID != ""
}

func (t *ResponsesConversationTurn) NewItemCount() int {
	if t == nil {
		return 0
	}
	return t.newItemCount
}

// Observe takes every stream event the client received, or the whole body of a reply that was not streamed.
func (t *ResponsesConversationTurn) Observe(event []byte) {
	if gjson.GetBytes(event, "type").String() == dto.ResponsesOutputTypeItemDone {
		if item, ok := replayableOutputItem(gjson.GetBytes(event, "item")); ok {
			t.outputItems = append(t.outputItems, item)
		}
		return
	}
	if responseID, ok := relaycommon.ParseResponsesSocketCompletedEvent(event); ok {
		t.responseID = responseID
		return
	}
	t.observeCompletedResponse(event)
}

// NOTE: A reply that was not streamed is the response object itself, which has no event type.
func (t *ResponsesConversationTurn) observeCompletedResponse(body []byte) {
	response := gjson.ParseBytes(body)
	if response.Get("type").Exists() || response.Get("object").String() != "response" || response.Get("status").String() != "completed" {
		return
	}
	responseID := response.Get("id").String()
	if responseID == "" {
		return
	}
	response.Get("output").ForEach(func(_, item gjson.Result) bool {
		if replayable, ok := replayableOutputItem(item); ok {
			t.outputItems = append(t.outputItems, replayable)
		}
		return true
	})
	t.responseID = responseID
}

// Commit caches the conversation under the completed response id; ok is false when nothing was cached.
func (t *ResponsesConversationTurn) Commit() (responseID string, ok bool) {
	if !t.known || t.responseID == "" {
		return "", false
	}
	items := joinConversationItems(append([][]byte{t.newItems}, t.outputItems...)...)
	store := getResponsesConversationStore()
	key := responsesConversationKey(t.userID, t.tokenID, t.dataMasking, t.responseID)
	if t.previousResponseID == "" {
		store.create(key, items, t.attemptUpstream)
		return t.responseID, true
	}
	if !store.extend(responsesConversationKey(t.userID, t.tokenID, t.dataMasking, t.previousResponseID), key, items, t.attemptUpstream) {
		return "", false
	}
	return t.responseID, true
}

// KeepResponsesConversationAlive restarts the expiry of a cached conversation; a miss does nothing.
func KeepResponsesConversationAlive(userID int, responseID string) {
	KeepResponsesConversationAliveWithScope(userID, 0, false, responseID)
}

func KeepResponsesConversationAliveWithScope(userID int, tokenID int, dataMasking bool, responseID string) {
	getResponsesConversationStore().keepAlive(responsesConversationKey(userID, tokenID, dataMasking, responseID))
}

func responsesConversationKey(userID int, tokenID int, dataMasking bool, responseID string) string {
	if dataMasking {
		return strconv.Itoa(userID) + ":dm:" + strconv.Itoa(tokenID) + ":" + responseID
	}
	return strconv.Itoa(userID) + ":" + responseID
}

// responsesInputItems joins the items of a request input with commas; ok is false for an input that is not text, an array or absent.
func responsesInputItems(input gjson.Result) (items []byte, count int, ok bool) {
	switch {
	case !input.Exists() || input.Type == gjson.Null:
		return nil, 0, true
	case input.Type == gjson.String:
		return []byte(`{"type":"message","role":"user","content":` + input.Raw + `}`), 1, true
	case input.IsArray():
		input.ForEach(func(_, item gjson.Result) bool {
			items = appendCommaSeparated(items, item.Raw)
			count++
			return true
		})
		return items, count, true
	}
	return nil, 0, false
}

func expandResponsesConversationBody(body, items []byte) ([]byte, error) {
	expanded, err := sjson.SetRawBytes(body, "input", bracketConversationItems(items))
	if err != nil {
		return nil, err
	}
	return sjson.DeleteBytes(expanded, "previous_response_id")
}

func bracketConversationItems(items []byte) []byte {
	array := make([]byte, 0, len(items)+2)
	array = append(array, '[')
	array = append(array, items...)
	return append(array, ']')
}

func appendCommaSeparated(items []byte, raw string) []byte {
	if len(items) > 0 {
		items = append(items, ',')
	}
	return append(items, raw...)
}

func joinConversationItems(parts ...[]byte) []byte {
	var joined []byte
	for _, part := range parts {
		if len(part) == 0 {
			continue
		}
		if len(joined) > 0 {
			joined = append(joined, ',')
		}
		joined = append(joined, part...)
	}
	return joined
}

// NOTE: Item ids only resolve on the upstream that issued them, so they are not replayed; a reasoning item without encrypted content keeps its required id.
func replayableOutputItem(item gjson.Result) ([]byte, bool) {
	if !item.IsObject() {
		return nil, false
	}
	itemType := item.Get("type").String()
	raw := []byte(item.Raw)
	if itemType == "reasoning" && item.Get("encrypted_content").String() == "" {
		return raw, true
	}
	switch itemType {
	case "message", "reasoning", "function_call", "custom_tool_call":
		stripped, err := sjson.DeleteBytes(raw, "id")
		if err != nil {
			return nil, false
		}
		return stripped, true
	}
	return raw, true
}
