package openai

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
)

type realtimeReservations struct {
	relaycommon.BillingSettler
	targets []int
}

func (r *realtimeReservations) GetPreConsumedQuota() int { return 0 }
func (r *realtimeReservations) Reserve(target int) error {
	r.targets = append(r.targets, target)
	return nil
}

func newTestRealtimeInfo(t *testing.T) (*relaycommon.RelayInfo, *realtimeReservations) {
	t.Helper()
	rates, err := ratio_setting.ParseServiceTierRates(`{"*":{"flex":0.5,"premium":3}}`)
	require.NoError(t, err)
	reservations := &realtimeReservations{}
	return &relaycommon.RelayInfo{
		ChannelMeta:      &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeOpenAI, UpstreamModelName: "realtime"},
		PriceData:        types.PriceData{ModelRatio: 1, CompletionRatio: ratio_setting.GetCompletionRatio("realtime"), GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1}},
		ServiceTierRates: rates, Billing: reservations, IsFirstRequest: true,
	}, reservations
}

func realtimeTestProcessor(t *testing.T, state *realtimeState) func(string, bool) {
	return func(frame string, client bool) {
		t.Helper()
		forwarded, err := state.process([]byte(frame), client)
		require.NoError(t, err)
		require.Equal(t, frame, string(forwarded))
	}
}

func TestRealtimeRequestTierFilter(t *testing.T) {
	settings := model_setting.GetGlobalSettings()
	before := settings.PassThroughRequestEnabled
	t.Cleanup(func() { settings.PassThroughRequestEnabled = before })
	for _, mode := range []string{"disabled", "allowed", "channel passthrough", "global passthrough"} {
		t.Run(mode, func(t *testing.T) {
			info, _ := newTestRealtimeInfo(t)
			info.ChannelOtherSettings.AllowServiceTier = mode == "allowed"
			info.ChannelSetting.PassThroughBodyEnabled = mode == "channel passthrough"
			settings.PassThroughRequestEnabled = mode == "global passthrough"
			state := newRealtimeState(info)
			for _, frame := range []string{
				`{"type":"session.update","session":{"service_tier":"flex","temperature":0,"foo":false}}`,
				`{"type":"response.create","response":{"service_tier":"flex","metadata":{"foo":false}}}`,
				`{"type":"response.create","service_tier":"flex","response":{"foo":false}}`,
			} {
				forwarded, err := state.process([]byte(frame), true)
				require.NoError(t, err)
				if mode == "disabled" {
					require.JSONEq(t, strings.ReplaceAll(frame, `"service_tier":"flex",`, ""), string(forwarded))
				} else {
					require.Equal(t, frame, string(forwarded))
				}
				require.Empty(t, info.UpstreamServiceTier)
			}
		})
	}
}

func TestRealtimeFastBeforeFinalTier(t *testing.T) {
	for _, tc := range []struct {
		name  string
		allow bool
		final string
		want  int
	}{
		{"provisional default", true, "", 20},
		{"confirmed downgrade", true, "default", 10},
		{"blocked fast", false, "", 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info, reservations := newTestRealtimeInfo(t)
			info.UpstreamModelName = "gpt-6-astra"
			info.ChannelOtherSettings.AllowServiceTier = tc.allow
			state := newRealtimeState(info)
			_, err := state.process([]byte(`{"type":"response.create","service_tier":"fast"}`), true)
			require.NoError(t, err)
			_, err = state.process([]byte(`{"type":"response.created","response":{"id":"r","service_tier":"default"}}`), false)
			require.NoError(t, err)
			_, err = state.process([]byte(`{"type":"response.done","response":{"id":"r","service_tier":"`+tc.final+`","usage":{"total_tokens":10,"input_tokens":10,"input_token_details":{"text_tokens":10}}}}`), false)
			require.NoError(t, err)
			require.Equal(t, []int{tc.want}, reservations.targets)
		})
	}
}

func TestRealtimeSessionFastAfterInitialStandard(t *testing.T) {
	info, reservations := newTestRealtimeInfo(t)
	info.UpstreamModelName = "gpt-6-astra"
	info.ChannelOtherSettings.AllowServiceTier = true
	state := newRealtimeState(info)
	process := realtimeTestProcessor(t, state)
	const done = `{"type":"response.done","response":{"usage":{"total_tokens":10,"input_tokens":10,"input_token_details":{"text_tokens":10}}}}`
	process(`{"type":"session.created","session":{"service_tier":"standard"}}`, false)
	process(`{"type":"session.update","session":{"service_tier":"fast"}}`, true)
	process(`{"type":"session.updated","session":{}}`, false)
	process(done, false)
	process(`{"type":"session.updated","session":{"service_tier":"standard"}}`, false)
	process(done, false)
	process(`{"type":"session.update","session":{"service_tier":"premium"}}`, true)
	process(`{"type":"session.updated","session":{}}`, false)
	process(done, false)
	require.Equal(t, []int{20, 30, 60}, reservations.targets)
}

func TestRealtimeFallbackByResponseID(t *testing.T) {
	info, reservations := newTestRealtimeInfo(t)
	info.ChannelOtherSettings.AllowServiceTier = true
	state := newRealtimeState(info)
	process := realtimeTestProcessor(t, state)
	const usage = `"usage":{"total_tokens":10,"input_tokens":10,"input_token_details":{"text_tokens":10}}`
	process(`{"type":"session.update","session":{"service_tier":"premium"}}`, true)
	process(`{"type":"response.done","response":{`+usage+`}}`, false)
	process(`{"type":"response.create","response":{"service_tier":"flex"}}`, true)
	process(`{"type":"response.create","response":{"service_tier":"premium"}}`, true)
	process(`{"type":"response.created","response":{"id":"a"}}`, false)
	process(`{"type":"response.created","response":{"id":"b"}}`, false)
	process(`{"type":"response.done","response":{"id":"b","service_tier":"default",`+usage+`}}`, false)
	process(`{"type":"response.done","response":{"id":"a",`+usage+`}}`, false)
	process(`{"type":"response.create","service_tier":"flex"}`, true)
	process(`{"type":"response.done","response":{`+usage+`}}`, false)
	require.Equal(t, []int{30, 40, 45, 50}, reservations.targets)
	require.Empty(t, state.active)
}

func TestRealtimeUnrelatedErrorKeepsPendingResponse(t *testing.T) {
	const paid = `{"type":"response.create","event_id":"paid","response":{"service_tier":"premium"}}`
	for _, tc := range []struct {
		name, create, failure string
	}{
		{"session update", paid, `{"type":"error","event_id":"server","error":{"event_id":"other"}}`},
		{"server ID only", paid, `{"type":"error","event_id":"paid","error":{"message":"unrelated"}}`},
		{"missing IDs", `{"type":"response.create","response":{"service_tier":"premium"}}`, `{"type":"error","error":{}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info, hold := newTestRealtimeInfo(t)
			info.ChannelOtherSettings.AllowServiceTier = true
			state := newRealtimeState(info)
			process := realtimeTestProcessor(t, state)
			process(`{"type":"session.update","event_id":"other","session":{}}`, true)
			process(tc.create, true)
			process(tc.failure, false)
			process(`{"type":"response.created","response":{"id":"r"}}`, false)
			process(`{"type":"response.done","response":{"id":"r","usage":{"input_tokens":10}}}`, false)
			require.Equal(t, []int{30}, hold.targets)
		})
	}
}

func TestRealtimeErrorRemovesOnlyMatchingPendingCreate(t *testing.T) {
	info, hold := newTestRealtimeInfo(t)
	info.ChannelOtherSettings.AllowServiceTier = true
	state := newRealtimeState(info)
	process := realtimeTestProcessor(t, state)
	process(`{"type":"response.create","event_id":"paid","response":{"service_tier":"premium"}}`, true)
	process(`{"type":"session.update","session":{"instructions":"keep me"}}`, true)
	process(`{"type":"response.create","event_id":"failed"}`, true)
	process(`{"type":"response.create","event_id":"last","response":{"service_tier":"flex"}}`, true)
	process(`{"type":"error","event_id":"paid","error":{"event_id":"failed"}}`, false)
	process(`{"type":"response.created","response":{"id":"a"}}`, false)
	process(`{"type":"error","error":{"event_id":"paid"}}`, false)
	process(`{"type":"response.done","response":{"id":"a","usage":{"input_tokens":10}}}`, false)
	process(`{"type":"response.created","response":{"id":"b"}}`, false)
	process(`{"type":"response.done","response":{"id":"b","usage":{"input_tokens":10}}}`, false)
	require.Equal(t, []int{30, 35}, hold.targets)
	require.Empty(t, state.pending)
	require.NoError(t, state.flushLocal())
	require.NoError(t, state.flushLocal())
	n := service.CountTextToken("keep me", info.UpstreamModelName)
	require.Positive(t, n)
	require.Equal(t, 20+n, state.billing.InputTokens)
	require.Equal(t, []int{30, 35, 35 + n}, hold.targets)
}

func TestRealtimeDoneUsageFallback(t *testing.T) {
	n := service.CountTextToken("hello world", "realtime")
	require.Positive(t, n)
	for _, tc := range []struct {
		name, usage   string
		input, output int
	}{
		{"empty", `{}`, 0, n},
		{"null", `null`, 0, n},
		{"incomplete zero", `{"input_tokens":0}`, 0, n},
		{"null counts", `{"input_tokens":null,"output_tokens":null,"total_tokens":null}`, 0, n},
		{"total without breakdown", `{"total_tokens":12}`, 0, n},
		{"non-billable details", `{"input_token_details":{"cached_tokens":5},"output_token_details":{"reasoning_tokens":7}}`, 0, n},
		{"input only", `{"input_tokens":10}`, 10, 0},
		{"output only", `{"output_tokens":7}`, 0, 7},
		{"input details only", `{"input_token_details":{"audio_tokens":3,"image_tokens":2}}`, 5, 0},
		{"output details only", `{"output_token_details":{"text_tokens":7}}`, 0, 7},
		{"explicit zero", `{"input_tokens":0,"output_tokens":0,"total_tokens":0}`, 0, 0},
		{"zero total", `{"total_tokens":0}`, 0, 0},
		{"zero breakdown", `{"input_tokens":0,"output_tokens":0}`, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info, hold := newTestRealtimeInfo(t)
			info.ChannelOtherSettings.AllowServiceTier = true
			info.PriceData.AudioRatio, info.PriceData.ImageRatio = 1, 1
			state := newRealtimeState(info)
			process := realtimeTestProcessor(t, state)
			process(`{"type":"response.create","response":{"service_tier":"premium"}}`, true)
			process(`{"type":"response.created","response":{"id":"r"}}`, false)
			process(`{"type":"response.output_text.delta","response_id":"r","delta":"hello world"}`, false)
			process(`{"type":"response.done","response":{"id":"r","status":"completed","usage":`+tc.usage+`}}`, false)
			require.Equal(t, tc.input+tc.output, state.billing.TotalTokens)
			require.NoError(t, state.flushLocal())
			require.Equal(t, tc.input, state.billing.InputTokens)
			require.Equal(t, tc.output, state.billing.OutputTokens)
			if tc.input+tc.output == 0 {
				require.Empty(t, hold.targets)
			} else {
				require.Equal(t, []int{3 * (tc.input + tc.output*int(info.PriceData.CompletionRatio))}, hold.targets)
			}
		})
	}
}

func TestRealtimeConcurrentServiceTierUsage(t *testing.T) {
	info, reservations := newTestRealtimeInfo(t)
	info.ChannelOtherSettings.AllowServiceTier = true
	state := newRealtimeState(info)
	process := realtimeTestProcessor(t, state)
	process(`{"type":"response.create","response":{"service_tier":"flex"}}`, true)
	process(`{"type":"response.created","response":{"id":"a"}}`, false)
	process(`{"type":"response.create","response":{"service_tier":"premium"}}`, true)
	process(`{"type":"response.created","response":{"id":"b"}}`, false)
	process(`{"type":"response.audio_transcript.delta","response_id":"a","delta":"discard me"}`, false)
	process(`{"type":"response.audio_transcript.delta","response_id":"b","delta":"keep me"}`, false)
	process(`{"type":"response.done","response":{"id":"a","usage":{"total_tokens":10,"input_tokens":10,"input_token_details":{"text_tokens":10}}}}`, false)
	process(`{"type":"response.done","response":{"id":"b"}}`, false)
	n := service.CountTextToken("keep me", info.UpstreamModelName)
	require.Positive(t, n)
	require.Equal(t, 10+n, state.billing.TotalTokens)
	require.Equal(t, []int{5, 5 + n*int(ratio_setting.GetCompletionRatio(info.UpstreamModelName))*3}, reservations.targets)
}

func TestRealtimeServiceTierLocalOnClose(t *testing.T) {
	info, hold := newTestRealtimeInfo(t)
	info.ChannelOtherSettings.AllowServiceTier = true
	state := newRealtimeState(info)
	process := realtimeTestProcessor(t, state)
	for _, id := range []string{"a", "b", "c"} {
		process(`{"type":"response.create","response":{"service_tier":"premium"}}`, true)
		process(`{"type":"response.created","response":{"id":"`+id+`"}}`, false)
		process(`{"type":"response.output_text.delta","response_id":"`+id+`","delta":"estimated"}`, false)
	}
	process(`{"type":"response.done","response":{"id":"c","usage":{"input_tokens":10,"total_tokens":10}}}`, false)
	process(`{"type":"response.done","response":{"id":"b","usage":{}}}`, false)
	n := service.CountTextToken("estimated", info.UpstreamModelName)
	require.Equal(t, n, state.billing.OutputTokens)
	process(`{"type":"response.output_audio_transcript.delta","delta":"estimated"}`, false)
	process(`{"type":"conversation.item.created","item":{"type":"message","content":[{"type":"input_text","text":"estimated"}]}}`, false)
	process(`{"type":"response.create","response":{"service_tier":"premium"}}`, true)
	process(`{"type":"session.update","session":{"instructions":"estimated"}}`, true)
	require.NoError(t, state.flushLocal())
	require.NoError(t, state.flushLocal())
	require.Equal(t, 10+2*n, state.billing.InputTokens)
	require.Equal(t, 3*n, state.billing.OutputTokens)
	require.Equal(t, 30+4*n+9*n*int(ratio_setting.GetCompletionRatio(info.UpstreamModelName)), hold.targets[len(hold.targets)-1])
}

func TestRealtimeLocalUsageKeepsConfirmedTier(t *testing.T) {
	info, reservations := newTestRealtimeInfo(t)
	state := newRealtimeState(info)
	upstream := func(frame string) {
		forwarded, err := state.process([]byte(frame), false)
		require.NoError(t, err)
		require.Equal(t, frame, string(forwarded))
	}
	input := func() {
		_, err := state.process([]byte(`{"type":"session.update","session":{"instructions":"A short spoken response please"}}`), true)
		require.NoError(t, err)
	}
	upstream(`{"type":"session.created","session":{"service_tier":"premium"}}`)
	input()
	upstream(`{"type":"response.done","response":{"usage":{"total_tokens":1,"input_tokens":1,"input_token_details":{"text_tokens":1}}}}`)
	require.Equal(t, 1, state.billing.TotalTokens)
	input()
	n := service.CountTextToken("A short spoken response please", info.UpstreamModelName)
	require.Positive(t, n)
	upstream(`{"type":"response.done","response":{"service_tier":"flex"}}`)
	require.Equal(t, "premium", info.UpstreamServiceTier)
	input()
	upstream(`{"type":"session.updated","session":{"service_tier":"flex"}}`)
	require.NoError(t, state.flushLocal())
	flex := (n + 1) / 2
	require.Equal(t, []int{3, 3 + flex, 3 + flex + 3*n}, reservations.targets)
	require.Equal(t, 1+2*n, state.billing.TotalTokens)
}

func realtimeSocketPair(t *testing.T) (*websocket.Conn, *websocket.Conn) {
	t.Helper()
	accepted := make(chan *websocket.Conn, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err == nil {
			accepted <- conn
		}
	}))
	defer server.Close()
	client, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	require.NoError(t, err)
	peer := <-accepted
	t.Cleanup(func() { _ = client.Close(); _ = peer.Close() })
	for _, conn := range []*websocket.Conn{client, peer} {
		require.NoError(t, conn.SetReadDeadline(time.Now().Add(5*time.Second)))
	}
	return client, peer
}

func TestRealtimeWebSocketOnlyUpstreamPricesEachResponse(t *testing.T) {
	info, reservations := newTestRealtimeInfo(t)
	info.ChannelOtherSettings.AllowServiceTier = true
	client, clientConn := realtimeSocketPair(t)
	targetConn, upstream := realtimeSocketPair(t)
	info.ClientWs, info.TargetWs = clientConn, targetConn
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodGet, "/v1/realtime", nil)
	finished := make(chan *service.RealtimeBilling, 1)
	go func() {
		_, billing := OpenaiRealtimeHandler(ctx, info)
		finished <- billing
	}()
	receive := func(peer *websocket.Conn, frame string) {
		_, msg, err := peer.ReadMessage()
		require.NoError(t, err)
		require.Equal(t, frame, string(msg))
	}
	const request = `{"type":"session.update","session":{"service_tier":"flex","tools":[]}}`
	const usage = `"usage":{"total_tokens":10,"input_tokens":10,"input_token_details":{"text_tokens":10}}`
	for _, event := range []string{
		`{"type":"session.created","session":{"service_tier":"premium"}}`,
		`{"type":"response.done","response":{"service_tier":"default",` + usage + `}}`,
		`{"type":"session.updated","session":{"input_audio_format":"pcm16"}}`,
		`{"type":"response.done","response":{` + usage + `}}`,
		`{"type":"response.done","response":{"service_tier":"flex",` + usage + `}}`,
		`{"type":"session.updated","session":{"service_tier":"flex"}}`,
	} {
		require.NoError(t, client.WriteMessage(websocket.TextMessage, []byte(request)))
		require.NoError(t, upstream.WriteMessage(websocket.TextMessage, []byte(event)))
		receive(upstream, request)
		receive(client, event)
	}
	require.NoError(t, client.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, "")))
	select {
	case billing := <-finished:
		require.Equal(t, 30, billing.TotalTokens)
		require.Equal(t, []int{10, 40, 45}, reservations.targets)
	case <-time.After(5 * time.Second):
		t.Fatal("realtime pumps did not stop on client close")
	}
}
