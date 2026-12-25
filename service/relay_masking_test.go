package service

import (
	"crypto/rand"
	"encoding/json"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/pkg/datamasking"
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

func TestMaskDeepSeekToolCaptureCredentials(t *testing.T) {
	initTestMaskingRoot(t)
	record := trafficcapture.Record{TokenId: 7}
	record.Client.ResponseBody = trafficcapture.CapturedBody{
		Encoding: trafficcapture.EncodingText,
		Data:     `  {"items":[{"accessKey":"opaque","name":"keep_me"}]}  `,
	}
	MaskDeepSeekToolCapture(&record, 1024)
	body := record.Client.ResponseBody.Data
	require.NotContains(t, body, "opaque")
	require.Contains(t, body, "[~1P")
	require.Contains(t, body, "keep_me")
	require.True(t, json.Valid([]byte(body)))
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

			// NOTE: Only request placeholders are echoed. Protocol signatures originate upstream.
			maskedRespText := tc.respJSON
			for _, s := range tc.sensitive {
				require.NotContains(t, string(maskedReq), s)
				placeholder, ok, err := rm.Masker.MaskText(s)
				require.NoError(t, err)
				require.True(t, ok)
				require.Contains(t, string(maskedReq), placeholder)
				maskedRespText = strings.ReplaceAll(maskedRespText, s, placeholder)
			}
			for _, p := range tc.preserved {
				require.Contains(t, string(maskedReq), p)
			}
			restoredResp, rChanged := rm.RestoreResponseBody([]byte(maskedRespText))
			require.True(t, rChanged)
			require.JSONEq(t, tc.respJSON, string(restoredResp))
		})
	}
}

func TestRelayMasking_ToolCredentials(t *testing.T) {
	initTestMaskingRoot(t)
	for _, tc := range []struct {
		name   string
		format types.RelayFormat
		body   string
	}{
		{"chat result", types.RelayFormatOpenAI, `{"messages":[{"role":"tool","tool_call_id":"call_1","content":"{\"access-key\":\"opaque value\",\"requestId\":\"keep_me\"}"}]}`},
		{"nested credential suffix", types.RelayFormatOpenAI, `{"messages":[{"role":"tool","tool_call_id":"call_1","content":"{\"app.secret_key\":{\"items\":[\"opaque one\",{\"value\":\"opaque two\"}]},\"requestId\":\"keep_me\"}"}]}`},
		{"chat JSON text", types.RelayFormatOpenAI, `{"messages":[{"role":"user","content":"{\"myAccess_token\":\"opaque one\",\"db.password\":[{\"value\":\"opaque two\"}],\"requestId\":\"keep_me\"}"}]}`},
		{"chat arguments", types.RelayFormatOpenAI, `{"messages":[{"role":"assistant","tool_calls":[{"function":{"arguments":"{\"accessKeyId\":\"opaque value\",\"requestId\":\"keep_me\"}"}}]}]}`},
		{"responses string", types.RelayFormatOpenAIResponses, `{"input":[{"type":"function_call_output","output":"{\"rows\":[{\"ACCESS_KEY\":\"opaque value\",\"requestId\":\"keep_me\"}]}"}]}`},
		{"responses text part", types.RelayFormatOpenAIResponses, `{"input":[{"type":"function_call_output","output":[{"type":"input_text","text":"{\"access_key\":[\"opaque\"],\"requestId\":\"keep_me\"}"}]}]}`},
		{"responses object", types.RelayFormatOpenAIResponses, `{"input":[{"type":"custom_tool_call_output","output":{"secret-key":"opaque value","requestId":"keep_me"}}]}`},
		{"claude input", types.RelayFormatClaude, `{"messages":[{"role":"assistant","content":[{"type":"tool_use","input":{"accessKeySecret":"opaque value","requestId":"keep_me"}}]}]}`},
		{"claude result", types.RelayFormatClaude, `{"messages":[{"role":"user","content":[{"type":"tool_result","content":[{"type":"text","text":"--access-key 'opaque value' --name keep_me"}]}]}]}`},
		{"gemini result", types.RelayFormatGemini, `{"contents":[{"parts":[{"functionResponse":{"name":"lookup","response":{"rows":[{"secret_key":["opaque value","opaque"],"requestId":"keep_me"}]}}}]}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rm, err := NewRelayMasking(12, tc.format)
			require.NoError(t, err)
			out, changed, err := rm.MaskRequestBody([]byte(tc.body))
			require.NoError(t, err)
			require.True(t, changed)
			require.True(t, json.Valid(out))
			require.NotContains(t, string(out), "opaque")
			require.Contains(t, string(out), "keep_me")
			restored, ok := rm.Masker.RestoreText(string(out))
			require.True(t, ok)
			require.JSONEq(t, tc.body, restored)
		})
	}
}

func TestRelayMasking_BetterleaksToolResult(t *testing.T) {
	initTestMaskingRoot(t)
	rm, err := NewRelayMasking(12, types.RelayFormatGemini)
	require.NoError(t, err)
	const key = "rk_test_" + "t7Rf3Km5Pw9Qs4Vz6Jx2"
	const generic = "Fh9Rm2kNpW3Zx8tQvB7sYg6jLd4Cw5aU"
	const body = `{"contents":[{"parts":[{"functionResponse":{"name":"lookup","response":{
		"rows":[{"text":"返回 ` + key + `"}],"genericToken":"` + generic + `","sk":"123","requestId":"keep_me"
	}},"thoughtSignature":"original"}]}]}`
	out, changed, err := rm.MaskRequestBody([]byte(body))
	require.NoError(t, err)
	require.True(t, changed)
	require.NotContains(t, string(out), key)
	require.NotContains(t, string(out), generic)
	require.NotContains(t, string(out), `"sk":"123"`)
	require.Contains(t, string(out), `"thoughtSignature":"original"`)
	require.Contains(t, string(out), `"requestId":"keep_me"`)
	require.Equal(t, 3, strings.Count(string(out), "[~1P"))
	restored, ok := rm.Masker.RestoreText(string(out))
	require.True(t, ok)
	require.JSONEq(t, body, restored)
}

func TestRelayMasking_CredentialAndProtocolSignatures(t *testing.T) {
	initTestMaskingRoot(t)
	rm, err := NewRelayMasking(12, types.RelayFormatClaude)
	require.NoError(t, err)
	const body = `{"messages":[{"role":"assistant","content":[
		{"type":"thinking","thinking":"ok","signature":"protocol_value"},
		{"type":"tool_use","name":"lookup","input":{"headers":{"Authorization":"Basic dTpw","Cookie":["one=alpha","two=beta"]},"signature":"temp_value","kubeconfig":{"users":[{"user":{"token":"cluster_value"}}]},"token":"keep_me"}}
	]}]}`
	out, changed, err := rm.MaskRequestBody([]byte(body))
	require.NoError(t, err)
	require.True(t, changed)
	require.True(t, json.Valid(out))
	require.Contains(t, string(out), `"signature":"protocol_value"`)
	require.Contains(t, string(out), `"token":"keep_me"`)
	for _, value := range []string{"dTpw", "one=alpha", "two=beta", "temp_value", "cluster_value"} {
		require.NotContains(t, string(out), value)
	}
	restored, ok := rm.Masker.RestoreText(string(out))
	require.True(t, ok)
	require.JSONEq(t, body, restored)
}

func TestRelayMasking_StructuredCredentialRoundTrip(t *testing.T) {
	initTestMaskingRoot(t)
	rm, err := NewRelayMasking(12, types.RelayFormatGemini)
	require.NoError(t, err)
	const args = `{"accessKey":"a\"b","secret_key":"x","password":"phrase with spaces","requestId":9007199254740993,"apiKey":null,"secret":false,"access_token":""}`
	masked, changed, err := rm.transformJSONValueBytes([]byte(args), true)
	require.NoError(t, err)
	require.True(t, changed)
	require.Contains(t, string(masked), "9007199254740993")
	require.Equal(t, 3, strings.Count(string(masked), "[~1P"))
	response := `{"candidates":[{"content":{"parts":[{"functionCall":{"args":` + string(masked) + `}}]}}]}`
	restored, ok := rm.RestoreResponseBody([]byte(response))
	require.True(t, ok)
	require.JSONEq(t, `{"candidates":[{"content":{"parts":[{"functionCall":{"args":`+args+`}}]}}]}`, string(restored))
}

func TestRelayMasking_RejectsDeepToolOutput(t *testing.T) {
	initTestMaskingRoot(t)
	rm, err := NewRelayMasking(12, types.RelayFormatGemini)
	require.NoError(t, err)
	deep := strings.Repeat("[", datamasking.MaxJSONDepth) + `{"accessKey":"opaque"}` + strings.Repeat("]", datamasking.MaxJSONDepth)
	out, _, err := rm.transformJSONValueBytes([]byte(deep), true)
	require.ErrorContains(t, err, "nesting depth")
	require.Empty(t, out)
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
