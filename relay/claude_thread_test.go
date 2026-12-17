package relay

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const (
	threadHelperCreateBody   = `{"model":"claude","max_tokens":10,"system":"be brief","messages":[{"role":"user","content":"hello"}],"thread":{"type":"create"}}`
	threadHelperContinueBody = `{"model":"claude","max_tokens":10,"messages":[{"role":"user","content":"again"}],"thread":{"type":"continue","previous_message_id":"msg_h1"}}`
)

type threadUpstreamRequest struct {
	beta string
	body string
}

type threadUpstream struct {
	mu       sync.Mutex
	statuses []int
	replies  []string
	requests []threadUpstreamRequest
}

func (u *threadUpstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	u.mu.Lock()
	defer u.mu.Unlock()
	i := len(u.requests)
	status := u.statuses[min(i, len(u.statuses)-1)]
	u.requests = append(u.requests, threadUpstreamRequest{beta: r.Header.Get("anthropic-beta"), body: string(body)})
	reply := `{"type":"error","error":{"type":"invalid_request_error","message":"refused"}}`
	if i < len(u.replies) {
		reply = u.replies[i]
	}
	if strings.HasPrefix(reply, "event:") {
		w.Header().Set("Content-Type", "text/event-stream")
	} else {
		w.Header().Set("Content-Type", "application/json")
	}
	w.WriteHeader(status)
	_, _ = io.WriteString(w, reply)
}

func startThreadUpstream(t *testing.T, statuses ...int) (*threadUpstream, string) {
	t.Helper()
	return startThreadUpstreamWithReplies(t, nil, statuses...)
}

func startThreadUpstreamWithReplies(t *testing.T, replies []string, statuses ...int) (*threadUpstream, string) {
	t.Helper()
	upstream := &threadUpstream{statuses: statuses, replies: replies}
	server := httptest.NewServer(upstream)
	t.Cleanup(server.Close)
	return upstream, server.URL
}

func threadChannelInfo(channelID int, key string, enabled bool) *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{
		ChannelId:      channelID,
		ApiKey:         key,
		ApiType:        constant.APITypeAnthropic,
		ChannelSetting: dto.ChannelSettings{MessageThreadsEnabled: enabled},
	}}
}

// completeThreadOnChannel answers a new thread as if channel had served it, so it becomes the holder of message msg_h1.
func completeThreadOnChannel(t *testing.T, userID int, channel *relaycommon.RelayInfo) {
	t.Helper()
	_, turn := newMessageThreadContext(t, userID, threadHelperCreateBody)
	require.Nil(t, turn.BeginAttempt(channel))
	turn.Observe([]byte(`{"type":"message","id":"msg_h1","role":"assistant","content":[{"type":"text","text":"hi"}]}`))
	turn.Commit()
}

// runClaudeHelper sends a thread request through ClaudeHelper to the Anthropic channel 12 served by upstreamURL.
func runClaudeHelper(t *testing.T, userID int, upstreamURL string, channelSwitchOn bool, body string) *types.NewAPIError {
	t.Helper()
	return runClaudeHelperWithSettings(t, userID, upstreamURL, dto.ChannelSettings{MessageThreadsEnabled: channelSwitchOn}, dto.ChannelOtherSettings{}, body)
}

func runClaudeHelperWithSettings(t *testing.T, userID int, upstreamURL string, setting dto.ChannelSettings, other dto.ChannelOtherSettings, body string) *types.NewAPIError {
	t.Helper()
	return runClaudeHelperOn(t, newThreadRequestContext(userID, body), upstreamURL, setting, other)
}

func runClaudeHelperOn(t *testing.T, c *gin.Context, upstreamURL string, setting dto.ChannelSettings, other dto.ChannelOtherSettings) *types.NewAPIError {
	t.Helper()
	_, apiErr := runClaudeHelperForInfo(t, c, upstreamURL, setting, other)
	return apiErr
}

func runClaudeHelperForInfo(t *testing.T, c *gin.Context, upstreamURL string, setting dto.ChannelSettings, other dto.ChannelOtherSettings) (*relaycommon.RelayInfo, *types.NewAPIError) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	service.InitHttpClient()
	turn, apiErr := service.BeginMessageThreadTurn(c)
	require.Nil(t, apiErr)
	common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeAnthropic)
	common.SetContextKey(c, constant.ContextKeyChannelId, 12)
	common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, upstreamURL)
	common.SetContextKey(c, constant.ContextKeyChannelKey, "sk-a")
	common.SetContextKey(c, constant.ContextKeyOriginalModel, "claude")
	common.SetContextKey(c, constant.ContextKeyChannelSetting, setting)
	common.SetContextKey(c, constant.ContextKeyChannelOtherSetting, other)

	request, err := helper.GetAndValidateRequest(c, types.RelayFormatClaude)
	require.NoError(t, err)
	info := relaycommon.GenRelayInfoClaude(c, request)
	finish := ObserveClientReply(c, turn)
	apiErr = ClaudeHelper(c, info)
	finish()
	if apiErr == nil {
		turn.Commit()
	}
	return info, apiErr
}

func requireThreadHelperError(t *testing.T, apiErr *types.NewAPIError, status int, errorCode string) {
	t.Helper()
	require.NotNil(t, apiErr)
	require.Equal(t, status, apiErr.StatusCode)
	require.Equal(t, errorCode, gjson.GetBytes(apiErr.ToClaudeError().Details, "error_code").String())
}

func TestClaudeHelperSendsOnlyNewMessagesToTheChannelHoldingTheThread(t *testing.T) {
	const userID = 7421
	completeThreadOnChannel(t, userID, threadChannelInfo(12, "sk-a", true))
	upstream, upstreamURL := startThreadUpstream(t, http.StatusNotFound, http.StatusBadRequest)

	apiErr := runClaudeHelper(t, userID, upstreamURL, true, threadHelperContinueBody)

	require.NotNil(t, apiErr)
	require.Len(t, upstream.requests, 2, "the refused incremental request is resent once")

	incremental := upstream.requests[0]
	require.Contains(t, incremental.beta, messageThreadBeta)
	require.Equal(t, "continue", gjson.Get(incremental.body, "thread.type").String())
	require.Equal(t, "msg_h1", gjson.Get(incremental.body, "thread.previous_message_id").String())
	require.JSONEq(t, `[{"role":"user","content":"again"}]`, gjson.Get(incremental.body, "messages").Raw)
	require.False(t, gjson.Get(incremental.body, "system").Exists())
	require.Equal(t, "claude", gjson.Get(incremental.body, "model").String())

	full := upstream.requests[1]
	require.Contains(t, full.beta, messageThreadBeta)
	require.Equal(t, "create", gjson.Get(full.body, "thread.type").String())
	require.Len(t, gjson.Get(full.body, "messages").Array(), 3)
	require.Equal(t, "be brief", gjson.Get(full.body, "system").String())
}

const threadFieldRejected = `{"type":"error","error":{"type":"invalid_request_error","message":"thread: Extra inputs are not permitted"}}`

func TestClaudeHelperFallsBackWhenUpstreamRejectsThread(t *testing.T) {
	const otherBeta = "files-api-2025-04-14"
	for _, tc := range []struct {
		name     string
		userID   int
		body     string
		holder   int
		wantType string
	}{
		{"create", 7490, threadHelperCreateBody, 0, "create"},
		{"continue", 7491, threadHelperContinueBody, 12, "continue"},
		{"recreate on another channel", 7492, threadHelperContinueBody, 99, "create"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.holder != 0 {
				completeThreadOnChannel(t, tc.userID, threadChannelInfo(tc.holder, "sk-a", true))
			}
			upstream, url := startThreadUpstreamWithReplies(t, []string{threadFieldRejected}, http.StatusBadRequest, http.StatusTooManyRequests)
			c := newThreadRequestContext(tc.userID, tc.body)
			c.Request.Header.Set("anthropic-beta", otherBeta+","+messageThreadBeta)
			override := map[string]any{"max_tokens": 42}
			if tc.holder == 99 {
				override["thread"] = map[string]any{"type": "create"}
				common.SetContextKey(c, constant.ContextKeyChannelHeaderOverride, map[string]any{"anthropic-beta": otherBeta + "," + messageThreadBeta})
			}
			common.SetContextKey(c, constant.ContextKeyChannelParamOverride, override)
			info, apiErr := runClaudeHelperForInfo(t, c, url, dto.ChannelSettings{MessageThreadsEnabled: true}, dto.ChannelOtherSettings{})

			require.NotNil(t, apiErr)
			require.Equal(t, http.StatusTooManyRequests, apiErr.StatusCode)
			require.Len(t, upstream.requests, 2)
			require.Equal(t, tc.wantType, gjson.Get(upstream.requests[0].body, "thread.type").String())
			require.Contains(t, upstream.requests[0].beta, messageThreadBeta)
			plain := upstream.requests[1]
			require.Equal(t, otherBeta, plain.beta)
			require.False(t, gjson.Get(plain.body, "thread").Exists())
			require.Equal(t, "be brief", gjson.Get(plain.body, "system").String())
			require.Equal(t, int64(42), gjson.Get(plain.body, "max_tokens").Int())
			require.Equal(t, int64(len(plain.body)), info.UpstreamRequestBodySize)
			require.False(t, service.MessageThreadTurnFrom(c).SendsThread())
			if tc.holder == 0 {
				require.Empty(t, info.UpstreamContinuation)
				require.Len(t, gjson.Get(plain.body, "messages").Array(), 1)
			} else {
				require.Equal(t, relaycommon.UpstreamContinuationFull, info.UpstreamContinuation)
				require.Len(t, gjson.Get(plain.body, "messages").Array(), 3)
				require.Equal(t, "again", gjson.Get(plain.body, "messages.2.content").String())
			}
		})
	}
}

func TestClaudeHelperPlainFallbackKeepsConversationLocal(t *testing.T) {
	oldTimeout, oldLogging, oldBatch := constant.StreamingTimeout, common.LogConsumeEnabled, common.BatchUpdateEnabled
	constant.StreamingTimeout, common.LogConsumeEnabled, common.BatchUpdateEnabled = 30, false, true
	t.Cleanup(func() {
		constant.StreamingTimeout, common.LogConsumeEnabled, common.BatchUpdateEnabled = oldTimeout, oldLogging, oldBatch
	})
	for _, tc := range []struct {
		name   string
		userID int
		body   string
		reply  string
	}{
		{"json", 7494, threadHelperCreateBody, `{"type":"message","id":"msg_w1","role":"assistant","content":[{"type":"text","text":"hello"}],"usage":{"input_tokens":5,"output_tokens":1}}`},
		{"stream", 7495, strings.Replace(threadHelperCreateBody, `"max_tokens"`, `"stream":true,"max_tokens"`, 1), messageThreadStream},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream, url := startThreadUpstreamWithReplies(t, []string{threadFieldRejected, tc.reply}, http.StatusBadRequest, http.StatusOK, http.StatusTooManyRequests)
			require.Nil(t, runClaudeHelper(t, tc.userID, url, true, tc.body))
			require.Len(t, upstream.requests, 2)
			require.False(t, gjson.Get(upstream.requests[1].body, "thread").Exists())
			require.Equal(t, gjson.Get(tc.body, "stream").Bool(), gjson.Get(upstream.requests[1].body, "stream").Bool())

			next := strings.Replace(threadHelperContinueBody, "msg_h1", "msg_w1", 1)
			require.NotNil(t, runClaudeHelper(t, tc.userID, url, true, next))
			require.Len(t, upstream.requests, 3)
			body := upstream.requests[2].body
			require.Equal(t, "create", gjson.Get(body, "thread.type").String())
			require.Len(t, gjson.Get(body, "messages").Array(), 3)
			require.Equal(t, "hello", gjson.Get(body, "messages.1.content.0.text").String())
		})
	}
}

func TestClaudeHelperFallsBackOnceAfterRejectedRecreation(t *testing.T) {
	const userID = 7496
	completeThreadOnChannel(t, userID, threadChannelInfo(12, "sk-a", true))
	replies := []string{"missing", "thread: Extra inputs are not permitted", threadFieldRejected}
	upstream, url := startThreadUpstreamWithReplies(t, replies, http.StatusNotFound, http.StatusBadRequest, http.StatusBadRequest)
	apiErr := runClaudeHelper(t, userID, url, true, threadHelperContinueBody)
	require.NotNil(t, apiErr)
	require.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
	require.Len(t, upstream.requests, 3)
	require.Equal(t, "continue", gjson.Get(upstream.requests[0].body, "thread.type").String())
	require.Equal(t, "create", gjson.Get(upstream.requests[1].body, "thread.type").String())
	require.Empty(t, upstream.requests[2].beta)
	require.False(t, gjson.Get(upstream.requests[2].body, "thread").Exists())
	require.Len(t, gjson.Get(upstream.requests[2].body, "messages").Array(), 3)
}

func TestClaudeHelperLeavesUnrelatedFieldRejectionsIntact(t *testing.T) {
	upstream, url := startThreadUpstreamWithReplies(t, []string{strings.Replace(threadFieldRejected, "thread:", "speed:", 1)}, http.StatusBadRequest)
	apiErr := runClaudeHelper(t, 7497, url, true, threadHelperCreateBody)
	require.NotNil(t, apiErr)
	require.Equal(t, "speed: Extra inputs are not permitted", apiErr.Error())
	require.Len(t, upstream.requests, 1)
}

func TestClaudeHelperRejectsUnsupportedThreadWithoutHistory(t *testing.T) {
	upstream, url := startThreadUpstreamWithReplies(t, []string{threadFieldRejected}, http.StatusBadRequest)
	apiErr := runClaudeHelper(t, 7493, url, true, threadHelperContinueBody)
	requireThreadHelperError(t, apiErr, http.StatusNotFound, "thread_not_found")
	require.Len(t, upstream.requests, 1)
}

func TestClaudeHelperSendsFullConversationToAChannelWithoutTheSwitch(t *testing.T) {
	const userID = 7422
	completeThreadOnChannel(t, userID, threadChannelInfo(99, "sk-z", false))
	upstream, upstreamURL := startThreadUpstream(t, http.StatusBadRequest)

	apiErr := runClaudeHelper(t, userID, upstreamURL, false, threadHelperContinueBody)

	require.NotNil(t, apiErr)
	require.Len(t, upstream.requests, 1)
	request := upstream.requests[0]
	require.Empty(t, request.beta, "a channel that does not take threads must not see the beta")
	require.False(t, gjson.Get(request.body, "thread").Exists())
	require.Len(t, gjson.Get(request.body, "messages").Array(), 3)
	require.Equal(t, "be brief", gjson.Get(request.body, "system").String())
}

func TestClaudeHelperStartsANewThreadOnAChannelThatDoesNotHoldIt(t *testing.T) {
	const userID = 7423
	completeThreadOnChannel(t, userID, threadChannelInfo(99, "sk-z", true))
	upstream, upstreamURL := startThreadUpstream(t, http.StatusBadRequest)

	apiErr := runClaudeHelper(t, userID, upstreamURL, true, threadHelperContinueBody)

	require.NotNil(t, apiErr)
	require.Len(t, upstream.requests, 1)
	require.Contains(t, upstream.requests[0].beta, messageThreadBeta)
	require.Equal(t, "create", gjson.Get(upstream.requests[0].body, "thread.type").String())
	require.Len(t, gjson.Get(upstream.requests[0].body, "messages").Array(), 3)
}

func TestClaudeHelperRefusesToContinueAnUnknownThreadWithoutTheSwitch(t *testing.T) {
	upstream, upstreamURL := startThreadUpstream(t, http.StatusOK)

	apiErr := runClaudeHelper(t, 7424, upstreamURL, false, threadHelperContinueBody)

	requireThreadHelperError(t, apiErr, http.StatusNotFound, "thread_not_found")
	require.Empty(t, upstream.requests)
}

func TestClaudeHelperPassesAnUnknownThreadToAChannelWithTheSwitch(t *testing.T) {
	upstream, upstreamURL := startThreadUpstream(t, http.StatusNotFound)

	apiErr := runClaudeHelper(t, 7425, upstreamURL, true, threadHelperContinueBody)

	requireThreadHelperError(t, apiErr, http.StatusNotFound, "thread_not_found")
	require.Len(t, upstream.requests, 1, "the gateway has no conversation to resend")
	require.Equal(t, "continue", gjson.Get(upstream.requests[0].body, "thread.type").String())
	require.Contains(t, upstream.requests[0].beta, messageThreadBeta)
}

func TestClaudeSpeedFollowsOutgoingRequest(t *testing.T) {
	const body = `{"model":"claude","max_tokens":10,"speed":"fast","messages":[{"role":"user","content":"hello"}]}`
	for _, tc := range []struct {
		name     string
		allowed  bool
		override string
		want     string
	}{
		{"filtered with beta header", false, "", ""},
		{"allowed", true, "", "fast"},
		{"enabled by override", false, "fast", "fast"},
		{"downgraded by override", true, "standard", "standard"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream, upstreamURL := startThreadUpstream(t, http.StatusBadRequest)
			c := newThreadRequestContext(7431, body)
			c.Request.Header.Set("anthropic-beta", "fast-mode-2026-02-01")
			c.Set("model_mapping", `{"claude":"claude-opus-5"}`)
			if tc.override != "" {
				common.SetContextKey(c, constant.ContextKeyChannelParamOverride, map[string]any{"speed": tc.override})
			}
			info, apiErr := runClaudeHelperForInfo(t, c, upstreamURL, dto.ChannelSettings{}, dto.ChannelOtherSettings{AllowSpeed: tc.allowed})
			require.NotNil(t, apiErr)
			require.Len(t, upstream.requests, 1)
			require.Contains(t, upstream.requests[0].beta, "fast-mode-2026-02-01")
			require.Equal(t, tc.want, gjson.Get(upstream.requests[0].body, "speed").String())
			require.Equal(t, tc.want, info.UpstreamSpeed)
			require.Equal(t, "claude-opus-5", info.UpstreamModelName)
		})
	}
}

func TestClaudeHelperLeavesRequestsWithoutThreadAlone(t *testing.T) {
	upstream, upstreamURL := startThreadUpstream(t, http.StatusBadRequest)
	body := strings.Replace(threadHelperCreateBody, `,"thread":{"type":"create"}`, "", 1)

	apiErr := runClaudeHelper(t, 7426, upstreamURL, true, body)

	require.NotNil(t, apiErr)
	require.Len(t, upstream.requests, 1)
	require.False(t, gjson.Get(upstream.requests[0].body, "thread").Exists())
}

func TestClaudeHelperAutoCacheControlFollowsHowTheRequestGoesUpstream(t *testing.T) {
	other := dto.ChannelOtherSettings{AutoCacheControl: true}
	plainBody := strings.Replace(threadHelperCreateBody, `,"thread":{"type":"create"}`, "", 1)

	t.Run("a request sent as a thread gets one top-level breakpoint", func(t *testing.T) {
		upstream, upstreamURL := startThreadUpstream(t, http.StatusBadRequest)

		apiErr := runClaudeHelperWithSettings(t, 7427, upstreamURL, dto.ChannelSettings{MessageThreadsEnabled: true}, other, threadHelperCreateBody)

		require.NotNil(t, apiErr)
		require.Len(t, upstream.requests, 1)
		body := upstream.requests[0].body
		require.Equal(t, "create", gjson.Get(body, "thread.type").String())
		require.JSONEq(t, `{"type":"ephemeral"}`, gjson.Get(body, "cache_control").Raw)
		require.Equal(t, 1, strings.Count(body, `"cache_control"`))
	})

	t.Run("a thread request on a channel without the switch gets block breakpoints", func(t *testing.T) {
		upstream, upstreamURL := startThreadUpstream(t, http.StatusBadRequest)

		apiErr := runClaudeHelperWithSettings(t, 7428, upstreamURL, dto.ChannelSettings{}, other, threadHelperCreateBody)

		require.NotNil(t, apiErr)
		require.Len(t, upstream.requests, 1)
		body := upstream.requests[0].body
		require.False(t, gjson.Get(body, "thread").Exists())
		require.False(t, gjson.Get(body, "cache_control").Exists())
		require.True(t, gjson.Get(body, "system.0.cache_control").Exists())
		require.True(t, gjson.Get(body, "messages.0.content.0.cache_control").Exists())
	})

	t.Run("a request without a thread gets block breakpoints", func(t *testing.T) {
		upstream, upstreamURL := startThreadUpstream(t, http.StatusBadRequest)

		apiErr := runClaudeHelperWithSettings(t, 7429, upstreamURL, dto.ChannelSettings{MessageThreadsEnabled: true}, other, plainBody)

		require.NotNil(t, apiErr)
		require.Len(t, upstream.requests, 1)
		body := upstream.requests[0].body
		require.False(t, gjson.Get(body, "cache_control").Exists())
		require.True(t, gjson.Get(body, "system.0.cache_control").Exists())
		require.True(t, gjson.Get(body, "messages.0.content.0.cache_control").Exists())
	})
}

func TestClaudeHelperKeepsTheThreadBetaOutOfHeaderPassthrough(t *testing.T) {
	const otherBeta = "files-api-2025-04-14"
	passEverything := map[string]any{"*": true}
	run := func(t *testing.T, userID int, channelSwitchOn bool) threadUpstreamRequest {
		t.Helper()
		upstream, upstreamURL := startThreadUpstream(t, http.StatusBadRequest)
		c := newThreadRequestContext(userID, threadHelperCreateBody)
		c.Request.Header.Set("anthropic-beta", otherBeta+", "+messageThreadBeta)
		common.SetContextKey(c, constant.ContextKeyChannelHeaderOverride, passEverything)

		apiErr := runClaudeHelperOn(t, c, upstreamURL, dto.ChannelSettings{MessageThreadsEnabled: channelSwitchOn}, dto.ChannelOtherSettings{})

		require.NotNil(t, apiErr)
		require.Len(t, upstream.requests, 1)
		return upstream.requests[0]
	}

	t.Run("a channel that takes threads sees the thread beta once", func(t *testing.T) {
		request := run(t, 7430, true)

		require.Equal(t, otherBeta+","+messageThreadBeta, request.beta)
		require.Equal(t, "create", gjson.Get(request.body, "thread.type").String())
	})

	t.Run("a channel that does not take threads sees no thread beta", func(t *testing.T) {
		request := run(t, 7431, false)

		require.Equal(t, otherBeta, request.beta)
		require.False(t, gjson.Get(request.body, "thread").Exists())
	})
}
