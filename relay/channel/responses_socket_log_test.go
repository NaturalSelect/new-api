package channel

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestDoResponsesSocketRequestRecordsTheWebSocketAndHowTheTurnContinued(t *testing.T) {
	newTurn := func() *relaycommon.ResponsesSocketTurn {
		return &relaycommon.ResponsesSocketTurn{Upstream: relaycommon.NewResponsesUpstreamSocket()}
	}
	holdsResponse := &relaycommon.ResponsesSocketContinuation{PreviousResponseID: "resp_1", NewInput: []byte(secondTurnNew)}

	t.Run("a first turn goes over the websocket and continues nothing", func(t *testing.T) {
		upstream := newFakeResponsesSocketUpstream(t, `{"type":"response.created"}`, `{"type":"response.completed","response":{"id":"resp_1"}}`)
		turn := newTurn()
		defer turn.Upstream.Close()

		_, info := runResponsesSocketTurnForInfo(t, &fakeResponsesSocketAdaptor{url: upstream.url()}, turn, 7, firstTurnBody)

		require.True(t, info.UpstreamWebSocket)
		require.Empty(t, info.UpstreamContinuation)
	})

	t.Run("a turn the connection holds goes upstream as only the new input", func(t *testing.T) {
		upstream := newFakeResponsesSocketUpstream(t, `{"type":"response.created"}`, `{"type":"response.completed","response":{"id":"resp_1"}}`)
		turn := newTurn()
		defer turn.Upstream.Close()
		adaptor := &fakeResponsesSocketAdaptor{url: upstream.url()}

		runResponsesSocketTurn(t, adaptor, turn, 7, firstTurnBody)
		turn.Continuation = holdsResponse
		_, info := runResponsesSocketTurnForInfo(t, adaptor, turn, 7, secondTurnBody)

		require.True(t, info.UpstreamWebSocket)
		require.Equal(t, relaycommon.UpstreamContinuationIncremental, info.UpstreamContinuation)
	})

	t.Run("a turn on another channel goes upstream with the full input", func(t *testing.T) {
		upstream := newFakeResponsesSocketUpstream(t, `{"type":"response.created"}`, `{"type":"response.completed","response":{"id":"resp_1"}}`)
		turn := newTurn()
		defer turn.Upstream.Close()
		adaptor := &fakeResponsesSocketAdaptor{url: upstream.url()}

		runResponsesSocketTurn(t, adaptor, turn, 7, firstTurnBody)
		turn.Continuation = holdsResponse
		_, info := runResponsesSocketTurnForInfo(t, adaptor, turn, 8, secondTurnBody)

		require.Equal(t, relaycommon.UpstreamContinuationFull, info.UpstreamContinuation)
	})

	t.Run("a refused incremental frame is recorded as the full input it was resent with", func(t *testing.T) {
		upstream := newFakeResponsesSocketUpstream(t)
		upstream.setReplyFor(func(frame []byte) []string {
			if gjson.GetBytes(frame, "previous_response_id").Exists() {
				return []string{`{"type":"error","status":` + strconv.Itoa(http.StatusNotFound) + `,"error":{"code":"previous_response_not_found","message":"unknown response"}}`}
			}
			return []string{`{"type":"response.created"}`, `{"type":"response.completed","response":{"id":"resp_1"}}`}
		})
		turn := newTurn()
		defer turn.Upstream.Close()
		adaptor := &fakeResponsesSocketAdaptor{url: upstream.url()}

		runResponsesSocketTurn(t, adaptor, turn, 7, firstTurnBody)
		turn.Continuation = holdsResponse
		_, info := runResponsesSocketTurnForInfo(t, adaptor, turn, 7, secondTurnBody)

		require.True(t, info.UpstreamWebSocket)
		require.Equal(t, relaycommon.UpstreamContinuationFull, info.UpstreamContinuation)
	})

	t.Run("a turn sent over HTTP after the dial failed records no websocket", func(t *testing.T) {
		plainHTTP := httptest.NewServer(http.NotFoundHandler())
		defer plainHTTP.Close()
		turn := newTurn()
		defer turn.Upstream.Close()
		c, info := newResponsesSocketTestContext(t)

		_, served, err := DoResponsesSocketRequest(&fakeResponsesSocketAdaptor{url: plainHTTP.URL}, c, info, turn, nil)

		require.NoError(t, err)
		require.False(t, served)
		require.False(t, info.UpstreamWebSocket)
	})
}
