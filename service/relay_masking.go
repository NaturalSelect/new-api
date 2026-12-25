package service

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/datamasking"
	"github.com/QuantumNous/new-api/types"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const (
	maxMaskingBodyBytes   = 32 << 20
	maxMaskingOutputBytes = 64 << 20
	maxMaskingJSONDepth   = 64
)

type RelayMasking struct {
	Masker      *datamasking.Masker
	RelayFormat types.RelayFormat
	TokenID     int
}

func NewRelayMasking(tokenID int, relayFormat types.RelayFormat) (*RelayMasking, error) {
	masker, err := NewTokenMasker(tokenID)
	if err != nil {
		return nil, err
	}
	return &RelayMasking{
		Masker:      masker,
		RelayFormat: relayFormat,
		TokenID:     tokenID,
	}, nil
}

func (rm *RelayMasking) MaskRequestBody(body []byte) ([]byte, bool, error) {
	if len(body) > maxMaskingBodyBytes {
		return nil, false, fmt.Errorf("request body exceeds data masking limit (%d bytes)", maxMaskingBodyBytes)
	}
	if !gjson.ValidBytes(body) {
		return nil, false, errors.New("invalid JSON request body for data masking")
	}

	var out []byte
	var changed bool
	var err error

	switch rm.RelayFormat {
	case types.RelayFormatOpenAI:
		out, changed, err = rm.transformOpenAIChatRequest(body, true)
	case types.RelayFormatOpenAIResponses, types.RelayFormatOpenAIResponsesCompaction:
		out, changed, err = rm.transformResponsesRequest(body, true)
	case types.RelayFormatClaude:
		out, changed, err = rm.transformClaudeRequest(body, true)
	case types.RelayFormatGemini:
		out, changed, err = rm.transformGeminiRequest(body, true)
	default:
		return body, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if !changed {
		return body, false, nil
	}
	if len(out) > maxMaskingOutputBytes {
		return nil, false, fmt.Errorf("masked request body exceeds limit (%d bytes)", maxMaskingOutputBytes)
	}
	return out, true, nil
}

func (rm *RelayMasking) RestoreResponseBody(body []byte) ([]byte, bool) {
	if len(body) == 0 || !gjson.ValidBytes(body) {
		return body, false
	}

	var out []byte
	var changed bool
	var err error

	switch rm.RelayFormat {
	case types.RelayFormatOpenAI:
		out, changed, err = rm.transformOpenAIChatResponse(body)
	case types.RelayFormatOpenAIResponses, types.RelayFormatOpenAIResponsesCompaction:
		out, changed, err = rm.transformResponsesResponse(body)
	case types.RelayFormatClaude:
		out, changed, err = rm.transformClaudeResponse(body)
	case types.RelayFormatGemini:
		out, changed, err = rm.transformGeminiResponse(body)
	default:
		return body, false
	}
	if err != nil || !changed {
		return body, false
	}
	return out, true
}

func (rm *RelayMasking) RestoreErrorBody(body []byte) ([]byte, bool) {
	if len(body) == 0 {
		return body, false
	}
	if gjson.ValidBytes(body) {
		out := body
		changed := false
		for _, path := range []string{"error.message", "message", "detail"} {
			res := gjson.GetBytes(out, path)
			if res.Exists() && res.Type == gjson.String {
				if restored, ok := rm.Masker.RestoreText(res.String()); ok {
					if updated, err := sjson.SetBytes(out, path, restored); err == nil {
						out = updated
						changed = true
					}
				}
			}
		}
		if changed {
			return out, true
		}
		return body, false
	}
	if restored, ok := rm.Masker.RestoreText(string(body)); ok {
		return []byte(restored), true
	}
	return body, false
}

func (rm *RelayMasking) transformText(s string, mask bool) (string, bool, error) {
	if mask {
		return rm.Masker.MaskText(s)
	}
	out, changed := rm.Masker.RestoreText(s)
	return out, changed, nil
}

func (rm *RelayMasking) transformStringAt(doc []byte, path string, mask bool) ([]byte, bool, error) {
	res := gjson.GetBytes(doc, path)
	if !res.Exists() || res.Type != gjson.String {
		return doc, false, nil
	}
	updated, changed, err := rm.transformText(res.String(), mask)
	if err != nil || !changed {
		return doc, false, err
	}
	next, err := sjson.SetBytes(doc, path, updated)
	if err != nil {
		return nil, false, err
	}
	return next, true, nil
}

func (rm *RelayMasking) transformJSONStringAt(doc []byte, path string, mask bool) ([]byte, bool, error) {
	res := gjson.GetBytes(doc, path)
	if !res.Exists() || res.Type != gjson.String {
		return doc, false, nil
	}
	raw := res.String()
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[') && gjson.Valid(raw) {
		transformed, changed, err := rm.transformJSONValueBytes([]byte(raw), mask)
		if err != nil {
			return nil, false, err
		}
		if !changed {
			return doc, false, nil
		}
		next, err := sjson.SetBytes(doc, path, string(transformed))
		if err != nil {
			return nil, false, err
		}
		return next, true, nil
	}
	return rm.transformStringAt(doc, path, mask)
}

func (rm *RelayMasking) transformJSONValueAt(doc []byte, path string, mask bool) ([]byte, bool, error) {
	res := gjson.GetBytes(doc, path)
	if !res.Exists() || res.Type == gjson.Null {
		return doc, false, nil
	}
	transformed, changed, err := rm.transformJSONValueBytes([]byte(res.Raw), mask)
	if err != nil || !changed {
		return doc, false, err
	}
	next, err := sjson.SetRawBytes(doc, path, transformed)
	if err != nil {
		return nil, false, err
	}
	return next, true, nil
}

func (rm *RelayMasking) transformJSONValueBytes(raw []byte, mask bool) ([]byte, bool, error) {
	if mask {
		return transformJSONStrings(raw, rm.Masker.MaskField)
	}
	return transformJSONStrings(raw, func(_, value string) (string, bool, error) {
		return rm.transformText(value, false)
	})
}

func transformJSONStrings(raw []byte, transform func(name, value string) (string, bool, error)) ([]byte, bool, error) {
	if !gjson.ValidBytes(raw) {
		return nil, false, errors.New("invalid JSON for data masking")
	}
	// NOTE: Replace only string spans so large numeric IDs never pass through float64.
	var out []byte
	cursor := 0
	var visit func(string, gjson.Result, int) error
	visit = func(name string, v gjson.Result, depth int) error {
		if depth > maxMaskingJSONDepth {
			return fmt.Errorf("JSON nesting depth exceeds limit (%d)", maxMaskingJSONDepth)
		}
		switch v.Type {
		case gjson.String:
			value, changed, err := transform(name, v.String())
			if err != nil || !changed {
				return err
			}
			encoded, err := common.Marshal(value)
			if err != nil {
				return err
			}
			out = append(out, raw[cursor:v.Index]...)
			out = append(out, encoded...)
			cursor = v.Index + len(v.Raw)
		case gjson.JSON:
			var err error
			// NOTE: Names inside a credential object, such as kubeconfig, can be arbitrary.
			credential := datamasking.IsCredentialField(name)
			v.ForEach(func(key, child gjson.Result) bool {
				field := name
				if !credential && key.Type == gjson.String {
					field = key.String()
				}
				err = visit(field, child, depth+1)
				return err == nil
			})
			return err
		}
		return nil
	}
	if err := visit("", gjson.ParseBytes(raw), 0); err != nil {
		return nil, false, err
	}
	if cursor == 0 {
		return raw, false, nil
	}
	return append(out, raw[cursor:]...), true, nil
}

func (rm *RelayMasking) transformToolOutput(doc []byte, path string, mask bool) ([]byte, bool, error) {
	out := gjson.GetBytes(doc, path)
	if out.Type == gjson.String {
		return rm.transformJSONStringAt(doc, path, mask)
	}
	if out.IsObject() {
		return rm.transformJSONValueAt(doc, path, mask)
	}
	return rm.transformContentParts(doc, path, mask)
}

func (rm *RelayMasking) transformContentParts(doc []byte, path string, mask bool) ([]byte, bool, error) {
	res := gjson.GetBytes(doc, path)
	if !res.Exists() {
		return doc, false, nil
	}
	if res.Type == gjson.String {
		return rm.transformStringAt(doc, path, mask)
	}
	if !res.IsArray() {
		return doc, false, nil
	}
	changed := false
	arr := res.Array()
	for i, part := range arr {
		pPath := path + "." + strconv.Itoa(i)
		ptype := part.Get("type").String()
		switch ptype {
		case "image_url", "input_image", "input_audio", "input_file", "image", "document", "redacted_thinking":
			continue
		case "refusal":
			var c bool
			var err error
			doc, c, err = rm.transformStringAt(doc, pPath+".refusal", mask)
			if err != nil {
				return nil, false, err
			}
			changed = changed || c
		case "thinking":
			var c bool
			var err error
			doc, c, err = rm.transformStringAt(doc, pPath+".thinking", mask)
			if err != nil {
				return nil, false, err
			}
			changed = changed || c
		case "tool_use", "server_tool_use":
			var c bool
			var err error
			doc, c, err = rm.transformJSONValueAt(doc, pPath+".input", mask)
			if err != nil {
				return nil, false, err
			}
			changed = changed || c
		case "tool_result", "web_search_tool_result":
			var c bool
			var err error
			doc, c, err = rm.transformToolOutput(doc, pPath+".content", mask)
			if err != nil {
				return nil, false, err
			}
			changed = changed || c
		default:
			if part.Get("text").Type == gjson.String {
				var c bool
				var err error
				doc, c, err = rm.transformJSONStringAt(doc, pPath+".text", mask)
				if err != nil {
					return nil, false, err
				}
				changed = changed || c
			}
		}
	}
	return doc, changed, nil
}

func (rm *RelayMasking) transformOpenAIChatRequest(doc []byte, mask bool) ([]byte, bool, error) {
	changed := false
	for _, field := range []string{"prefix", "suffix"} {
		var c bool
		var err error
		doc, c, err = rm.transformStringAt(doc, field, mask)
		if err != nil {
			return nil, false, err
		}
		changed = changed || c
	}

	msgs := gjson.GetBytes(doc, "messages")
	if msgs.IsArray() {
		for i, msg := range msgs.Array() {
			mPath := "messages." + strconv.Itoa(i)
			var c bool
			var err error
			switch msg.Get("role").String() {
			case "tool", "function":
				doc, c, err = rm.transformToolOutput(doc, mPath+".content", mask)
			default:
				doc, c, err = rm.transformContentParts(doc, mPath+".content", mask)
			}
			if err != nil {
				return nil, false, err
			}
			changed = changed || c

			if msg.Get("function_call.arguments").Exists() {
				doc, c, err = rm.transformJSONStringAt(doc, mPath+".function_call.arguments", mask)
				if err != nil {
					return nil, false, err
				}
				changed = changed || c
			}

			tcs := msg.Get("tool_calls")
			if tcs.IsArray() {
				for j := range tcs.Array() {
					tcPath := mPath + ".tool_calls." + strconv.Itoa(j) + ".function.arguments"
					doc, c, err = rm.transformJSONStringAt(doc, tcPath, mask)
					if err != nil {
						return nil, false, err
					}
					changed = changed || c
				}
			}
		}
	}
	return doc, changed, nil
}

func (rm *RelayMasking) transformOpenAIChatResponse(doc []byte) ([]byte, bool, error) {
	changed := false
	choices := gjson.GetBytes(doc, "choices")
	if choices.IsArray() {
		for i, choice := range choices.Array() {
			cPath := "choices." + strconv.Itoa(i)
			var c bool
			var err error
			doc, c, err = rm.transformStringAt(doc, cPath+".text", false)
			if err != nil {
				return nil, false, err
			}
			changed = changed || c

			if choice.Get("message").Exists() {
				mPath := cPath + ".message"
				doc, c, err = rm.transformContentParts(doc, mPath+".content", false)
				if err != nil {
					return nil, false, err
				}
				changed = changed || c
				for _, f := range []string{"reasoning_content", "reasoning", "refusal"} {
					doc, c, err = rm.transformStringAt(doc, mPath+"."+f, false)
					if err != nil {
						return nil, false, err
					}
					changed = changed || c
				}
				doc, c, err = rm.transformJSONStringAt(doc, mPath+".function_call.arguments", false)
				if err != nil {
					return nil, false, err
				}
				changed = changed || c
				tcs := choice.Get("message.tool_calls")
				if tcs.IsArray() {
					for j := range tcs.Array() {
						doc, c, err = rm.transformJSONStringAt(doc, mPath+".tool_calls."+strconv.Itoa(j)+".function.arguments", false)
						if err != nil {
							return nil, false, err
						}
						changed = changed || c
					}
				}
			}
		}
	}
	return doc, changed, nil
}

func (rm *RelayMasking) transformResponsesItems(doc []byte, path string, mask bool) ([]byte, bool, error) {
	res := gjson.GetBytes(doc, path)
	if !res.Exists() {
		return doc, false, nil
	}
	if res.Type == gjson.String {
		return rm.transformStringAt(doc, path, mask)
	}
	if !res.IsArray() {
		return doc, false, nil
	}
	changed := false
	for i, item := range res.Array() {
		iPath := path + "." + strconv.Itoa(i)
		itype := item.Get("type").String()
		var c bool
		var err error
		switch itype {
		case "function_call":
			doc, c, err = rm.transformJSONStringAt(doc, iPath+".arguments", mask)
			if err != nil {
				return nil, false, err
			}
			changed = changed || c
		case "function_call_output", "custom_tool_call_output":
			doc, c, err = rm.transformToolOutput(doc, iPath+".output", mask)
			if err != nil {
				return nil, false, err
			}
			changed = changed || c
		case "custom_tool_call":
			doc, c, err = rm.transformJSONStringAt(doc, iPath+".input", mask)
			if err != nil {
				return nil, false, err
			}
			changed = changed || c
		case "reasoning":
			// NOTE: Never touch encrypted_content; only transform summary/content text parts.
			doc, c, err = rm.transformContentParts(doc, iPath+".summary", mask)
			if err != nil {
				return nil, false, err
			}
			changed = changed || c
			doc, c, err = rm.transformContentParts(doc, iPath+".content", mask)
			if err != nil {
				return nil, false, err
			}
			changed = changed || c
		default:
			if item.Get("content").Exists() {
				doc, c, err = rm.transformContentParts(doc, iPath+".content", mask)
				if err != nil {
					return nil, false, err
				}
				changed = changed || c
			}
		}
	}
	return doc, changed, nil
}

func (rm *RelayMasking) transformResponsesRequest(doc []byte, mask bool) ([]byte, bool, error) {
	changed := false
	doc, c, err := rm.transformStringAt(doc, "instructions", mask)
	if err != nil {
		return nil, false, err
	}
	changed = changed || c

	doc, c, err = rm.transformResponsesItems(doc, "input", mask)
	if err != nil {
		return nil, false, err
	}
	changed = changed || c
	return doc, changed, nil
}

func (rm *RelayMasking) transformResponsesResponse(doc []byte) ([]byte, bool, error) {
	changed := false
	for _, field := range []string{"instructions", "output_text"} {
		var c bool
		var err error
		doc, c, err = rm.transformStringAt(doc, field, false)
		if err != nil {
			return nil, false, err
		}
		changed = changed || c
	}
	doc, c, err := rm.transformResponsesItems(doc, "output", false)
	if err != nil {
		return nil, false, err
	}
	changed = changed || c
	return doc, changed, nil
}

func (rm *RelayMasking) transformClaudeRequest(doc []byte, mask bool) ([]byte, bool, error) {
	changed := false
	doc, c, err := rm.transformContentParts(doc, "system", mask)
	if err != nil {
		return nil, false, err
	}
	changed = changed || c

	msgs := gjson.GetBytes(doc, "messages")
	if msgs.IsArray() {
		for i := range msgs.Array() {
			doc, c, err = rm.transformContentParts(doc, "messages."+strconv.Itoa(i)+".content", mask)
			if err != nil {
				return nil, false, err
			}
			changed = changed || c
		}
	}
	return doc, changed, nil
}

func (rm *RelayMasking) transformClaudeResponse(doc []byte) ([]byte, bool, error) {
	return rm.transformContentParts(doc, "content", false)
}

func (rm *RelayMasking) transformGeminiParts(doc []byte, path string, mask bool) ([]byte, bool, error) {
	parts := gjson.GetBytes(doc, path)
	if !parts.IsArray() {
		return doc, false, nil
	}
	changed := false
	for i, part := range parts.Array() {
		pPath := path + "." + strconv.Itoa(i)
		var c bool
		var err error
		if part.Get("text").Type == gjson.String {
			doc, c, err = rm.transformStringAt(doc, pPath+".text", mask)
			if err != nil {
				return nil, false, err
			}
			changed = changed || c
		}
		for _, fcKey := range []string{"functionCall", "function_call"} {
			if part.Get(fcKey + ".args").Exists() {
				doc, c, err = rm.transformJSONValueAt(doc, pPath+"."+fcKey+".args", mask)
				if err != nil {
					return nil, false, err
				}
				changed = changed || c
			}
		}
		for _, frKey := range []string{"functionResponse", "function_response"} {
			if part.Get(frKey + ".response").Exists() {
				doc, c, err = rm.transformJSONValueAt(doc, pPath+"."+frKey+".response", mask)
				if err != nil {
					return nil, false, err
				}
				changed = changed || c
			}
		}
	}
	return doc, changed, nil
}

func (rm *RelayMasking) transformGeminiRequest(doc []byte, mask bool) ([]byte, bool, error) {
	changed := false
	for _, sysKey := range []string{"systemInstruction", "system_instruction"} {
		sys := gjson.GetBytes(doc, sysKey)
		if !sys.Exists() {
			continue
		}
		var c bool
		var err error
		if sys.Type == gjson.String {
			doc, c, err = rm.transformStringAt(doc, sysKey, mask)
		} else {
			doc, c, err = rm.transformGeminiParts(doc, sysKey+".parts", mask)
		}
		if err != nil {
			return nil, false, err
		}
		changed = changed || c
	}

	contents := gjson.GetBytes(doc, "contents")
	if contents.IsArray() {
		for i := range contents.Array() {
			var c bool
			var err error
			doc, c, err = rm.transformGeminiParts(doc, "contents."+strconv.Itoa(i)+".parts", mask)
			if err != nil {
				return nil, false, err
			}
			changed = changed || c
		}
	}
	return doc, changed, nil
}

func (rm *RelayMasking) transformGeminiResponse(doc []byte) ([]byte, bool, error) {
	changed := false
	candidates := gjson.GetBytes(doc, "candidates")
	if candidates.IsArray() {
		for i := range candidates.Array() {
			var c bool
			var err error
			doc, c, err = rm.transformGeminiParts(doc, "candidates."+strconv.Itoa(i)+".content.parts", false)
			if err != nil {
				return nil, false, err
			}
			changed = changed || c
		}
	}
	return doc, changed, nil
}
