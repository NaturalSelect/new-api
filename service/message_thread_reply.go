package service

import (
	"encoding/json"
	"sort"
	"strings"

	"github.com/QuantumNous/new-api/common"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const (
	messageThreadToolUseBlock       = "tool_use"
	messageThreadServerToolUseBlock = "server_tool_use"
)

type messageThreadReply struct {
	messageID    string
	content      []byte
	blocks       map[int]*messageThreadBlock
	complete     bool
	unreplayable bool
}

type messageThreadBlock struct {
	kind         string
	start        []byte
	text         strings.Builder
	thinking     strings.Builder
	partialJSON  strings.Builder
	citations    []byte
	signature    string
	hasText      bool
	hasThinking  bool
	hasInput     bool
	hasSignature bool
	stopped      bool
	final        []byte
}

type messageThreadAssistantMessage struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

func (r *messageThreadReply) observe(payload []byte) {
	// NOTE: gjson reads leniently past garbage, so only a whole valid object is trusted.
	if !gjson.ValidBytes(payload) {
		return
	}
	event := gjson.ParseBytes(payload)
	if !event.IsObject() {
		return
	}
	switch event.Get("type").String() {
	case "message":
		r.observeMessage(event)
	case "message_start":
		if id := event.Get("message.id").String(); id != "" {
			r.messageID = id
		}
	case "content_block_start":
		r.observeBlockStart(event)
	case "content_block_delta":
		r.observeBlockDelta(event)
	case "content_block_stop":
		r.observeBlockStop(event)
	case "message_stop":
		r.complete = true
	}
}

func (r *messageThreadReply) message() (messageID string, assistantMessage []byte, ok bool) {
	if !r.complete || r.unreplayable || r.messageID == "" {
		return "", nil, false
	}
	content, ok := r.contentArray()
	if !ok {
		return "", nil, false
	}
	assistantMessage, err := common.Marshal(messageThreadAssistantMessage{Role: "assistant", Content: content})
	if err != nil {
		return "", nil, false
	}
	return r.messageID, assistantMessage, true
}

func (r *messageThreadReply) observeMessage(message gjson.Result) {
	content := message.Get("content")
	hasBlock := false
	if content.IsArray() {
		content.ForEach(func(_, _ gjson.Result) bool {
			hasBlock = true
			return false
		})
	}
	if !hasBlock {
		return
	}
	r.messageID = message.Get("id").String()
	r.content = []byte(content.Raw)
	r.complete = true
}

func (r *messageThreadReply) observeBlockStart(event gjson.Result) {
	index, ok := messageThreadBlockIndex(event)
	contentBlock := event.Get("content_block")
	if !ok || !contentBlock.IsObject() || r.blocks[index] != nil {
		r.unreplayable = true
		return
	}
	if r.blocks == nil {
		r.blocks = make(map[int]*messageThreadBlock)
	}
	r.blocks[index] = &messageThreadBlock{
		kind:  contentBlock.Get("type").String(),
		start: []byte(contentBlock.Raw),
	}
}

func (r *messageThreadReply) observeBlockDelta(event gjson.Result) {
	block := r.openBlock(event)
	if block == nil {
		return
	}
	delta := event.Get("delta")
	switch delta.Get("type").String() {
	case "text_delta":
		block.text.WriteString(delta.Get("text").String())
		block.hasText = true
	case "input_json_delta":
		block.partialJSON.WriteString(delta.Get("partial_json").String())
		block.hasInput = true
	case "thinking_delta":
		block.thinking.WriteString(delta.Get("thinking").String())
		block.hasThinking = true
	case "signature_delta":
		block.signature = delta.Get("signature").String()
		block.hasSignature = true
	case "citations_delta":
		citation := delta.Get("citation")
		if !citation.IsObject() {
			r.unreplayable = true
			return
		}
		if len(block.citations) > 0 {
			block.citations = append(block.citations, ',')
		}
		block.citations = append(block.citations, citation.Raw...)
	default:
		// NOTE: an unknown delta cannot be rebuilt faithfully, and skipping the cache beats caching a wrong turn.
		r.unreplayable = true
	}
}

func (r *messageThreadReply) observeBlockStop(event gjson.Result) {
	block := r.openBlock(event)
	if block == nil {
		return
	}
	block.stopped = true
	final, ok := block.finalize()
	if !ok {
		r.unreplayable = true
		return
	}
	block.final = final
}

func (r *messageThreadReply) openBlock(event gjson.Result) *messageThreadBlock {
	index, ok := messageThreadBlockIndex(event)
	if ok {
		if block := r.blocks[index]; block != nil && !block.stopped {
			return block
		}
	}
	r.unreplayable = true
	return nil
}

func (r *messageThreadReply) contentArray() ([]byte, bool) {
	if r.content != nil {
		return r.content, true
	}
	if len(r.blocks) == 0 {
		return nil, false
	}
	indexes := make([]int, 0, len(r.blocks))
	size := 2
	for index, block := range r.blocks {
		if !block.stopped {
			return nil, false
		}
		indexes = append(indexes, index)
		size += len(block.final) + 1
	}
	sort.Ints(indexes)
	content := make([]byte, 0, size)
	content = append(content, '[')
	for i, index := range indexes {
		if i > 0 {
			content = append(content, ',')
		}
		content = append(content, r.blocks[index].final...)
	}
	return append(content, ']'), true
}

func (b *messageThreadBlock) finalize() (final []byte, ok bool) {
	final = b.start
	var err error
	set := func(path string, value any) {
		if err == nil {
			final, err = sjson.SetBytes(final, path, value)
		}
	}
	setRaw := func(path string, raw []byte) {
		if err == nil {
			final, err = sjson.SetRawBytes(final, path, raw)
		}
	}
	if b.hasText {
		set("text", b.text.String())
	}
	if b.hasThinking {
		set("thinking", b.thinking.String())
	}
	if b.hasSignature {
		set("signature", b.signature)
	}
	if len(b.citations) > 0 {
		setRaw("citations", b.citationsArray())
	}
	if b.hasInput || b.kind == messageThreadToolUseBlock || b.kind == messageThreadServerToolUseBlock {
		input := []byte(b.partialJSON.String())
		if len(input) == 0 {
			// NOTE: a tool call without arguments streams no fragments, yet the API requires an input object on replay.
			input = []byte("{}")
		}
		if !gjson.ValidBytes(input) {
			return nil, false
		}
		setRaw("input", input)
	}
	return final, err == nil
}

func (b *messageThreadBlock) citationsArray() []byte {
	array := []byte{'['}
	if existing := gjson.GetBytes(b.start, "citations"); existing.IsArray() {
		existing.ForEach(func(_, citation gjson.Result) bool {
			array = append(array, citation.Raw...)
			array = append(array, ',')
			return true
		})
	}
	array = append(array, b.citations...)
	return append(array, ']')
}

func messageThreadBlockIndex(event gjson.Result) (int, bool) {
	index := event.Get("index")
	if index.Type != gjson.Number || index.Int() < 0 {
		return 0, false
	}
	return int(index.Int()), true
}
