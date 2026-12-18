package service

import (
	"crypto/rand"
	"encoding/json"
	"testing"

	"github.com/QuantumNous/new-api/pkg/trafficcapture"
	"github.com/QuantumNous/new-api/types"
	"github.com/stretchr/testify/require"
)

func initTestMaskingRoot(t *testing.T) {
	t.Helper()
	root := make([]byte, 32)
	_, err := rand.Read(root)
	require.NoError(t, err)
	SetDataMaskingRootForTest(root)
	t.Cleanup(func() { SetDataMaskingRootForTest(nil) })
}

func TestMaskDeepSeekToolCaptureFailsClosed(t *testing.T) {
	initTestMaskingRoot(t)
	for _, tc := range []struct {
		name    string
		tokenID int
		body    trafficcapture.CapturedBody
	}{
		{"no token", 0, trafficcapture.CapturedBody{Encoding: trafficcapture.EncodingText, Data: `{"query":"private"}`}},
		{"truncated", 7, trafficcapture.CapturedBody{Encoding: trafficcapture.EncodingText, Data: `{"query":"private"}`, Truncated: true}},
		{"non-JSON", 7, trafficcapture.CapturedBody{Encoding: trafficcapture.EncodingText, Data: "private"}},
		{"binary", 7, trafficcapture.CapturedBody{Encoding: trafficcapture.EncodingBase64, Data: "cHJpdmF0ZQ=="}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			exchange := trafficcapture.Exchange{RequestBody: tc.body, ResponseBody: tc.body}
			record := trafficcapture.Record{
				TokenId:  tc.tokenID,
				Client:   exchange,
				Upstream: []trafficcapture.UpstreamAttempt{{Exchange: exchange, Error: "private"}},
			}
			MaskDeepSeekToolCapture(&record, 1024)
			require.Empty(t, record.Client.RequestBody.Data)
			require.Empty(t, record.Client.ResponseBody.Data)
			require.Empty(t, record.Upstream[0].RequestBody.Data)
			require.Empty(t, record.Upstream[0].ResponseBody.Data)
			require.Empty(t, record.Upstream[0].Error)
		})
	}
}

func TestRelayMasking_AllProtocolsRoundTrip(t *testing.T) {
	initTestMaskingRoot(t)

	cases := []struct {
		name      string
		format    types.RelayFormat
		reqJSON   string
		respJSON  string
		sensitive []string
		preserved []string
	}{
		{
			name:   "openai_chat",
			format: types.RelayFormatOpenAI,
			reqJSON: `{
				"model": "gpt-4o",
				"temperature": 0,
				"tools": [{"type": "function", "function": {"name": "lookup_user", "parameters": {"type": "object"}}}],
				"messages": [
					{"role": "user", "content": [{"type": "text", "text": "phone 13800138000"}, {"type": "image_url", "image_url": {"url": "https://10.0.0.1/a.png"}}]},
					{"role": "assistant", "tool_calls": [{"id": "call_1", "type": "function", "function": {"name": "lookup_user", "arguments": "{\"phone\":\"13800138000\",\"zero\":0}"}}]}
				],
				"prefix": "ip 10.1.2.3"
			}`,
			respJSON:  `{"id":"chatcmpl-1","choices":[{"index":0,"message":{"role":"assistant","content":"found 13800138000 at 10.1.2.3","tool_calls":[{"id":"call_1","type":"function","function":{"name":"lookup_user","arguments":"{\"phone\":\"13800138000\"}"}}]}}]}`,
			sensitive: []string{"13800138000", "10.1.2.3"},
			preserved: []string{`"temperature": 0`, `"lookup_user"`, `https://10.0.0.1/a.png`, `\"zero\":0`},
		},
		{
			name:   "openai_responses",
			format: types.RelayFormatOpenAIResponses,
			reqJSON: `{
				"model": "gpt-5",
				"instructions": "help 13800138000",
				"input": [
					{"type": "message", "role": "user", "content": [{"type": "input_text", "text": "ip 10.2.3.4"}]},
					{"type": "function_call", "call_id": "fc_1", "name": "send_sms", "arguments": "{\"mobile\":\"13800138000\"}"},
					{"type": "function_call_output", "call_id": "fc_1", "output": "{\"ok\":true,\"ip\":\"10.2.3.4\"}"},
					{"type": "reasoning", "encrypted_content": "opaque_secret_blob", "summary": [{"type": "summary_text", "text": "check 13800138000"}]}
				]
			}`,
			respJSON:  `{"id":"resp_1","object":"response","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"sent to 13800138000 from 10.2.3.4"}]},{"type":"reasoning","encrypted_content":"opaque_secret_blob","summary":[{"type":"summary_text","text":"13800138000"}]}]}`,
			sensitive: []string{"13800138000", "10.2.3.4"},
			preserved: []string{`"send_sms"`, `"encrypted_content": "opaque_secret_blob"`, `"fc_1"`},
		},
		{
			name:   "claude_messages",
			format: types.RelayFormatClaude,
			reqJSON: `{
				"model": "claude-sonnet-4-5",
				"system": [{"type": "text", "text": "sys 13800138000"}],
				"messages": [
					{"role": "user", "content": [{"type": "text", "text": "key sk-abcdefghijklmnopqrstuvwxyz1234"}]},
					{"role": "assistant", "content": [{"type": "thinking", "thinking": "phone 13800138000", "signature": "sig_opaque_blob"}, {"type": "tool_use", "id": "tu_1", "name": "dial", "input": {"phone": "13800138000"}}]},
					{"role": "user", "content": [{"type": "tool_result", "tool_use_id": "tu_1", "content": "called 13800138000"}]}
				]
			}`,
			respJSON:  `{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"thinking","thinking":"phone 13800138000","signature":"sig_opaque_blob"},{"type":"text","text":"done 13800138000 with sk-abcdefghijklmnopqrstuvwxyz1234"}]}`,
			sensitive: []string{"13800138000", "sk-abcdefghijklmnopqrstuvwxyz1234"},
			preserved: []string{`"signature": "sig_opaque_blob"`, `"dial"`, `"tu_1"`},
		},
		{
			name:   "gemini_native",
			format: types.RelayFormatGemini,
			reqJSON: `{
				"systemInstruction": {"parts": [{"text": "sys 13800138000"}]},
				"contents": [
					{"role": "user", "parts": [{"text": "ip 10.9.8.7", "thoughtSignature": "ts_opaque_blob"}]},
					{"role": "model", "parts": [{"functionCall": {"name": "get_ip", "args": {"ip": "10.9.8.7"}}}]},
					{"role": "user", "parts": [{"functionResponse": {"name": "get_ip", "response": {"result": "13800138000"}}}]}
				]
			}`,
			respJSON:  `{"candidates":[{"content":{"role":"model","parts":[{"text":"13800138000 and 10.9.8.7","thoughtSignature":"ts_opaque_blob"}]}}]}`,
			sensitive: []string{"13800138000", "10.9.8.7"},
			preserved: []string{`"thoughtSignature": "ts_opaque_blob"`, `"get_ip"`},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rm, err := NewRelayMasking(12, tc.format)
			require.NoError(t, err)

			maskedReq, changed, err := rm.MaskRequestBody([]byte(tc.reqJSON))
			require.NoError(t, err)
			require.True(t, changed)
			require.True(t, json.Valid(maskedReq))

			for _, s := range tc.sensitive {
				require.NotContains(t, string(maskedReq), s)
			}
			for _, p := range tc.preserved {
				require.Contains(t, string(maskedReq), p)
			}

			// Mask the response plaintext as if upstream echoed tokens, then restore.
			maskedRespText, _, err := rm.Masker.MaskText(tc.respJSON)
			require.NoError(t, err)
			restoredResp, rChanged := rm.RestoreResponseBody([]byte(maskedRespText))
			require.True(t, rChanged)
			require.JSONEq(t, tc.respJSON, string(restoredResp))
		})
	}
}

func TestRelayMasking_UnchangedBytesPreserved(t *testing.T) {
	initTestMaskingRoot(t)
	rm, err := NewRelayMasking(5, types.RelayFormatOpenAI)
	require.NoError(t, err)

	raw := []byte(`{"model": "gpt-4o",  "messages": [{"role": "user", "content": "hello world"}]}`)
	out, changed, err := rm.MaskRequestBody(raw)
	require.NoError(t, err)
	require.False(t, changed)
	require.Equal(t, raw, out)
}
