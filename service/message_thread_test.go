package service

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const (
	threadTestUser   = 7301
	threadFirstBody  = `{"model":"claude","max_tokens":10,"system":"be brief","tools":[{"name":"t"}],"messages":[{"role":"user","content":"hello"}],"thread":{"type":"create"}}`
	threadSecondBody = `{"model":"claude","max_tokens":10,"messages":[{"role":"user","content":"again"}],"thread":{"type":"continue","previous_message_id":"msg_1"}}`
)

func newThreadTestStore() *responsesConversationStore {
	store, _ := newTestResponsesConversationStore(5*time.Minute, 1<<20, 1<<20)
	return store
}

func newThreadTestInfo(channelID int, key string, enabled bool) *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{
		ChannelId:      channelID,
		ApiKey:         key,
		ApiType:        constant.APITypeAnthropic,
		ChannelSetting: dto.ChannelSettings{MessageThreadsEnabled: enabled},
	}}
}

func beginThreadTurn(t *testing.T, store *responsesConversationStore, body string) (*MessageThreadTurn, []byte) {
	t.Helper()
	turn, rewritten, apiErr := beginMessageThreadTurn(store, threadTestUser, []byte(body))
	require.Nil(t, apiErr)
	require.NotNil(t, turn)
	return turn, rewritten
}

func completeThreadTurn(turn *MessageThreadTurn, messageID, text string) {
	turn.Observe([]byte(`{"type":"message","id":"` + messageID + `","role":"assistant","content":[{"type":"text","text":"` + text + `"}]}`))
	turn.Commit()
}

func requireThreadError(t *testing.T, apiErr *types.NewAPIError, status int, errorCode string) {
	t.Helper()
	require.NotNil(t, apiErr)
	require.Equal(t, status, apiErr.StatusCode)
	claudeErr := apiErr.ToClaudeError()
	require.Equal(t, errorCode, gjson.GetBytes(claudeErr.Details, "error_code").String())
}

func TestMessageThreadCreateIsStoredAsPlainRequest(t *testing.T) {
	store := newThreadTestStore()
	turn, rewritten := beginThreadTurn(t, store, threadFirstBody)

	require.False(t, gjson.GetBytes(rewritten, "thread").Exists())
	require.Equal(t, "be brief", gjson.GetBytes(rewritten, "system").String())
	require.Equal(t, 1, turn.newMessageCount)
	require.False(t, turn.continued)
}

func TestMessageThreadContinueExpandsCachedConversation(t *testing.T) {
	store := newThreadTestStore()
	first, _ := beginThreadTurn(t, store, threadFirstBody)
	completeThreadTurn(first, "msg_1", "hi")

	second, rewritten := beginThreadTurn(t, store, threadSecondBody)

	require.True(t, second.known)
	require.False(t, gjson.GetBytes(rewritten, "thread").Exists())
	require.JSONEq(t, `[
		{"role":"user","content":"hello"},
		{"role":"assistant","content":[{"type":"text","text":"hi"}]},
		{"role":"user","content":"again"}
	]`, gjson.GetBytes(rewritten, "messages").Raw)
	require.Equal(t, "be brief", gjson.GetBytes(rewritten, "system").String())
	require.JSONEq(t, `[{"name":"t"}]`, gjson.GetBytes(rewritten, "tools").Raw)
	require.Equal(t, "claude", gjson.GetBytes(rewritten, "model").String())
}

func TestMessageThreadContinueConsumesPreviousMessage(t *testing.T) {
	store := newThreadTestStore()
	first, _ := beginThreadTurn(t, store, threadFirstBody)
	completeThreadTurn(first, "msg_1", "hi")
	second, _ := beginThreadTurn(t, store, threadSecondBody)
	completeThreadTurn(second, "msg_2", "ok")

	again, _, apiErr := beginMessageThreadTurn(store, threadTestUser, []byte(threadSecondBody))
	require.Nil(t, apiErr)
	require.False(t, again.known, "a continued message cannot be continued a second time")

	third, rewritten := beginThreadTurn(t, store, strings.Replace(threadSecondBody, "msg_1", "msg_2", 1))
	require.True(t, third.known)
	require.Len(t, gjson.GetBytes(rewritten, "messages").Array(), 5)
}

func TestMessageThreadIncompleteReplyIsNotCached(t *testing.T) {
	store := newThreadTestStore()
	first, _ := beginThreadTurn(t, store, threadFirstBody)
	completeThreadTurn(first, "msg_1", "hi")
	second, _ := beginThreadTurn(t, store, threadSecondBody)
	second.Observe([]byte(`{"type":"message_start","message":{"id":"msg_2"}}`))
	second.Commit()

	retry, _ := beginThreadTurn(t, store, threadSecondBody)
	require.True(t, retry.known, "the failed turn must leave the previous message continuable")
}

func TestMessageThreadIsPerUser(t *testing.T) {
	store := newThreadTestStore()
	first, _ := beginThreadTurn(t, store, threadFirstBody)
	completeThreadTurn(first, "msg_1", "hi")

	other, _, apiErr := beginMessageThreadTurn(store, threadTestUser+1, []byte(threadSecondBody))

	require.Nil(t, apiErr)
	require.False(t, other.known)
}

func TestMessageThreadMissWithoutNewMessagesIsNotFound(t *testing.T) {
	store := newThreadTestStore()
	body := `{"model":"claude","messages":[],"thread":{"type":"continue","previous_message_id":"msg_gone"}}`

	turn, _, apiErr := beginMessageThreadTurn(store, threadTestUser, []byte(body))

	require.Nil(t, turn)
	requireThreadError(t, apiErr, http.StatusNotFound, "thread_not_found")
}

func TestMessageThreadMissKeepsRequestForUpstream(t *testing.T) {
	store := newThreadTestStore()

	turn, rewritten, apiErr := beginMessageThreadTurn(store, threadTestUser, []byte(threadSecondBody))

	require.Nil(t, apiErr)
	require.False(t, turn.known)
	require.False(t, gjson.GetBytes(rewritten, "thread").Exists())
	require.Len(t, gjson.GetBytes(rewritten, "messages").Array(), 1)
}

func TestMessageThreadRejectsMalformedThreads(t *testing.T) {
	store := newThreadTestStore()
	for name, body := range map[string]string{
		"continue with system":      `{"system":"x","messages":[{"role":"user","content":"a"}],"thread":{"type":"continue","previous_message_id":"msg_1"}}`,
		"continue with null system": `{"system":null,"messages":[{"role":"user","content":"a"}],"thread":{"type":"continue","previous_message_id":"msg_1"}}`,
		"continue with tools":       `{"tools":[],"messages":[{"role":"user","content":"a"}],"thread":{"type":"continue","previous_message_id":"msg_1"}}`,
		"continue without id":       `{"messages":[{"role":"user","content":"a"}],"thread":{"type":"continue"}}`,
		"unknown type":              `{"messages":[{"role":"user","content":"a"}],"thread":{"type":"fork"}}`,
		"messages is not array":     `{"messages":"a","thread":{"type":"create"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			turn, _, apiErr := beginMessageThreadTurn(store, threadTestUser, []byte(body))
			require.Nil(t, turn)
			requireThreadError(t, apiErr, http.StatusBadRequest, "thread_unsupported_request")
		})
	}
}

func TestMessageThreadIgnoresRequestsWithoutThread(t *testing.T) {
	store := newThreadTestStore()
	for _, body := range []string{`{"messages":[]}`, `{"messages":[],"thread":null}`} {
		turn, rewritten, apiErr := beginMessageThreadTurn(store, threadTestUser, []byte(body))
		require.Nil(t, turn)
		require.Nil(t, rewritten)
		require.Nil(t, apiErr)
	}
}

func TestMessageThreadBeginAttemptDecidesByChannel(t *testing.T) {
	store := newThreadTestStore()
	first, _ := beginThreadTurn(t, store, threadFirstBody)
	completeThreadTurn(first, "msg_1", "hi")
	known, _ := beginThreadTurn(t, store, threadSecondBody)
	unknown, _, _ := beginMessageThreadTurn(store, threadTestUser+1, []byte(threadSecondBody))

	passThroughChannel := newThreadTestInfo(1, "k", true)
	passThroughChannel.ChannelSetting.PassThroughBodyEnabled = true
	notAnthropic := newThreadTestInfo(1, "k", true)
	notAnthropic.ApiType = constant.APITypeOpenAI

	for name, info := range map[string]*relaycommon.RelayInfo{
		"switch off":          newThreadTestInfo(1, "k", false),
		"pass through":        passThroughChannel,
		"not anthropic":       notAnthropic,
		"no channel metadata": {},
	} {
		t.Run(name, func(t *testing.T) {
			require.Nil(t, known.BeginAttempt(info), "a known conversation is served by any channel")
			require.False(t, known.acceptsThread)
			requireThreadError(t, unknown.BeginAttempt(info), http.StatusNotFound, "thread_not_found")
		})
	}

	require.Nil(t, unknown.BeginAttempt(newThreadTestInfo(1, "k", true)))
	require.True(t, unknown.acceptsThread)
}

func TestMessageThreadShapeUpstreamBody(t *testing.T) {
	store := newThreadTestStore()
	first, _ := beginThreadTurn(t, store, threadFirstBody)
	completeThreadTurn(first, "msg_1", "hi")
	second, fullBody := beginThreadTurn(t, store, threadSecondBody)
	channel := newThreadTestInfo(12, "sk-a", true)

	t.Run("channel without the switch gets the plain full conversation", func(t *testing.T) {
		require.Nil(t, second.BeginAttempt(newThreadTestInfo(12, "sk-a", false)))
		body, incremental, err := second.ShapeUpstreamBody(fullBody)
		require.NoError(t, err)
		require.False(t, incremental)
		require.Equal(t, fullBody, body)
	})

	t.Run("channel that does not hold the thread gets a new thread with the full conversation", func(t *testing.T) {
		require.Nil(t, second.BeginAttempt(channel))
		body, incremental, err := second.ShapeUpstreamBody(fullBody)
		require.NoError(t, err)
		require.False(t, incremental)
		require.Equal(t, "create", gjson.GetBytes(body, "thread.type").String())
		require.Len(t, gjson.GetBytes(body, "messages").Array(), 3)
		require.Equal(t, "be brief", gjson.GetBytes(body, "system").String())
	})

	t.Run("channel that holds the thread gets only the new messages", func(t *testing.T) {
		second.holder = second.attemptUpstream
		body, incremental, err := second.ShapeUpstreamBody(fullBody)
		require.NoError(t, err)
		require.True(t, incremental)
		require.Equal(t, "continue", gjson.GetBytes(body, "thread.type").String())
		require.Equal(t, "msg_1", gjson.GetBytes(body, "thread.previous_message_id").String())
		require.JSONEq(t, `[{"role":"user","content":"again"}]`, gjson.GetBytes(body, "messages").Raw)
		require.False(t, gjson.GetBytes(body, "system").Exists())
		require.False(t, gjson.GetBytes(body, "tools").Exists())
		require.Equal(t, "claude", gjson.GetBytes(body, "model").String())
	})

	t.Run("a continue without new messages creates a thread from the full conversation", func(t *testing.T) {
		resumed := &MessageThreadTurn{continued: true, known: true, previousMessageID: "msg_1", acceptsThread: true}
		resumed.holder = resumed.attemptUpstream
		fullBody := `{"messages":[{"role":"user","content":"a"}],"system":"s"}`
		body, incremental, err := resumed.ShapeUpstreamBody([]byte(fullBody))
		require.NoError(t, err)
		require.False(t, incremental)
		require.Equal(t, "create", gjson.GetBytes(body, "thread.type").String())
		require.JSONEq(t, `[{"role":"user","content":"a"}]`, gjson.GetBytes(body, "messages").Raw)
		require.Equal(t, "s", gjson.GetBytes(body, "system").String())
	})

	t.Run("a different key of the same channel does not hold the thread", func(t *testing.T) {
		require.Nil(t, second.BeginAttempt(newThreadTestInfo(12, "sk-b", true)))
		_, incremental, err := second.ShapeUpstreamBody(fullBody)
		require.NoError(t, err)
		require.False(t, incremental)
	})
}

func TestMessageThreadHistoryKeepsNoCacheBreakpoints(t *testing.T) {
	const breakpoint = `{"type":"ephemeral"}`
	store := newThreadTestStore()
	first, _ := beginThreadTurn(t, store, `{"model":"claude","cache_control":`+breakpoint+`,
		"system":[{"type":"text","text":"be brief","cache_control":`+breakpoint+`}],
		"messages":[{"role":"user","content":[{"type":"text","text":"hello","cache_control":`+breakpoint+`}]}],
		"thread":{"type":"create"}}`)
	completeThreadTurn(first, "msg_1", "hi")
	second, _ := beginThreadTurn(t, store, `{"model":"claude","cache_control":`+breakpoint+`,
		"messages":[
			{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"n","input":{"cache_control":"kept"}}]},
			{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","cache_control":`+breakpoint+`,
				"content":[{"type":"text","text":"r","cache_control":`+breakpoint+`}]}]}],
		"thread":{"type":"continue","previous_message_id":"msg_1"}}`)
	completeThreadTurn(second, "msg_2", "ok")
	third, fullBody := beginThreadTurn(t, store, `{"model":"claude","cache_control":`+breakpoint+`,
		"messages":[{"role":"user","content":[{"type":"text","text":"again","cache_control":`+breakpoint+`}]}],
		"thread":{"type":"continue","previous_message_id":"msg_2"}}`)

	t.Run("a full conversation carries only the breakpoints of the new messages, system, tools and the top level", func(t *testing.T) {
		messages := gjson.GetBytes(fullBody, "messages").Array()
		require.Len(t, messages, 6)
		for _, history := range messages[:5] {
			require.NotContains(t, history.Raw, `"cache_control":{`)
		}
		require.Equal(t, "kept", messages[2].Get("content.0.input.cache_control").String(), "tool input is not a breakpoint")
		require.Equal(t, "t1", messages[3].Get("content.0.tool_use_id").String())
		require.Equal(t, "r", messages[3].Get("content.0.content.0.text").String())
		require.True(t, messages[5].Get("content.0.cache_control").Exists(), "the new message keeps its breakpoint")
		require.True(t, gjson.GetBytes(fullBody, "system.0.cache_control").Exists())
		require.True(t, gjson.GetBytes(fullBody, "cache_control").Exists())
	})

	t.Run("a continue sends the breakpoints of the new messages and the top level, not those of system and tools", func(t *testing.T) {
		require.Nil(t, third.BeginAttempt(newThreadTestInfo(12, "sk-a", true)))
		third.holder = third.attemptUpstream
		body, incremental, err := third.ShapeUpstreamBody(fullBody)
		require.NoError(t, err)
		require.True(t, incremental)
		require.Len(t, gjson.GetBytes(body, "messages").Array(), 1)
		require.True(t, gjson.GetBytes(body, "messages.0.content.0.cache_control").Exists())
		require.True(t, gjson.GetBytes(body, "cache_control").Exists())
		require.False(t, gjson.GetBytes(body, "system").Exists())
	})
}

func TestWithoutCacheBreakpointsLeavesOtherMessagesAsTheyAre(t *testing.T) {
	messages := []byte(`{"role":"user","content":"hello"},{"role":"user","content":[{"type":"text","text":"mentions cache_control"}]}`)
	require.Equal(t, messages, withoutCacheBreakpoints(messages))
}

func TestMessageThreadUnknownConversationContinuesUpstream(t *testing.T) {
	store := newThreadTestStore()
	unknown, rewritten, apiErr := beginMessageThreadTurn(store, threadTestUser, []byte(threadSecondBody))
	require.Nil(t, apiErr)
	require.Nil(t, unknown.BeginAttempt(newThreadTestInfo(12, "sk-a", true)))

	body, incremental, err := unknown.ShapeUpstreamBody(rewritten)

	require.NoError(t, err)
	require.True(t, incremental)
	require.Equal(t, "msg_1", gjson.GetBytes(body, "thread.previous_message_id").String())
	require.JSONEq(t, `[{"role":"user","content":"again"}]`, gjson.GetBytes(body, "messages").Raw)
}

func TestMessageThreadRecoverRejectedContinue(t *testing.T) {
	store := newThreadTestStore()
	first, _ := beginThreadTurn(t, store, threadFirstBody)
	completeThreadTurn(first, "msg_1", "hi")

	t.Run("a known conversation is resent in full as a new thread", func(t *testing.T) {
		known, fullBody := beginThreadTurn(t, store, threadSecondBody)
		require.Nil(t, known.BeginAttempt(newThreadTestInfo(12, "sk-a", true)))
		known.holder = known.attemptUpstream

		resend, apiErr := known.RecoverRejectedContinue(http.StatusNotFound)
		require.True(t, resend)
		require.Nil(t, apiErr)

		body, incremental, err := known.ShapeUpstreamBody(fullBody)
		require.NoError(t, err)
		require.False(t, incremental)
		require.Equal(t, "create", gjson.GetBytes(body, "thread.type").String())
	})

	t.Run("an unknown conversation turns an upstream 404 into thread_not_found", func(t *testing.T) {
		unknown, _, _ := beginMessageThreadTurn(store, threadTestUser+1, []byte(threadSecondBody))
		resend, apiErr := unknown.RecoverRejectedContinue(http.StatusNotFound)
		require.False(t, resend)
		requireThreadError(t, apiErr, http.StatusNotFound, "thread_not_found")
	})

	t.Run("an unknown conversation leaves other rejections to the normal error path", func(t *testing.T) {
		unknown, _, _ := beginMessageThreadTurn(store, threadTestUser+1, []byte(threadSecondBody))
		for _, status := range []int{http.StatusBadRequest, http.StatusTooManyRequests, http.StatusInternalServerError} {
			resend, apiErr := unknown.RecoverRejectedContinue(status)
			require.False(t, resend)
			require.Nil(t, apiErr)
		}
	})

	t.Run("statuses that are not about the thread are not recovered", func(t *testing.T) {
		known, _ := beginThreadTurn(t, store, threadSecondBody)
		resend, apiErr := known.RecoverRejectedContinue(http.StatusTooManyRequests)
		require.False(t, resend)
		require.Nil(t, apiErr)
	})
}

func TestMessageThreadHolderFollowsTheLastTurn(t *testing.T) {
	store := newThreadTestStore()
	channelA := newThreadTestInfo(1, "sk-a", true)
	channelB := newThreadTestInfo(2, "sk-b", true)
	withoutSwitch := newThreadTestInfo(3, "sk-c", false)
	continueBody := func(previous string) string {
		return `{"messages":[{"role":"user","content":"more"}],"thread":{"type":"continue","previous_message_id":"` + previous + `"}}`
	}
	run := func(info *relaycommon.RelayInfo, body, messageID string) (incremental bool) {
		turn, full := beginThreadTurn(t, store, body)
		require.Nil(t, turn.BeginAttempt(info))
		_, incremental, err := turn.ShapeUpstreamBody(full)
		require.NoError(t, err)
		completeThreadTurn(turn, messageID, "ok")
		return incremental
	}

	require.False(t, run(channelA, threadFirstBody, "msg_a1"), "a new thread has nothing to continue")
	require.True(t, run(channelA, continueBody("msg_a1"), "msg_a2"), "the channel that served the last turn holds the thread")
	require.False(t, run(channelB, continueBody("msg_a2"), "msg_b3"), "another channel has to be given the full conversation")
	require.True(t, run(channelB, continueBody("msg_b3"), "msg_b4"))
	require.False(t, run(withoutSwitch, continueBody("msg_b4"), "msg_c5"))
	require.False(t, run(channelB, continueBody("msg_c5"), "msg_b6"), "a turn served without a thread leaves no holder")
	require.True(t, run(channelB, continueBody("msg_b6"), "msg_b7"))
}

func TestMessageThreadSetUpstreamBeta(t *testing.T) {
	accepting := &MessageThreadTurn{acceptsThread: true}

	t.Run("adds the beta next to the existing ones", func(t *testing.T) {
		header := http.Header{"Anthropic-Beta": {"files-api-2025-04-14"}}
		accepting.SetUpstreamBeta(header)
		require.Equal(t, "files-api-2025-04-14,"+messageThreadsBeta, header.Get("anthropic-beta"))
	})

	t.Run("adds the beta to a request that had none", func(t *testing.T) {
		header := http.Header{}
		accepting.SetUpstreamBeta(header)
		require.Equal(t, messageThreadsBeta, header.Get("anthropic-beta"))
	})

	t.Run("does not repeat the beta", func(t *testing.T) {
		header := http.Header{"Anthropic-Beta": {"a, " + messageThreadsBeta}}
		accepting.SetUpstreamBeta(header)
		require.Equal(t, "a, "+messageThreadsBeta, header.Get("anthropic-beta"))
	})

	t.Run("leaves requests that do not carry a thread alone", func(t *testing.T) {
		header := http.Header{}
		(&MessageThreadTurn{}).SetUpstreamBeta(header)
		(*MessageThreadTurn)(nil).SetUpstreamBeta(header)
		require.Empty(t, header)
	})
}

func TestMessageThreadSendsThreadFollowsTheChannel(t *testing.T) {
	var none *MessageThreadTurn
	require.False(t, none.SendsThread())

	turn, _ := beginThreadTurn(t, newThreadTestStore(), threadFirstBody)
	require.Nil(t, turn.BeginAttempt(newThreadTestInfo(12, "sk-a", false)))
	require.False(t, turn.SendsThread())
	require.Nil(t, turn.BeginAttempt(newThreadTestInfo(12, "sk-a", true)))
	require.True(t, turn.SendsThread())
}

func TestMessageThreadNilTurnIsInert(t *testing.T) {
	var turn *MessageThreadTurn
	require.Nil(t, turn.BeginAttempt(&relaycommon.RelayInfo{}))
	body, incremental, err := turn.ShapeUpstreamBody([]byte(`{}`))
	require.NoError(t, err)
	require.False(t, incremental)
	require.Equal(t, `{}`, string(body))
	resend, apiErr := turn.RecoverRejectedContinue(http.StatusNotFound)
	require.False(t, resend)
	require.Nil(t, apiErr)
	turn.Observe([]byte(`{}`))
	turn.Commit()
}

func newThreadTestContext(userID int, header http.Header, body string) *gin.Context {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(body))
	c.Request.Header = header
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set(string(constant.ContextKeyUserId), userID)
	return c
}

func TestBeginMessageThreadTurnRewritesTheRequest(t *testing.T) {
	const userID = 7390
	header := http.Header{"Anthropic-Beta": {"files-api-2025-04-14, " + messageThreadsBeta}}
	c := newThreadTestContext(userID, header, threadFirstBody)

	turn, apiErr := BeginMessageThreadTurn(c)

	require.Nil(t, apiErr)
	require.NotNil(t, turn)
	require.Same(t, turn, MessageThreadTurnFrom(c))
	require.Equal(t, "files-api-2025-04-14", c.Request.Header.Get("anthropic-beta"))
	var request struct {
		Thread *struct{} `json:"thread"`
		System string    `json:"system"`
	}
	require.NoError(t, common.UnmarshalBodyReusable(c, &request))
	require.Nil(t, request.Thread)
	require.Equal(t, "be brief", request.System)
}

func TestBeginMessageThreadTurnRemovesTheOnlyBetaHeader(t *testing.T) {
	c := newThreadTestContext(7391, http.Header{"Anthropic-Beta": {messageThreadsBeta}}, threadFirstBody)

	turn, apiErr := BeginMessageThreadTurn(c)

	require.Nil(t, apiErr)
	require.NotNil(t, turn)
	require.Empty(t, c.Request.Header.Values("anthropic-beta"))
}

func TestBeginMessageThreadTurnLeavesOtherRequestsAlone(t *testing.T) {
	for name, c := range map[string]*gin.Context{
		"no beta header":        newThreadTestContext(7392, http.Header{}, threadFirstBody),
		"another beta":          newThreadTestContext(7392, http.Header{"Anthropic-Beta": {"files-api-2025-04-14"}}, threadFirstBody),
		"beta without a thread": newThreadTestContext(7392, http.Header{"Anthropic-Beta": {messageThreadsBeta}}, `{"messages":[]}`),
	} {
		t.Run(name, func(t *testing.T) {
			before := c.Request.Header.Get("anthropic-beta")
			turn, apiErr := BeginMessageThreadTurn(c)
			require.Nil(t, turn)
			require.Nil(t, apiErr)
			require.Nil(t, MessageThreadTurnFrom(c))
			require.Equal(t, before, c.Request.Header.Get("anthropic-beta"))
		})
	}
}

func TestBeginMessageThreadTurnReportsMalformedThread(t *testing.T) {
	c := newThreadTestContext(7393, http.Header{"Anthropic-Beta": {messageThreadsBeta}},
		`{"messages":[{"role":"user","content":"a"}],"thread":{"type":"continue"}}`)

	turn, apiErr := BeginMessageThreadTurn(c)

	require.Nil(t, turn)
	requireThreadError(t, apiErr, http.StatusBadRequest, "thread_unsupported_request")
}
