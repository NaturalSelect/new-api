package claude

import (
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/dto"
)

// NOTE: Keys are Claude identifiers; the original names are needed when returning tool calls to Chat.
type claudeIdentifiers map[string]string

func (names claudeIdentifiers) assign(original string) string {
	if original == "" {
		return ""
	}
	const limit = 64
	base := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' {
			return r
		}
		return '_'
	}, original)
	base = base[:min(len(base), limit)]
	name := base
	for i := 1; names[name] != "" && names[name] != original; i++ {
		suffix := "_" + strconv.Itoa(i)
		name = base[:min(len(base), limit-len(suffix))] + suffix
	}
	names[name] = original
	return name
}

func (names claudeIdentifiers) restore(block *dto.ClaudeMediaMessage) {
	if block.Type == "tool_use" && names[block.Name] != "" {
		block.Name = names[block.Name]
	}
}

func (b *claudeInputBuilder) addChatToolOutput(id string, message dto.Message) error {
	if _, paired := b.callIDs[id]; !paired || message.IsStringContent() {
		b.addToolOutput(id, message.Content, message.CacheControl)
		return nil
	}
	if part, ok := message.Content.(map[string]any); ok && part["type"] != nil {
		message.Content = []any{part}
	}
	blocks, err := b.chatContentBlocks(message)
	if err != nil {
		return err
	}
	// NOTE: Claude accepts a cache breakpoint on tool_result, not inside its content.
	cache := message.CacheControl
	for i := len(blocks) - 1; i >= 0; i-- {
		if len(blocks[i].CacheControl) > 0 {
			cache = blocks[i].CacheControl
			blocks[i].CacheControl = nil
		}
	}
	if len(blocks) == 0 {
		b.addToolOutput(id, extractResponsesOutputText(message.Content), cache)
	} else {
		b.addToolOutput(id, blocks, cache)
	}
	return nil
}

func chatFunctionName(ref map[string]any) string {
	if function, ok := ref["function"].(map[string]any); ok {
		if name, _ := function["name"].(string); name != "" {
			return name
		}
	}
	name, _ := ref["name"].(string)
	return name
}

func chatToolSelection(choice any) (any, map[string]bool) {
	obj, ok := choice.(map[string]any)
	if !ok || obj["type"] != "allowed_tools" {
		return choice, nil
	}
	selection, ok := obj["allowed_tools"].(map[string]any)
	if !ok {
		selection = obj
	}
	// NOTE: Match original names before aliasing so a collision cannot expand the allowlist.
	allowed := make(map[string]bool)
	refs, _ := selection["tools"].([]any)
	for _, ref := range refs {
		if tool, ok := ref.(map[string]any); ok {
			allowed[chatFunctionName(tool)] = true
		}
	}
	if selection["mode"] == "required" {
		return "required", allowed
	}
	return "auto", allowed
}

func (names claudeIdentifiers) functionTool(tool dto.ToolCallRequest) *dto.Tool {
	strict := tool.Function.Strict
	if strict == nil {
		strict = tool.Strict
	}
	cache := tool.CacheControl
	if len(cache) == 0 {
		cache = tool.Function.CacheControl
	}
	return &dto.Tool{
		Name:         names.assign(tool.Function.Name),
		Description:  tool.Function.Description,
		InputSchema:  claudeToolInputSchema(tool.Function.Parameters),
		Strict:       strict,
		CacheControl: cache,
	}
}
