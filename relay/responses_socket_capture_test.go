package relay

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/pkg/trafficcapture"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/traffic_capture_setting"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// setTrafficCaptureEnabled reaches the live setting through the config registry, which holds a pointer to it.
func setTrafficCaptureEnabled(t *testing.T, enabled bool) {
	t.Helper()
	target, ok := config.GlobalConfig.Get("traffic_capture_setting").(*traffic_capture_setting.TrafficCaptureSetting)
	require.True(t, ok)
	original := *target
	t.Cleanup(func() { *target = original })
	target.Enabled = enabled
}

func captureTrafficRecords(t *testing.T) <-chan trafficcapture.Record {
	t.Helper()
	setTrafficCaptureEnabled(t, true)
	records := make(chan trafficcapture.Record, 16)
	original := enqueueTrafficCapture
	enqueueTrafficCapture = func(rec trafficcapture.Record) bool {
		records <- rec
		return true
	}
	t.Cleanup(func() { enqueueTrafficCapture = original })
	return records
}

func receiveRecord(t *testing.T, records <-chan trafficcapture.Record) trafficcapture.Record {
	t.Helper()
	select {
	case rec := <-records:
		return rec
	case <-time.After(5 * time.Second):
		require.FailNow(t, "no traffic capture record was enqueued")
		return trafficcapture.Record{}
	}
}

// newCaptureEngine serves the replayed POST /v1/responses behind the real capture middleware.
func newCaptureEngine(turn gin.HandlerFunc) *gin.Engine {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(middleware.BodyStorageCleanup(), middleware.RequestId())
	engine.Use(func(c *gin.Context) {
		c.Set("id", 42)
		c.Set("token_id", 7)
		c.Next()
	})
	engine.POST("/v1/responses", middleware.TrafficCapture(), turn)
	return engine
}

func TestResponsesSocketTurnsAreCapturedAsClientSocketFrames(t *testing.T) {
	records := captureTrafficRecords(t)
	var replies atomic.Int32
	engine := newCaptureEngine(func(c *gin.Context) {
		replyID := "resp_cap_t" + strconv.Itoa(int(replies.Add(1)))
		helper.SetEventStreamHeaders(c)
		_ = helper.StringData(c, `{"type":"response.created"}`)
		_ = helper.StringData(c, `{"type":"response.completed","response":{"id":"`+replyID+`"}}`)
		helper.Done(c)
	})
	conn := dialResponsesSocketEngine(t, engine, engine)

	first := `{"type":"response.create","model":"gpt-5","stream_id":"lane-cap","input":"first"}`
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(first)))
	firstEvents := readTurnEvents(t, conn)
	firstRecord := receiveRecord(t, records)

	second := `{"type":"response.create","model":"gpt-5","previous_response_id":"resp_cap_t1","input":[{"type":"message","role":"user","content":"second"}]}`
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(second)))
	secondEvents := readTurnEvents(t, conn)
	secondRecord := receiveRecord(t, records)

	require.NotEmpty(t, firstRecord.SessionId)
	require.Equal(t, firstRecord.SessionId, secondRecord.SessionId)
	require.NotEqual(t, firstRecord.RequestId, secondRecord.RequestId)
	require.Equal(t, 42, firstRecord.UserId)
	require.Equal(t, 7, firstRecord.TokenId)
	require.False(t, firstRecord.Failed)

	require.NotNil(t, firstRecord.ClientSocket)
	require.Equal(t, trafficcapture.MethodWebSocket, firstRecord.ClientSocket.Method)
	require.Equal(t, first, firstRecord.ClientSocket.RequestBody.Data)
	require.Contains(t, firstEvents[0], `"stream_id":"lane-cap"`)
	require.Equal(t, strings.Join(firstEvents, "\n"), firstRecord.ClientSocket.ResponseBody.Data)
	require.Equal(t, http.StatusOK, firstRecord.ClientSocket.Status)
	require.Equal(t, http.MethodPost, firstRecord.Client.Method)

	require.NotNil(t, secondRecord.ClientSocket)
	require.Equal(t, second, secondRecord.ClientSocket.RequestBody.Data)
	require.Equal(t, strings.Join(secondEvents, "\n"), secondRecord.ClientSocket.ResponseBody.Data)
	require.False(t, gjson.Get(secondRecord.Client.RequestBody.Data, "previous_response_id").Exists(), "the replay carries the expanded conversation instead")
	require.Equal(t, int64(2), gjson.Get(secondRecord.Client.RequestBody.Data, "input.#").Int())
}

func TestResponsesSocketCaptureMasksFrameReplayAndStream(t *testing.T) {
	records := captureTrafficRecords(t)
	initTestRelayMasking(t, types.RelayFormatOpenAIResponses)
	masking, err := service.NewRelayMasking(7, types.RelayFormatOpenAIResponses)
	require.NoError(t, err)
	const phone = "138" + "00138000"
	placeholder, changed, err := masking.Masker.MaskText(phone)
	require.NoError(t, err)
	require.True(t, changed)
	engine := newCaptureEngine(func(c *gin.Context) {
		common.SetContextKey(c, constant.ContextKeyTokenDataMaskingEnabled, true)
		finish := RestoreClientReply(c, masking)
		defer func() { assert.NoError(t, finish()) }()
		body, err := io.ReadAll(c.Request.Body)
		if !assert.NoError(t, err) {
			return
		}
		masked, _, err := masking.MaskRequestBody(body)
		if !assert.NoError(t, err) || !assert.NoError(t, common.ReplaceRequestBody(c, masked)) {
			return
		}
		middleware.CaptureMaskedTraffic(c)
		helper.SetEventStreamHeaders(c)
		for _, part := range []string{placeholder[:10], placeholder[10:]} {
			_ = helper.StringData(c, `{"type":"response.output_text.delta","item_id":"it1","output_index":0,"content_index":0,"delta":"`+part+`"}`)
		}
		_ = helper.StringData(c, `{"type":"response.completed","response":{"id":"resp_masked","output_text":"`+placeholder+`"}}`)
		helper.Done(c)
	})
	engine.Use(func(c *gin.Context) {
		common.SetContextKey(c, constant.ContextKeyTokenDataMaskingEnabled, true)
	})
	conn := dialResponsesSocketEngine(t, engine, engine)
	frame := `{"type":"response.create","model":"gpt-5","stream_id":"lane","input":"` + phone + `"}`
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(frame)))
	events := readTurnEvents(t, conn)
	rec := receiveRecord(t, records)

	require.Contains(t, strings.Join(events, ""), phone)
	require.NotContains(t, strings.Join(events, ""), placeholder)
	require.False(t, rec.Failed)
	require.NotNil(t, rec.ClientSocket)
	require.Equal(t, "response.create", gjson.Get(rec.ClientSocket.RequestBody.Data, "type").String())
	require.Equal(t, "lane", gjson.Get(rec.ClientSocket.ResponseBody.Data, "stream_id").String())
	for _, exchange := range []trafficcapture.Exchange{rec.Client, *rec.ClientSocket} {
		require.Contains(t, exchange.RequestBody.Data, placeholder)
		require.Contains(t, exchange.ResponseBody.Data, placeholder)
		require.NotContains(t, exchange.RequestBody.Data, phone)
		require.NotContains(t, exchange.ResponseBody.Data, phone)
	}
}

func TestResponsesSocketCaptureOmitsRejectedMaskedFramesAndEarlyErrors(t *testing.T) {
	records := captureTrafficRecords(t)
	initTestRelayMasking(t, types.RelayFormatOpenAIResponses)
	engine := newCaptureEngine(func(c *gin.Context) {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "private"})
	})
	engine.Use(func(c *gin.Context) {
		common.SetContextKey(c, constant.ContextKeyTokenDataMaskingEnabled, true)
	})
	conn := dialResponsesSocketEngine(t, engine, engine)
	for _, frame := range []string{`{"type":"bogus","input":"private"}`, `{"type":"response.create","model":"gpt-5","input":"private"}`} {
		require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(frame)))
		readTurnEvents(t, conn)
		rec := receiveRecord(t, records)
		require.True(t, rec.Failed)
		require.NotNil(t, rec.ClientSocket)
		require.GreaterOrEqual(t, rec.ClientSocket.Status, http.StatusBadRequest)
		require.Empty(t, rec.ClientSocket.RequestBody.Data)
		require.Empty(t, rec.ClientSocket.ResponseBody.Data)
		require.Empty(t, rec.Client.RequestBody.Data)
		require.Empty(t, rec.Client.ResponseBody.Data)
	}
}

func TestResponsesSocketCaptureRecordsTheErrorFrameTheClientReceived(t *testing.T) {
	tests := []struct {
		name       string
		turn       gin.HandlerFunc
		wantStatus int
	}{
		{
			name: "an error response",
			turn: func(c *gin.Context) {
				c.JSON(http.StatusServiceUnavailable, gin.H{"error": gin.H{"message": "no channel", "type": "server_error"}})
			},
			wantStatus: http.StatusServiceUnavailable,
		},
		{
			name: "a stream that ends without a final event",
			turn: func(c *gin.Context) {
				helper.SetEventStreamHeaders(c)
				_ = helper.StringData(c, `{"type":"response.created"}`)
			},
			wantStatus: http.StatusBadGateway,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			records := captureTrafficRecords(t)
			engine := newCaptureEngine(tc.turn)
			conn := dialResponsesSocketEngine(t, engine, engine)

			require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"gpt-5","input":"hi"}`)))
			events := readTurnEvents(t, conn)
			rec := receiveRecord(t, records)

			require.True(t, rec.Failed)
			require.NotNil(t, rec.ClientSocket)
			require.Equal(t, tc.wantStatus, rec.ClientSocket.Status)
			require.Equal(t, "error", gjson.Get(events[len(events)-1], "type").String())
			require.Equal(t, strings.Join(events, "\n"), rec.ClientSocket.ResponseBody.Data)
		})
	}
}

func TestResponsesSocketCaptureRecordsRejectedFramesOnTheirOwn(t *testing.T) {
	records := captureTrafficRecords(t)
	engine := newCaptureEngine(func(c *gin.Context) {
		t.Error("a rejected frame must not be replayed")
	})
	conn := dialResponsesSocketEngine(t, engine, engine)

	frame := `{"type":"bogus","model":"gpt-x"}`
	require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(frame)))
	events := readTurnEvents(t, conn)
	rec := receiveRecord(t, records)

	require.Equal(t, frame, rec.ClientSocket.RequestBody.Data)
	require.Equal(t, strings.Join(events, "\n"), rec.ClientSocket.ResponseBody.Data)
	require.Equal(t, http.StatusBadRequest, rec.ClientSocket.Status)
	require.Equal(t, http.StatusBadRequest, rec.StatusCode())
	require.Empty(t, rec.Client.Method, "no replayed request exists for a rejected frame")
	require.True(t, rec.Failed)
	require.Equal(t, "gpt-x", rec.ModelName)
	require.Equal(t, 42, rec.UserId)
	require.NotEmpty(t, rec.SessionId)
	require.NotEmpty(t, rec.RequestId)
	require.NotEqual(t, rec.SessionId, rec.RequestId)

	require.NoError(t, conn.WriteMessage(websocket.BinaryMessage, []byte{0xff, 0xfe}))
	readTurnEvents(t, conn)
	binaryRec := receiveRecord(t, records)
	require.Equal(t, trafficcapture.EncodingBase64, binaryRec.ClientSocket.RequestBody.Encoding)
	require.Equal(t, rec.SessionId, binaryRec.SessionId)
	require.NotEqual(t, rec.RequestId, binaryRec.RequestId)
}

func TestBeginTurnCaptureFollowsTheCaptureSetting(t *testing.T) {
	session := &responsesSocketSession{handshake: httptest.NewRequest(http.MethodGet, "/v1/responses", nil)}

	setTrafficCaptureEnabled(t, false)
	require.Nil(t, session.beginTurnCapture([]byte("frame")))

	setTrafficCaptureEnabled(t, true)
	capture := session.beginTurnCapture([]byte("frame"))
	require.NotNil(t, capture)
	require.NotNil(t, capture.Socket)
	capture.Session.Discard()
}
