package relay

import (
	"bytes"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/pkg/datamasking"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const (
	maxRestoreNonStreamBytes     = 32 << 20
	maxRestoreStreamBufferBytes  = 32 << 20
	maxRestoreToolArgsBytes      = 2 << 20
	maxRestoreTextTailBytes      = 4096
)

type restoreClientReplyWriter struct {
	gin.ResponseWriter
	masking    *service.RelayMasking
	socketTurn *relaycommon.ResponsesSocketTurn

	headersDecided bool
	isSSE          bool
	statusCode     int
	hasStatus      bool

	nonStreamBuf bytes.Buffer
	nonStreamRaw bool

	sseBuf      bytes.Buffer
	textTails   map[string]string
	toolBuffers map[string]*strings.Builder
	totalBufLen int
	streamErr   error
}

// RestoreClientReply wraps c.Writer so responses (JSON, errors, SSE) are restored at the client boundary.
func RestoreClientReply(c *gin.Context, masking *service.RelayMasking) func() error {
	original := c.Writer
	w := &restoreClientReplyWriter{
		ResponseWriter: original,
		masking:        masking,
		statusCode:     http.StatusOK,
		textTails:      make(map[string]string),
		toolBuffers:    make(map[string]*strings.Builder),
	}
	if c.Request != nil {
		w.socketTurn = relaycommon.GetResponsesSocketTurn(c.Request.Context())
	}
	c.Writer = w
	return func() error {
		c.Writer = original
		return w.finish()
	}
}

func (w *restoreClientReplyWriter) WriteHeader(code int) {
	if w.headersDecided {
		return
	}
	w.statusCode = code
	w.hasStatus = true
	if w.isEventStream() {
		w.commitSSEHeaders()
	}
}

func (w *restoreClientReplyWriter) Status() int {
	if w.hasStatus {
		return w.statusCode
	}
	return w.ResponseWriter.Status()
}

func (w *restoreClientReplyWriter) Flush() {
	if w.isSSE {
		w.ResponseWriter.Flush()
	}
}

func (w *restoreClientReplyWriter) isEventStream() bool {
	ct := strings.ToLower(w.Header().Get("Content-Type"))
	return strings.HasPrefix(ct, "text/event-stream")
}

func (w *restoreClientReplyWriter) commitSSEHeaders() {
	if w.headersDecided {
		return
	}
	w.headersDecided = true
	w.isSSE = true
	w.Header().Del("Content-Length")
	if w.hasStatus {
		w.ResponseWriter.WriteHeader(w.statusCode)
	}
}

func (w *restoreClientReplyWriter) WriteString(s string) (int, error) {
	return w.Write([]byte(s))
}

func (w *restoreClientReplyWriter) Write(data []byte) (int, error) {
	if len(data) == 0 {
		return 0, nil
	}
	if !w.headersDecided {
		if w.isEventStream() {
			w.commitSSEHeaders()
		} else {
			w.headersDecided = true
			w.isSSE = false
		}
	}

	if w.isSSE {
		if err := w.writeSSE(data); err != nil {
			w.streamErr = err
			return 0, err
		}
		return len(data), nil
	}

	if w.nonStreamRaw {
		return w.ResponseWriter.Write(data)
	}
	if w.nonStreamBuf.Len()+len(data) > maxRestoreNonStreamBytes {
		w.nonStreamRaw = true
		w.Header().Del("Content-Length")
		if w.hasStatus {
			w.ResponseWriter.WriteHeader(w.statusCode)
		}
		if w.nonStreamBuf.Len() > 0 {
			if _, err := w.ResponseWriter.Write(w.nonStreamBuf.Bytes()); err != nil {
				return 0, err
			}
			w.nonStreamBuf.Reset()
		}
		return w.ResponseWriter.Write(data)
	}
	w.nonStreamBuf.Write(data)
	return len(data), nil
}

func (w *restoreClientReplyWriter) writeSSE(data []byte) error {
	if w.sseBuf.Len()+len(data) > maxRestoreStreamBufferBytes {
		return errors.New("SSE restore buffer limit exceeded")
	}
	w.sseBuf.Write(data)
	for {
		raw := w.sseBuf.Bytes()
		endIdx, sep := findSSEEventBoundary(raw)
		if endIdx < 0 {
			break
		}
		eventBytes := append([]byte(nil), raw[:endIdx]...)
		w.sseBuf.Next(endIdx + len(sep))
		if err := w.processSSEEvent(eventBytes, sep); err != nil {
			return err
		}
	}
	return nil
}

func findSSEEventBoundary(raw []byte) (int, string) {
	lfIdx := bytes.Index(raw, []byte("\n\n"))
	crlfIdx := bytes.Index(raw, []byte("\r\n\r\n"))
	switch {
	case lfIdx >= 0 && crlfIdx >= 0:
		if lfIdx < crlfIdx {
			return lfIdx, "\n\n"
		}
		return crlfIdx, "\r\n\r\n"
	case lfIdx >= 0:
		return lfIdx, "\n\n"
	case crlfIdx >= 0:
		return crlfIdx, "\r\n\r\n"
	default:
		return -1, ""
	}
}

func (w *restoreClientReplyWriter) processSSEEvent(eventBytes []byte, sep string) error {
	lineSep := "\n"
	if sep == "\r\n\r\n" {
		lineSep = "\r\n"
	}

	rawLines := strings.Split(strings.ReplaceAll(string(eventBytes), "\r\n", "\n"), "\n")
	var metaLines []string
	var dataLines []string
	var eventName string

	for _, line := range rawLines {
		if strings.HasPrefix(line, "data:") {
			val := strings.TrimPrefix(line, "data:")
			val = strings.TrimPrefix(val, " ")
			dataLines = append(dataLines, val)
		} else {
			if strings.HasPrefix(line, "event:") {
				eventName = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			}
			metaLines = append(metaLines, line)
		}
	}

	if len(dataLines) == 0 {
		// Comment/keepalive or metadata-only event: forward verbatim.
		return w.emitRawEvent(eventBytes, sep)
	}

	joined := strings.Join(dataLines, "\n")
	trimmed := strings.TrimSpace(joined)
	if trimmed == "[DONE]" {
		if err := w.flushPendingBeforeEnd(lineSep, sep); err != nil {
			return err
		}
		return w.emitSSELines(metaLines, trimmed, lineSep, sep)
	}

	if !gjson.Valid(trimmed) {
		restored, _ := w.masking.Masker.RestoreText(joined)
		return w.emitSSELines(metaLines, restored, lineSep, sep)
	}

	payload := []byte(trimmed)
	if turn := w.socketTurn; turn != nil && turn.Capture != nil {
		turn.Capture.Socket.WriteFrame(turn.TagEvent(payload))
	}
	outJSON, err := w.processSSEPayload(eventName, payload, metaLines, lineSep, sep)
	if err != nil {
		return err
	}
	if outJSON == nil {
		return nil
	}
	return w.emitSSELines(metaLines, string(outJSON), lineSep, sep)
}

func (w *restoreClientReplyWriter) emitRawEvent(eventBytes []byte, sep string) error {
	if _, err := w.ResponseWriter.Write(eventBytes); err != nil {
		return err
	}
	_, err := w.ResponseWriter.Write([]byte(sep))
	return err
}

func (w *restoreClientReplyWriter) emitSSELines(metaLines []string, data string, lineSep string, sep string) error {
	var b strings.Builder
	for _, ml := range metaLines {
		b.WriteString(ml)
		b.WriteString(lineSep)
	}
	for i, dl := range strings.Split(data, "\n") {
		if i > 0 {
			b.WriteString(lineSep)
		}
		b.WriteString("data: ")
		b.WriteString(dl)
	}
	b.WriteString(sep)
	_, err := w.ResponseWriter.Write([]byte(b.String()))
	return err
}

func (w *restoreClientReplyWriter) appendTextTail(lane string, delta string, flush bool) string {
	combined := w.textTails[lane] + delta
	w.totalBufLen -= len(w.textTails[lane])
	delete(w.textTails, lane)

	restored, _ := w.masking.Masker.RestoreText(combined)
	if flush {
		return restored
	}
	if idx := datamasking.TrailingPrefixStart(restored); idx >= 0 && len(restored)-idx <= maxRestoreTextTailBytes {
		tail := restored[idx:]
		if w.totalBufLen+len(tail) <= maxRestoreStreamBufferBytes {
			w.textTails[lane] = tail
			w.totalBufLen += len(tail)
			return restored[:idx]
		}
	}
	return restored
}

func (w *restoreClientReplyWriter) appendToolBuf(lane string, fragment string) error {
	if fragment == "" {
		return nil
	}
	if w.totalBufLen+len(fragment) > maxRestoreStreamBufferBytes {
		return errors.New("tool arguments restore buffer limit exceeded")
	}
	b, ok := w.toolBuffers[lane]
	if !ok {
		b = &strings.Builder{}
		w.toolBuffers[lane] = b
	}
	if b.Len()+len(fragment) > maxRestoreToolArgsBytes {
		return errors.New("single tool arguments buffer limit exceeded")
	}
	b.WriteString(fragment)
	w.totalBufLen += len(fragment)
	return nil
}

func (w *restoreClientReplyWriter) drainToolBuf(lane string) string {
	b, ok := w.toolBuffers[lane]
	if !ok {
		return ""
	}
	w.totalBufLen -= b.Len()
	raw := b.String()
	delete(w.toolBuffers, lane)
	return w.restoreJSONOrText(raw)
}

func (w *restoreClientReplyWriter) restoreJSONOrText(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[') && gjson.Valid(raw) {
		doc := []byte(`{"v":` + raw + `}`)
		// Unmarshal via sjson/Masker helper by wrapping as string inside transformJSONStringAt
		if wrapped, err := sjson.SetBytes([]byte(`{}`), "v", raw); err == nil {
			if out, changed := w.restoreWrappedJSONString(wrapped); changed {
				return out
			}
		}
		_ = doc
	}
	restored, _ := w.masking.Masker.RestoreText(raw)
	return restored
}

func (w *restoreClientReplyWriter) restoreWrappedJSONString(wrapped []byte) (string, bool) {
	// Reuse RelayMasking's OpenAI tool arguments restoration path on a synthetic chat payload.
	rm := &service.RelayMasking{Masker: w.masking.Masker, RelayFormat: types.RelayFormatOpenAI}
	synth, err := sjson.SetBytes([]byte(`{"choices":[{"message":{"function_call":{"arguments":""}}}]}`), "choices.0.message.function_call.arguments", gjson.GetBytes(wrapped, "v").String())
	if err != nil {
		return "", false
	}
	restored, changed := rm.RestoreResponseBody(synth)
	if !changed {
		return "", false
	}
	return gjson.GetBytes(restored, "choices.0.message.function_call.arguments").String(), true
}

func (w *restoreClientReplyWriter) processSSEPayload(eventName string, payload []byte, metaLines []string, lineSep string, sep string) ([]byte, error) {
	switch w.masking.RelayFormat {
	case types.RelayFormatOpenAI:
		return w.processOpenAIChatSSE(payload)
	case types.RelayFormatOpenAIResponses, types.RelayFormatOpenAIResponsesCompaction:
		return w.processResponsesSSE(eventName, payload, metaLines, lineSep, sep)
	case types.RelayFormatClaude:
		return w.processClaudeSSE(eventName, payload, metaLines, lineSep, sep)
	case types.RelayFormatGemini:
		return w.processGeminiSSE(payload)
	default:
		return payload, nil
	}
}

func (w *restoreClientReplyWriter) processOpenAIChatSSE(payload []byte) ([]byte, error) {
	choices := gjson.GetBytes(payload, "choices")
	if !choices.IsArray() {
		return payload, nil
	}
	doc := payload
	for i, choice := range choices.Array() {
		cIdx := choice.Get("index").String()
		if cIdx == "" {
			cIdx = strconv.Itoa(i)
		}
		cPath := "choices." + strconv.Itoa(i)
		finished := choice.Get("finish_reason").Exists() && choice.Get("finish_reason").Type != gjson.Null

		if choice.Get("text").Type == gjson.String {
			out := w.appendTextTail("oai:"+cIdx+":text", choice.Get("text").String(), finished)
			if updated, err := sjson.SetBytes(doc, cPath+".text", out); err == nil {
				doc = updated
			}
		}

		delta := choice.Get("delta")
		if delta.Exists() {
			for _, field := range []string{"content", "reasoning_content", "reasoning", "refusal"} {
				if delta.Get(field).Type == gjson.String {
					out := w.appendTextTail("oai:"+cIdx+":"+field, delta.Get(field).String(), finished)
					if updated, err := sjson.SetBytes(doc, cPath+".delta."+field, out); err == nil {
						doc = updated
					}
				}
			}

			tcs := delta.Get("tool_calls")
			if tcs.IsArray() {
				for j, tc := range tcs.Array() {
					tcIdx := tc.Get("index").String()
					if tcIdx == "" {
						tcIdx = strconv.Itoa(j)
					}
					lane := "oai:" + cIdx + ":tc:" + tcIdx
					fnArgs := tc.Get("function.arguments")
					if fnArgs.Type == gjson.String {
						if err := w.appendToolBuf(lane, fnArgs.String()); err != nil {
							return nil, err
						}
						argOut := ""
						if finished {
							argOut = w.drainToolBuf(lane)
						}
						if updated, err := sjson.SetBytes(doc, cPath+".delta.tool_calls."+strconv.Itoa(j)+".function.arguments", argOut); err == nil {
							doc = updated
						}
					}
				}
			}
		}

		if finished {
			// Flush any tool buffers for this choice that didn't appear in this final chunk.
			prefix := "oai:" + cIdx + ":tc:"
			for lane := range w.toolBuffers {
				if strings.HasPrefix(lane, prefix) {
					if args := w.drainToolBuf(lane); args != "" {
						tcIdxStr := strings.TrimPrefix(lane, prefix)
						tcIdxNum, _ := strconv.Atoi(tcIdxStr)
						item, _ := sjson.SetBytes([]byte(`{"index":0,"function":{"arguments":""}}`), "index", tcIdxNum)
						item, _ = sjson.SetBytes(item, "function.arguments", args)
						if updated, err := sjson.SetRawBytes(doc, cPath+".delta.tool_calls.-1", item); err == nil {
							doc = updated
						}
					}
				}
			}
		}
	}
	return doc, nil
}

func (w *restoreClientReplyWriter) processResponsesSSE(eventName string, payload []byte, metaLines []string, lineSep string, sep string) ([]byte, error) {
	evType := gjson.GetBytes(payload, "type").String()
	if evType == "" {
		evType = eventName
	}
	itemID := gjson.GetBytes(payload, "item_id").String()
	outIdx := gjson.GetBytes(payload, "output_index").String()
	contentIdx := gjson.GetBytes(payload, "content_index").String()

	doc := payload
	switch evType {
	case "response.output_text.delta", "response.reasoning_summary_text.delta", "response.reasoning_text.delta", "response.refusal.delta":
		lane := "resp:" + evType + ":" + itemID + ":" + outIdx + ":" + contentIdx
		if d := gjson.GetBytes(doc, "delta"); d.Type == gjson.String {
			out := w.appendTextTail(lane, d.String(), false)
			if updated, err := sjson.SetBytes(doc, "delta", out); err == nil {
				doc = updated
			}
		}
	case "response.output_text.done", "response.reasoning_summary_text.done", "response.reasoning_text.done", "response.refusal.done":
		deltaType := strings.TrimSuffix(evType, ".done") + ".delta"
		lane := "resp:" + deltaType + ":" + itemID + ":" + outIdx + ":" + contentIdx
		if rem := w.appendTextTail(lane, "", true); rem != "" {
			deltaEv, _ := sjson.SetBytes([]byte(`{"type":"","item_id":"","output_index":0,"content_index":0,"delta":""}`), "type", deltaType)
			deltaEv, _ = sjson.SetBytes(deltaEv, "item_id", itemID)
			deltaEv, _ = sjson.SetBytes(deltaEv, "output_index", gjson.GetBytes(doc, "output_index").Int())
			deltaEv, _ = sjson.SetBytes(deltaEv, "content_index", gjson.GetBytes(doc, "content_index").Int())
			deltaEv, _ = sjson.SetBytes(deltaEv, "delta", rem)
			if err := w.emitSSELines([]string{"event: " + deltaType}, string(deltaEv), lineSep, sep); err != nil {
				return nil, err
			}
		}
		for _, f := range []string{"text", "refusal"} {
			if r := gjson.GetBytes(doc, f); r.Type == gjson.String {
				restored, _ := w.masking.Masker.RestoreText(r.String())
				if updated, err := sjson.SetBytes(doc, f, restored); err == nil {
					doc = updated
				}
			}
		}
	case "response.function_call_arguments.delta", "response.custom_tool_call_input.delta":
		lane := "resp:args:" + evType + ":" + itemID + ":" + outIdx
		if d := gjson.GetBytes(doc, "delta"); d.Type == gjson.String {
			if err := w.appendToolBuf(lane, d.String()); err != nil {
				return nil, err
			}
			// Suppress raw delta while buffering; restored args will be emitted before .done.
			return nil, nil
		}
	case "response.function_call_arguments.done", "response.custom_tool_call_input.done":
		deltaType := strings.TrimSuffix(evType, ".done") + ".delta"
		lane := "resp:args:" + deltaType + ":" + itemID + ":" + outIdx
		if restoredArgs := w.drainToolBuf(lane); restoredArgs != "" {
			deltaEv, _ := sjson.SetBytes([]byte(`{"type":"","item_id":"","output_index":0,"delta":""}`), "type", deltaType)
			deltaEv, _ = sjson.SetBytes(deltaEv, "item_id", itemID)
			deltaEv, _ = sjson.SetBytes(deltaEv, "output_index", gjson.GetBytes(doc, "output_index").Int())
			deltaEv, _ = sjson.SetBytes(deltaEv, "delta", restoredArgs)
			if err := w.emitSSELines([]string{"event: " + deltaType}, string(deltaEv), lineSep, sep); err != nil {
				return nil, err
			}
		}
		for _, f := range []string{"arguments", "input"} {
			if r := gjson.GetBytes(doc, f); r.Type == gjson.String {
				restored := w.restoreJSONOrText(r.String())
				if updated, err := sjson.SetBytes(doc, f, restored); err == nil {
					doc = updated
				}
			}
		}
	case "response.output_item.added", "response.output_item.done":
		if item := gjson.GetBytes(doc, "item"); item.Exists() {
			synth, err := sjson.SetRawBytes([]byte(`{"output":[]}`), "output.0", []byte(item.Raw))
			if err == nil {
				if restored, changed := w.masking.RestoreResponseBody(synth); changed {
					if updated, err := sjson.SetRawBytes(doc, "item", []byte(gjson.GetBytes(restored, "output.0").Raw)); err == nil {
						doc = updated
					}
				}
			}
		}
	case "response.completed", "response.incomplete", "response.failed":
		if resp := gjson.GetBytes(doc, "response"); resp.Exists() {
			if restored, changed := w.masking.RestoreResponseBody([]byte(resp.Raw)); changed {
				if updated, err := sjson.SetRawBytes(doc, "response", restored); err == nil {
					doc = updated
				}
			}
		}
	}
	return doc, nil
}

func (w *restoreClientReplyWriter) processClaudeSSE(eventName string, payload []byte, metaLines []string, lineSep string, sep string) ([]byte, error) {
	evType := gjson.GetBytes(payload, "type").String()
	if evType == "" {
		evType = eventName
	}
	idx := gjson.GetBytes(payload, "index").String()
	doc := payload

	switch evType {
	case "content_block_start":
		if cb := gjson.GetBytes(doc, "content_block"); cb.Exists() {
			synth, err := sjson.SetRawBytes([]byte(`{"content":[]}`), "content.0", []byte(cb.Raw))
			if err == nil {
				if restored, changed := w.masking.RestoreResponseBody(synth); changed {
					if updated, err := sjson.SetRawBytes(doc, "content_block", []byte(gjson.GetBytes(restored, "content.0").Raw)); err == nil {
						doc = updated
					}
				}
			}
		}
	case "content_block_delta":
		dtype := gjson.GetBytes(doc, "delta.type").String()
		switch dtype {
		case "text_delta":
			out := w.appendTextTail("claude:"+idx+":text", gjson.GetBytes(doc, "delta.text").String(), false)
			if updated, err := sjson.SetBytes(doc, "delta.text", out); err == nil {
				doc = updated
			}
		case "thinking_delta":
			out := w.appendTextTail("claude:"+idx+":thinking", gjson.GetBytes(doc, "delta.thinking").String(), false)
			if updated, err := sjson.SetBytes(doc, "delta.thinking", out); err == nil {
				doc = updated
			}
		case "input_json_delta":
			if err := w.appendToolBuf("claude:"+idx+":json", gjson.GetBytes(doc, "delta.partial_json").String()); err != nil {
				return nil, err
			}
			// Suppress partial delta while buffering; emit restored JSON before content_block_stop.
			return nil, nil
		}
	case "content_block_stop":
		idxInt := gjson.GetBytes(doc, "index").Int()
		for _, spec := range []struct {
			lane      string
			deltaType string
			field     string
		}{
			{"claude:" + idx + ":text", "text_delta", "text"},
			{"claude:" + idx + ":thinking", "thinking_delta", "thinking"},
		} {
			if rem := w.appendTextTail(spec.lane, "", true); rem != "" {
				deltaEv, _ := sjson.SetBytes([]byte(`{"type":"content_block_delta","index":0,"delta":{"type":""}}`), "index", idxInt)
				deltaEv, _ = sjson.SetBytes(deltaEv, "delta.type", spec.deltaType)
				deltaEv, _ = sjson.SetBytes(deltaEv, "delta."+spec.field, rem)
				if err := w.emitSSELines([]string{"event: content_block_delta"}, string(deltaEv), lineSep, sep); err != nil {
					return nil, err
				}
			}
		}
		if restoredJSON := w.drainToolBuf("claude:" + idx + ":json"); restoredJSON != "" {
			deltaEv, _ := sjson.SetBytes([]byte(`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":""}}`), "index", idxInt)
			deltaEv, _ = sjson.SetBytes(deltaEv, "delta.partial_json", restoredJSON)
			if err := w.emitSSELines([]string{"event: content_block_delta"}, string(deltaEv), lineSep, sep); err != nil {
				return nil, err
			}
		}
	case "error":
		if restored, changed := w.masking.RestoreErrorBody(doc); changed {
			doc = restored
		}
	}
	return doc, nil
}

func (w *restoreClientReplyWriter) processGeminiSSE(payload []byte) ([]byte, error) {
	candidates := gjson.GetBytes(payload, "candidates")
	if !candidates.IsArray() {
		return payload, nil
	}
	doc := payload
	for i, cand := range candidates.Array() {
		cPath := "candidates." + strconv.Itoa(i)
		finished := cand.Get("finishReason").Exists() && cand.Get("finishReason").Type != gjson.Null
		parts := cand.Get("content.parts")
		if !parts.IsArray() {
			continue
		}
		for j, part := range parts.Array() {
			pPath := cPath + ".content.parts." + strconv.Itoa(j)
			if part.Get("text").Type == gjson.String {
				lane := "gemini:" + strconv.Itoa(i) + ":" + strconv.Itoa(j)
				out := w.appendTextTail(lane, part.Get("text").String(), finished)
				if updated, err := sjson.SetBytes(doc, pPath+".text", out); err == nil {
					doc = updated
				}
			}
		}
		// Also restore any functionCall/functionResponse objects in this chunk.
		if restored, changed := w.masking.RestoreResponseBody(doc); changed {
			doc = restored
		}
	}
	return doc, nil
}

func (w *restoreClientReplyWriter) flushPendingBeforeEnd(lineSep string, sep string) error {
	if w.masking.RelayFormat == types.RelayFormatOpenAI && (len(w.textTails) > 0 || len(w.toolBuffers) > 0) {
		for lane := range w.textTails {
			if strings.HasPrefix(lane, "oai:") {
				parts := strings.SplitN(lane, ":", 3)
				if len(parts) == 3 {
					idx, _ := strconv.Atoi(parts[1])
					rem := w.appendTextTail(lane, "", true)
					if rem != "" {
						ev, _ := sjson.SetBytes([]byte(`{"choices":[{"index":0,"delta":{}}]}`), "choices.0.index", idx)
						if parts[2] == "text" {
							ev, _ = sjson.SetBytes(ev, "choices.0.text", rem)
						} else {
							ev, _ = sjson.SetBytes(ev, "choices.0.delta."+parts[2], rem)
						}
						if err := w.emitSSELines(nil, string(ev), lineSep, sep); err != nil {
							return err
						}
					}
				}
			}
		}
		for lane := range w.toolBuffers {
			if strings.HasPrefix(lane, "oai:") {
				parts := strings.SplitN(lane, ":", 4)
				if len(parts) == 4 && parts[2] == "tc" {
					cIdx, _ := strconv.Atoi(parts[1])
					tcIdx, _ := strconv.Atoi(parts[3])
					if args := w.drainToolBuf(lane); args != "" {
						ev, _ := sjson.SetBytes([]byte(`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":""}}]}}]}`), "choices.0.index", cIdx)
						ev, _ = sjson.SetBytes(ev, "choices.0.delta.tool_calls.0.index", tcIdx)
						ev, _ = sjson.SetBytes(ev, "choices.0.delta.tool_calls.0.function.arguments", args)
						if err := w.emitSSELines(nil, string(ev), lineSep, sep); err != nil {
							return err
						}
					}
				}
			}
		}
	}
	w.textTails = make(map[string]string)
	w.toolBuffers = make(map[string]*strings.Builder)
	w.totalBufLen = 0
	return nil
}

func (w *restoreClientReplyWriter) finish() error {
	if w.isSSE {
		if w.sseBuf.Len() > 0 {
			rem := append([]byte(nil), w.sseBuf.Bytes()...)
			w.sseBuf.Reset()
			_ = w.processSSEEvent(rem, "\n\n")
		}
		_ = w.flushPendingBeforeEnd("\n", "\n\n")
		return w.streamErr
	}

	if w.nonStreamRaw || w.nonStreamBuf.Len() == 0 {
		return nil
	}

	raw := w.nonStreamBuf.Bytes()
	w.nonStreamBuf.Reset()

	var out []byte
	var changed bool
	if w.Status() >= http.StatusBadRequest {
		out, changed = w.masking.RestoreErrorBody(raw)
	} else {
		out, changed = w.masking.RestoreResponseBody(raw)
	}
	if !changed {
		out = raw
	}

	w.Header().Del("Content-Length")
	if w.hasStatus {
		w.ResponseWriter.WriteHeader(w.statusCode)
	}
	_, err := w.ResponseWriter.Write(out)
	return err
}
