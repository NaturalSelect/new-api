package channel

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/pkg/trafficcapture"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestProcessHeaderOverride_ChannelTestSkipsPassthroughRules(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	ctx.Request.Header.Set("X-Trace-Id", "trace-123")

	info := &relaycommon.RelayInfo{
		IsChannelTest: true,
		ChannelMeta: &relaycommon.ChannelMeta{
			HeadersOverride: map[string]any{
				"*": "",
			},
		},
	}

	headers, err := processHeaderOverride(info, ctx)
	require.NoError(t, err)
	require.Empty(t, headers)
}

func TestProcessHeaderOverride_ChannelTestSkipsClientHeaderPlaceholder(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	ctx.Request.Header.Set("X-Trace-Id", "trace-123")

	info := &relaycommon.RelayInfo{
		IsChannelTest: true,
		ChannelMeta: &relaycommon.ChannelMeta{
			HeadersOverride: map[string]any{
				"X-Upstream-Trace": "{client_header:X-Trace-Id}",
			},
		},
	}

	headers, err := processHeaderOverride(info, ctx)
	require.NoError(t, err)
	_, ok := headers["x-upstream-trace"]
	require.False(t, ok)
}

func TestProcessHeaderOverride_NonTestKeepsClientHeaderPlaceholder(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	ctx.Request.Header.Set("X-Trace-Id", "trace-123")

	info := &relaycommon.RelayInfo{
		IsChannelTest: false,
		ChannelMeta: &relaycommon.ChannelMeta{
			HeadersOverride: map[string]any{
				"X-Upstream-Trace": "{client_header:X-Trace-Id}",
			},
		},
	}

	headers, err := processHeaderOverride(info, ctx)
	require.NoError(t, err)
	require.Equal(t, "trace-123", headers["x-upstream-trace"])
}

func TestProcessHeaderOverride_RuntimeOverrideIsFinalHeaderMap(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	info := &relaycommon.RelayInfo{
		IsChannelTest:             false,
		UseRuntimeHeadersOverride: true,
		RuntimeHeadersOverride: map[string]any{
			"x-static":  "runtime-value",
			"x-runtime": "runtime-only",
		},
		ChannelMeta: &relaycommon.ChannelMeta{
			HeadersOverride: map[string]any{
				"X-Static": "legacy-value",
				"X-Legacy": "legacy-only",
			},
		},
	}

	headers, err := processHeaderOverride(info, ctx)
	require.NoError(t, err)
	require.Equal(t, "runtime-value", headers["x-static"])
	require.Equal(t, "runtime-only", headers["x-runtime"])
	_, exists := headers["x-legacy"]
	require.False(t, exists)
}

func TestProcessHeaderOverride_PassthroughSkipsAcceptEncoding(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	ctx.Request.Header.Set("X-Trace-Id", "trace-123")
	ctx.Request.Header.Set("Accept-Encoding", "gzip")

	info := &relaycommon.RelayInfo{
		IsChannelTest: false,
		ChannelMeta: &relaycommon.ChannelMeta{
			HeadersOverride: map[string]any{
				"*": "",
			},
		},
	}

	headers, err := processHeaderOverride(info, ctx)
	require.NoError(t, err)
	require.Equal(t, "trace-123", headers["x-trace-id"])

	_, hasAcceptEncoding := headers["accept-encoding"]
	require.False(t, hasAcceptEncoding)
}

func TestProcessHeaderOverride_PassHeadersTemplateSetsRuntimeHeaders(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	ctx.Request.Header.Set("Originator", "Codex CLI")
	ctx.Request.Header.Set("Session_id", "sess-123")

	info := &relaycommon.RelayInfo{
		IsChannelTest: false,
		RequestHeaders: map[string]string{
			"Originator": "Codex CLI",
			"Session_id": "sess-123",
		},
		ChannelMeta: &relaycommon.ChannelMeta{
			ParamOverride: map[string]any{
				"operations": []any{
					map[string]any{
						"mode":  "pass_headers",
						"value": []any{"Originator", "Session_id", "X-Codex-Beta-Features"},
					},
				},
			},
			HeadersOverride: map[string]any{
				"X-Static": "legacy-value",
			},
		},
	}

	_, err := relaycommon.ApplyParamOverrideWithRelayInfo([]byte(`{"model":"gpt-4.1"}`), info)
	require.NoError(t, err)
	require.True(t, info.UseRuntimeHeadersOverride)
	require.Equal(t, "Codex CLI", info.RuntimeHeadersOverride["originator"])
	require.Equal(t, "sess-123", info.RuntimeHeadersOverride["session_id"])
	_, exists := info.RuntimeHeadersOverride["x-codex-beta-features"]
	require.False(t, exists)
	require.Equal(t, "legacy-value", info.RuntimeHeadersOverride["x-static"])

	headers, err := processHeaderOverride(info, ctx)
	require.NoError(t, err)
	require.Equal(t, "Codex CLI", headers["originator"])
	require.Equal(t, "sess-123", headers["session_id"])
	_, exists = headers["x-codex-beta-features"]
	require.False(t, exists)

	upstreamReq := httptest.NewRequest(http.MethodPost, "https://example.com/v1/responses", nil)
	applyHeaderOverrideToRequest(upstreamReq, headers)
	require.Equal(t, "Codex CLI", upstreamReq.Header.Get("Originator"))
	require.Equal(t, "sess-123", upstreamReq.Header.Get("Session_id"))
	require.Empty(t, upstreamReq.Header.Get("X-Codex-Beta-Features"))
}

// ============================================================================
// applyDisguiseHeaderProtection tests
// ============================================================================

func ptrMode(v int) *int { return &v }

func makeInfoWithMode(mode *int, codex bool) *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelOtherSettings: dto.ChannelOtherSettings{
				ClaudeCodeDisguiseMode: mode,
				CodexDisguise:          codex,
			},
		},
	}
}

// TestApplyDisguiseHeaderProtection_ClaudeUAProtected — after an override sets
// a client UA, the protection re-asserts the disguise UA.
func TestApplyDisguiseHeaderProtection_ClaudeUAProtected(t *testing.T) {
	gin.SetMode(gin.TestMode)
	hdr := http.Header{}
	hdr.Set("User-Agent", "client-original")

	info := makeInfoWithMode(ptrMode(dto.ClaudeDisguiseFull), false)
	applyDisguiseHeaderProtection(hdr, info)

	require.Equal(t, dto.ClaudeCodeDisguiseUserAgent, hdr.Get("User-Agent"),
		"disguise UA must win over client UA when UA dimension is enabled")
	require.Equal(t, dto.ClaudeCodeDisguiseXApp, hdr.Get("X-App"),
		"X-App must be re-asserted when Header dimension is enabled")
}

// TestApplyDisguiseHeaderProtection_UADimOff_OverrideWins — when UA dimension
// is off, pass-through client UA is preserved.
func TestApplyDisguiseHeaderProtection_UADimOff_OverrideWins(t *testing.T) {
	hdr := http.Header{}
	hdr.Set("User-Agent", "client-ua")

	// Header+SystemPrompt, but NOT UA
	info := makeInfoWithMode(ptrMode(dto.ClaudeDisguiseHeader|dto.ClaudeDisguiseSystemPrompt), false)
	applyDisguiseHeaderProtection(hdr, info)

	require.Equal(t, "client-ua", hdr.Get("User-Agent"),
		"client UA must be preserved when UA dimension is off")
}

// TestApplyDisguiseHeaderProtection_ExplicitZeroMode — mode=ptr(0) means user
// disabled all disguise; the legacy bool being true must NOT trigger protection.
func TestApplyDisguiseHeaderProtection_ExplicitZeroMode(t *testing.T) {
	hdr := http.Header{}
	hdr.Set("User-Agent", "client-ua")

	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelOtherSettings: dto.ChannelOtherSettings{
				ClaudeCodeDisguise:     true, // legacy true
				ClaudeCodeDisguiseMode: ptrMode(0),
			},
		},
	}
	applyDisguiseHeaderProtection(hdr, info)

	require.Equal(t, "client-ua", hdr.Get("User-Agent"),
		"protection must be a no-op when mode=ptr(0) explicitly disables disguise")
}

// TestApplyDisguiseHeaderProtection_CodexDisguise — Codex UA is re-asserted.
func TestApplyDisguiseHeaderProtection_CodexDisguise(t *testing.T) {
	hdr := http.Header{}
	hdr.Set("User-Agent", "client-ua")

	info := makeInfoWithMode(nil, true /* codex */)
	applyDisguiseHeaderProtection(hdr, info)

	require.Equal(t, dto.CodexDisguiseUserAgent, hdr.Get("User-Agent"),
		"Codex disguise UA must be re-asserted")
}

// TestApplyDisguiseHeaderProtection_NilInfo — nil info is a no-op.
func TestApplyDisguiseHeaderProtection_NilInfo(t *testing.T) {
	hdr := http.Header{}
	hdr.Set("User-Agent", "keep-me")
	applyDisguiseHeaderProtection(hdr, nil)
	require.Equal(t, "keep-me", hdr.Get("User-Agent"))
}

// TestApplyDisguiseHeaderProtection_NilHeader — nil header is a no-op (no panic).
func TestApplyDisguiseHeaderProtection_NilHeader(t *testing.T) {
	info := makeInfoWithMode(ptrMode(dto.ClaudeDisguiseFull), false)
	require.NotPanics(t, func() {
		applyDisguiseHeaderProtection(nil, info)
	})
}

type lockedRecorder struct {
	*httptest.ResponseRecorder
	mu sync.Mutex
}

func (l *lockedRecorder) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.ResponseRecorder.Write(p)
}

func (l *lockedRecorder) bodyString() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.Body.String()
}

// doRequestAgainstSlowUpstream runs doRequest against an upstream that answers after upstreamDelay.
func doRequestAgainstSlowUpstream(t *testing.T, upstreamDelay time.Duration, pingBeforeResponse bool) (*lockedRecorder, *gin.Context) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	service.InitHttpClient()

	settings := operation_setting.GetGeneralSetting()
	oldEnabled, oldSeconds, oldBefore := settings.PingIntervalEnabled, settings.PingIntervalSeconds, settings.PingBeforeUpstreamResponseEnabled
	settings.PingIntervalEnabled, settings.PingIntervalSeconds, settings.PingBeforeUpstreamResponseEnabled = true, 1, pingBeforeResponse
	t.Cleanup(func() {
		settings.PingIntervalEnabled, settings.PingIntervalSeconds, settings.PingBeforeUpstreamResponseEnabled = oldEnabled, oldSeconds, oldBefore
	})

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(upstreamDelay)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	t.Cleanup(upstream.Close)

	recorder := &lockedRecorder{ResponseRecorder: httptest.NewRecorder()}
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader("{}"))

	req, err := http.NewRequest(http.MethodPost, upstream.URL, strings.NewReader("{}"))
	require.NoError(t, err)
	info := &relaycommon.RelayInfo{IsStream: true, ChannelMeta: &relaycommon.ChannelMeta{}}

	resp, err := doRequest(c, req, info)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	return recorder, c
}

func TestDoRequest_DefaultSendsNothingBeforeUpstreamResponds(t *testing.T) {
	recorder, c := doRequestAgainstSlowUpstream(t, 2500*time.Millisecond, false)

	require.False(t, c.Writer.Written(), "no byte may reach the client before the upstream status is known")
	require.NotContains(t, recorder.bodyString(), ": PING")
	require.NotContains(t, c.Writer.Header().Get("Content-Type"), "text/event-stream")
}

func TestDoRequest_PingBeforeUpstreamResponseWhenEnabled(t *testing.T) {
	recorder, c := doRequestAgainstSlowUpstream(t, 2500*time.Millisecond, true)

	require.GreaterOrEqual(t, strings.Count(recorder.bodyString(), ": PING"), 2)
	require.Contains(t, c.Writer.Header().Get("Content-Type"), "text/event-stream")

	sizeAfterReturn := len(recorder.bodyString())
	time.Sleep(1500 * time.Millisecond)
	require.Equal(t, sizeAfterReturn, len(recorder.bodyString()), "keep-alive must have stopped once doRequest returned")
}

func TestDoRequest_CapturesUpstreamAttemptWithMaskedCredentials(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service.InitHttpClient()

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	t.Cleanup(upstream.Close)

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader("{}"))
	session := trafficcapture.NewSession(1024, true)
	common.SetContextKey(c, constant.ContextKeyTrafficCapture, session)

	req, err := http.NewRequest(http.MethodPost, upstream.URL+"?key=AIzaSyABCDEFGHIJKLMNWXYZ", strings.NewReader("{}"))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer sk-abcdefghijklmnop")
	info := &relaycommon.RelayInfo{RetryIndex: 1, ChannelMeta: &relaycommon.ChannelMeta{ChannelId: 9, ChannelType: 4}}

	resp, err := doRequest(c, req, info)
	require.NoError(t, err)
	got, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, "data: [DONE]\n\n", string(got), "capturing must not change what the handler reads")

	rec := session.BuildRecord(trafficcapture.RecordMeta{}, trafficcapture.ClientInput{})
	require.Len(t, rec.Upstream, 1)
	attempt := rec.Upstream[0]
	require.Equal(t, 1, attempt.RetryIndex)
	require.Equal(t, 9, attempt.ChannelId)
	require.Equal(t, 4, attempt.ChannelType)
	require.Equal(t, http.StatusOK, attempt.Status)
	require.Equal(t, []string{"***mnop"}, attempt.RequestHeaders["Authorization"])
	require.Contains(t, attempt.Url, "key=***WXYZ")
	require.Equal(t, "{}", attempt.RequestBody.Data)
	require.Equal(t, "data: [DONE]\n\n", attempt.ResponseBody.Data)
}

func TestDoRequest_RecordsOneAttemptPerRetry(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service.InitHttpClient()

	calls := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte("upstream down"))
			return
		}
		_, _ = w.Write([]byte("ok"))
	}))
	t.Cleanup(upstream.Close)

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader("{}"))
	session := trafficcapture.NewSession(1024, true)
	common.SetContextKey(c, constant.ContextKeyTrafficCapture, session)

	for retry := 0; retry < 2; retry++ {
		req, err := http.NewRequest(http.MethodPost, upstream.URL, strings.NewReader("{}"))
		require.NoError(t, err)
		info := &relaycommon.RelayInfo{RetryIndex: retry, ChannelMeta: &relaycommon.ChannelMeta{ChannelId: 10 + retry}}
		resp, err := doRequest(c, req, info)
		require.NoError(t, err)
		_, _ = io.Copy(io.Discard, resp.Body)
		require.NoError(t, resp.Body.Close())
	}

	rec := session.BuildRecord(trafficcapture.RecordMeta{}, trafficcapture.ClientInput{})
	require.Len(t, rec.Upstream, 2)
	require.Equal(t, http.StatusBadGateway, rec.Upstream[0].Status)
	require.Equal(t, "upstream down", rec.Upstream[0].ResponseBody.Data)
	require.Equal(t, http.StatusOK, rec.Upstream[1].Status)
	require.Equal(t, 11, rec.Upstream[1].ChannelId)
}

func TestDoRequest_WithoutSessionLeavesRequestAndResponseBodiesUntouched(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service.InitHttpClient()

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("plain"))
	}))
	t.Cleanup(upstream.Close)

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader("{}"))
	req, err := http.NewRequest(http.MethodPost, upstream.URL, strings.NewReader("{}"))
	require.NoError(t, err)
	originalBody := req.Body

	resp, err := doRequest(c, req, &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{}})
	require.NoError(t, err)
	t.Cleanup(func() { _ = resp.Body.Close() })

	require.True(t, originalBody == req.Body, "request body must not be wrapped when no capture session exists")
	got, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Equal(t, "plain", string(got))
}

func TestDoWssRequest_CapturesDialSuccessAndFailure(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("successful dial captures masked url, headers and 101 status", func(t *testing.T) {
		upstream := newFakeResponsesSocketUpstream(t)
		wsURL := "ws" + strings.TrimPrefix(upstream.url(), "http") + "/v1/realtime?key=AIzaSyABCDEFGHIJKLMNWXYZ"
		adaptor := &fakeResponsesSocketAdaptor{url: wsURL}

		c, info := newResponsesSocketTestContext(t)
		info.RetryIndex = 1
		info.ChannelType = 3
		session := trafficcapture.NewSession(1024, true)
		common.SetContextKey(c, constant.ContextKeyTrafficCapture, session)

		conn, err := DoWssRequest(adaptor, c, info, nil)
		require.NoError(t, err)
		require.NoError(t, conn.Close())

		rec := session.BuildRecord(trafficcapture.RecordMeta{}, trafficcapture.ClientInput{})
		require.Len(t, rec.Upstream, 1)
		att := rec.Upstream[0]
		require.Equal(t, trafficcapture.MethodWebSocket, att.Method)
		require.Contains(t, att.Url, "key=***WXYZ")
		require.NotContains(t, att.Url, "AIzaSy")
		require.Equal(t, http.StatusSwitchingProtocols, att.Status)
		require.Equal(t, []string{"***-key"}, att.RequestHeaders["Authorization"])
		require.Equal(t, []string{"websocket"}, att.ResponseHeaders["Upgrade"])
		require.Empty(t, att.Error)
	})

	t.Run("rejected handshake captures status, body and error", func(t *testing.T) {
		rejecting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"forbidden"}`))
		}))
		defer rejecting.Close()

		wsURL := "ws" + strings.TrimPrefix(rejecting.URL, "http") + "/v1/realtime"
		adaptor := &fakeResponsesSocketAdaptor{url: wsURL}

		c, info := newResponsesSocketTestContext(t)
		session := trafficcapture.NewSession(1024, true)
		common.SetContextKey(c, constant.ContextKeyTrafficCapture, session)

		conn, err := DoWssRequest(adaptor, c, info, nil)
		require.Error(t, err)
		require.Nil(t, conn)

		rec := session.BuildRecord(trafficcapture.RecordMeta{}, trafficcapture.ClientInput{})
		require.Len(t, rec.Upstream, 1)
		att := rec.Upstream[0]
		require.Equal(t, trafficcapture.MethodWebSocket, att.Method)
		require.Equal(t, http.StatusForbidden, att.Status)
		require.Equal(t, `{"error":"forbidden"}`, att.ResponseBody.Data)
		require.NotEmpty(t, att.Error)
	})
}
