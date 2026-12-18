package middleware

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/trafficcapture"
	"github.com/QuantumNous/new-api/relay"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/traffic_capture_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// trafficCaptureSettingPointer reaches the live setting through the config registry, which
// holds a pointer to it, so tests need no production-side setter.
func trafficCaptureSettingPointer(t *testing.T) *traffic_capture_setting.TrafficCaptureSetting {
	t.Helper()
	target, ok := config.GlobalConfig.Get("traffic_capture_setting").(*traffic_capture_setting.TrafficCaptureSetting)
	require.True(t, ok)
	return target
}

func useTrafficCaptureSetting(t *testing.T, mutate func(s *traffic_capture_setting.TrafficCaptureSetting)) {
	t.Helper()
	target := trafficCaptureSettingPointer(t)
	original := *target
	t.Cleanup(func() { *target = original })
	target.Enabled = true
	mutate(target)
}

type captureResult struct {
	response *httptest.ResponseRecorder
	records  []trafficcapture.Record
	// sessionDuringHandler is what the handler saw in the context, i.e. what upstream code would see.
	sessionDuringHandler *trafficcapture.Session
}

func runCapture(t *testing.T, req *http.Request, handler gin.HandlerFunc) captureResult {
	t.Helper()
	gin.SetMode(gin.TestMode)

	var result captureResult
	original := enqueueTrafficCapture
	enqueueTrafficCapture = func(rec trafficcapture.Record) bool {
		result.records = append(result.records, rec)
		return true
	}
	t.Cleanup(func() { enqueueTrafficCapture = original })

	engine := gin.New()
	engine.Use(BodyStorageCleanup())
	engine.Use(func(c *gin.Context) {
		c.Set("id", 42)
		c.Set("token_id", 7)
		c.Set("original_model", "gpt-test")
		c.Next()
	})
	engine.Use(TrafficCapture())
	engine.Any("/v1/chat/completions", func(c *gin.Context) {
		result.sessionDuringHandler, _ = common.GetContextKeyType[*trafficcapture.Session](c, constant.ContextKeyTrafficCapture)
		handler(c)
	})

	result.response = httptest.NewRecorder()
	engine.ServeHTTP(result.response, req)
	return result
}

func newChatRequest(body string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions?key=AIzaSyABCDEFGHIJKLMNWXYZ", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer sk-abcdefghijklmnop")
	return req
}

const sseBody = "data: one\n\n: PING\n\ndata: [DONE]\n\n"

func writeSSE(c *gin.Context) {
	c.Header("Content-Type", "text/event-stream")
	c.Writer.WriteHeader(http.StatusOK)
	_, _ = c.Writer.Write([]byte("data: one\n\n"))
	c.Writer.Flush()
	_, _ = c.Writer.WriteString(": PING\n\n")
	c.Writer.Flush()
	_, _ = c.Writer.WriteString("data: [DONE]\n\n")
}

func TestTrafficCaptureLeavesClientResponseAndWriterSizeIntact(t *testing.T) {
	useTrafficCaptureSetting(t, func(*traffic_capture_setting.TrafficCaptureSetting) {})
	var sizeAfterTwoWrites int
	result := runCapture(t, newChatRequest(`{"stream":true}`), func(c *gin.Context) {
		c.Header("Content-Type", "text/event-stream")
		_, _ = c.Writer.Write([]byte("data: one\n\n"))
		_, _ = c.Writer.WriteString(": PING\n\n")
		sizeAfterTwoWrites = c.Writer.Size()
		_, _ = c.Writer.WriteString("data: [DONE]\n\n")
	})

	require.Equal(t, sseBody, result.response.Body.String())
	require.Equal(t, len("data: one\n\n: PING\n\n"), sizeAfterTwoWrites, "Writer.Size must reflect the inner writer")
}

func TestTrafficCaptureKeepsFlushWorking(t *testing.T) {
	useTrafficCaptureSetting(t, func(*traffic_capture_setting.TrafficCaptureSetting) {})
	result := runCapture(t, newChatRequest(`{}`), writeSSE)

	require.True(t, result.response.Flushed)
	require.Equal(t, sseBody, result.response.Body.String())
}

func TestTrafficCaptureEnqueuesCompleteMaskedRecord(t *testing.T) {
	useTrafficCaptureSetting(t, func(*traffic_capture_setting.TrafficCaptureSetting) {})
	result := runCapture(t, newChatRequest(`{"stream":true}`), writeSSE)

	require.NotNil(t, result.sessionDuringHandler, "upstream code must find the session in the context")
	require.Len(t, result.records, 1)
	rec := result.records[0]

	require.Equal(t, 42, rec.UserId)
	require.Equal(t, 7, rec.TokenId)
	require.Equal(t, "gpt-test", rec.ModelName)
	require.False(t, rec.Failed)
	require.Equal(t, http.MethodPost, rec.Client.Method)
	require.Equal(t, http.StatusOK, rec.Client.Status)
	require.Equal(t, `{"stream":true}`, rec.Client.RequestBody.Data)
	require.Equal(t, sseBody, rec.Client.ResponseBody.Data)
	require.Equal(t, []string{"***mnop"}, rec.Client.RequestHeaders["Authorization"])
	require.Contains(t, rec.Client.Url, "key=***WXYZ")
	require.NotContains(t, rec.Client.Url, "AIzaSy")
}

func TestTrafficCaptureKeepsMaskedBodiesBeforeClientRestoration(t *testing.T) {
	useTrafficCaptureSetting(t, func(s *traffic_capture_setting.TrafficCaptureSetting) { s.CaptureUpstream = true })
	service.SetDataMaskingRootForTest(make([]byte, 32))
	t.Cleanup(func() { service.SetDataMaskingRootForTest(nil) })
	masking, err := service.NewRelayMasking(7, types.RelayFormatOpenAI)
	require.NoError(t, err)
	const phone = "138" + "00138000"
	body := `{"messages":[{"role":"user","content":"` + phone + `"}]}`
	masked, changed, err := masking.MaskRequestBody([]byte(body))
	require.NoError(t, err)
	require.True(t, changed)
	placeholder := gjson.GetBytes(masked, "messages.0.content").String()
	reply := `{"choices":[{"message":{"role":"assistant","content":"` + placeholder + `"}}]}`

	result := runCapture(t, newChatRequest(body), func(c *gin.Context) {
		common.SetContextKey(c, constant.ContextKeyTokenDataMaskingEnabled, true)
		finish := relay.RestoreClientReply(c, masking)
		_, err := common.GetBodyStorage(c)
		require.NoError(t, err)
		require.NoError(t, common.ReplaceRequestBody(c, masked))
		CaptureMaskedTraffic(c)
		session, _ := common.GetContextKeyType[*trafficcapture.Session](c, constant.ContextKeyTrafficCapture)
		attempt := session.BeginUpstreamExchange(http.MethodPost, "/chat", nil, 0, 1, 1)
		attempt.WriteRequest(masked)
		attempt.WriteResponse([]byte(reply))
		c.Header("Content-Type", "application/json")
		_, err = c.Writer.WriteString(reply)
		require.NoError(t, err)
		require.NoError(t, finish())
	})

	require.Contains(t, result.response.Body.String(), phone)
	require.Len(t, result.records, 1)
	rec := result.records[0]
	require.False(t, rec.Failed)
	require.Equal(t, string(masked), rec.Client.RequestBody.Data)
	require.Equal(t, reply, rec.Client.ResponseBody.Data)
	require.Len(t, rec.Upstream, 1)
	require.Equal(t, string(masked), rec.Upstream[0].RequestBody.Data)
	require.Equal(t, reply, rec.Upstream[0].ResponseBody.Data)
}

func TestTrafficCaptureDeepSeekTools(t *testing.T) {
	previous := common.RedisEnabled
	common.RedisEnabled = false
	t.Cleanup(func() { common.RedisEnabled = previous })
	useTrafficCaptureSetting(t, func(s *traffic_capture_setting.TrafficCaptureSetting) { s.CaptureUpstream = true })
	service.SetDataMaskingRootForTest(make([]byte, 32))
	t.Cleanup(func() { service.SetDataMaskingRootForTest(nil) })
	const phone = "138" + "00138000"
	for _, tc := range []struct {
		model, request, response string
	}{
		{constant.DeepSeekFetchModel, `{"url":"https://example.test/` + phone + `?key=secret"}`, `{"title":"page","content":"` + phone + `"}`},
		{constant.DeepSeekSearchModel, `{"query":"find ` + phone + `","need_content":false}`, `{"results":[{"title":"` + phone + `"}]}`},
	} {
		for _, masked := range []bool{false, true} {
			name := tc.model
			if masked {
				name += " masked"
			}
			t.Run(name, func(t *testing.T) {
				path := constant.DeepSeekToolPath(tc.model)
				records := observeEnqueuedTrafficCapture(t)
				engine := gin.New()
				engine.POST(path, RequestId(), BodyStorageCleanup(), TrafficCapture(), func(c *gin.Context) {
					c.Set("original_model", tc.model)
					c.Set("token_id", 7)
					common.SetContextKey(c, constant.ContextKeyTokenDataMaskingEnabled, masked)
					session, _ := common.GetContextKeyType[*trafficcapture.Session](c, constant.ContextKeyTrafficCapture)
					failed := session.BeginUpstreamExchange(http.MethodPost, path, nil, 0, 1, constant.ChannelTypeDeepSeek)
					failed.SetStatus(http.StatusTooManyRequests)
					failed.WriteResponse([]byte(`{"error":{"message":"failed for https://example.test/?key=secret"}}`))
					attempt := session.BeginUpstreamExchange(http.MethodPost, path, nil, 1, 1, constant.ChannelTypeDeepSeek)
					attempt.WriteRequest([]byte(tc.request))
					attempt.WriteResponse([]byte(tc.response))
					c.Data(http.StatusOK, gin.MIMEJSON, []byte(tc.response))
				})
				req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(tc.request))
				rec := httptest.NewRecorder()
				engine.ServeHTTP(rec, req)
				require.Equal(t, tc.response, rec.Body.String())
				require.Len(t, *records, 1)
				record := (*records)[0]
				require.Equal(t, rec.Header().Get(common.RequestIdKey), record.RequestId)
				require.Equal(t, tc.model, record.ModelName)
				require.Len(t, record.Upstream, 2)
				require.Equal(t, record.Client.RequestBody.Data, record.Upstream[1].RequestBody.Data)
				require.Equal(t, record.Client.ResponseBody.Data, record.Upstream[1].ResponseBody.Data)
				if !masked {
					require.Equal(t, tc.request, record.Client.RequestBody.Data)
					require.Equal(t, tc.response, record.Client.ResponseBody.Data)
					return
				}
				require.Contains(t, record.Upstream[0].ResponseBody.Data, "failed for")
				require.NotContains(t, record.Upstream[0].ResponseBody.Data, "secret")
				for _, body := range []trafficcapture.CapturedBody{record.Client.RequestBody, record.Client.ResponseBody} {
					require.True(t, gjson.Valid(body.Data))
					require.Contains(t, body.Data, "[~1P")
					require.NotContains(t, body.Data, phone)
					require.NotContains(t, body.Data, "secret")
				}
			})
		}
	}
}

func TestTrafficCaptureBeforeMaskingKeepsOnlyMetadata(t *testing.T) {
	useTrafficCaptureSetting(t, func(s *traffic_capture_setting.TrafficCaptureSetting) {
		s.RecordMode = traffic_capture_setting.RecordModeFailed
		s.CaptureUpstream = true
	})
	result := runCapture(t, newChatRequest(`{"input":"private"}`), func(c *gin.Context) {
		common.SetContextKey(c, constant.ContextKeyTokenDataMaskingEnabled, true)
		session, _ := common.GetContextKeyType[*trafficcapture.Session](c, constant.ContextKeyTrafficCapture)
		attempt := session.BeginUpstreamExchange(http.MethodPost, "/chat", nil, 0, 1, 1)
		attempt.WriteRequest([]byte("private"))
		attempt.WriteResponse([]byte("private"))
		attempt.SetError(errors.New("private"))
		attempt.SetStatus(http.StatusBadRequest)
		c.JSON(http.StatusBadRequest, gin.H{"error": "private"})
	})

	require.Contains(t, result.response.Body.String(), "private")
	require.Len(t, result.records, 1)
	rec := result.records[0]
	require.True(t, rec.Failed)
	require.Equal(t, http.StatusBadRequest, rec.Client.Status)
	require.Empty(t, rec.Client.RequestBody.Data)
	require.Empty(t, rec.Client.ResponseBody.Data)
	require.Len(t, rec.Upstream, 1)
	require.Equal(t, http.StatusBadRequest, rec.Upstream[0].Status)
	require.Empty(t, rec.Upstream[0].RequestBody.Data)
	require.Empty(t, rec.Upstream[0].ResponseBody.Data)
	require.Empty(t, rec.Upstream[0].Error)
}

func TestTrafficCaptureEarlyPlaygroundRejectionBeforeTokenSetup(t *testing.T) {
	useTrafficCaptureSetting(t, func(*traffic_capture_setting.TrafficCaptureSetting) {})
	previous := operation_setting.IsPlaygroundDataMaskingEnabled()
	t.Cleanup(func() { operation_setting.GetPlaygroundSetting().DataMaskingEnabled = previous })
	operation_setting.GetPlaygroundSetting().DataMaskingEnabled = true
	records := observeEnqueuedTrafficCapture(t)
	engine := gin.New()
	engine.POST("/pg/chat/completions", BodyStorageCleanup(), TrafficCapture(), func(c *gin.Context) {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "private"})
	})
	req := httptest.NewRequest(http.MethodPost, "/pg/chat/completions", strings.NewReader(`{"input":"private"}`))
	engine.ServeHTTP(httptest.NewRecorder(), req)
	require.Len(t, *records, 1)
	require.Empty(t, (*records)[0].Client.RequestBody.Data)
	require.Empty(t, (*records)[0].Client.ResponseBody.Data)
}

func TestTrafficCaptureRecordsErrorResponses(t *testing.T) {
	useTrafficCaptureSetting(t, func(*traffic_capture_setting.TrafficCaptureSetting) {})
	result := runCapture(t, newChatRequest(`{}`), func(c *gin.Context) {
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "slow down"})
	})

	require.Len(t, result.records, 1)
	require.True(t, result.records[0].Failed)
	require.Equal(t, http.StatusTooManyRequests, result.records[0].Client.Status)
	require.Contains(t, result.records[0].Client.ResponseBody.Data, "slow down")
}

func TestTrafficCaptureTreatsFailureMarkedOn200AsFailed(t *testing.T) {
	useTrafficCaptureSetting(t, func(s *traffic_capture_setting.TrafficCaptureSetting) {
		s.RecordMode = traffic_capture_setting.RecordModeFailed
	})
	result := runCapture(t, newChatRequest(`{}`), func(c *gin.Context) {
		writeSSE(c)
		common.SetContextKey(c, constant.ContextKeyRelayFailed, true)
	})

	require.Len(t, result.records, 1)
	require.True(t, result.records[0].Failed)
}

func TestTrafficCaptureFailedModeDropsSuccessfulRequests(t *testing.T) {
	useTrafficCaptureSetting(t, func(s *traffic_capture_setting.TrafficCaptureSetting) {
		s.RecordMode = traffic_capture_setting.RecordModeFailed
	})
	result := runCapture(t, newChatRequest(`{}`), writeSSE)

	require.Empty(t, result.records)
	require.Equal(t, sseBody, result.response.Body.String())
}

func TestTrafficCaptureUserAllowList(t *testing.T) {
	t.Run("user outside the list is skipped", func(t *testing.T) {
		useTrafficCaptureSetting(t, func(s *traffic_capture_setting.TrafficCaptureSetting) { s.UserIds = []int{1, 2} })
		require.Empty(t, runCapture(t, newChatRequest(`{}`), writeSSE).records)
	})
	t.Run("user inside the list is captured", func(t *testing.T) {
		useTrafficCaptureSetting(t, func(s *traffic_capture_setting.TrafficCaptureSetting) { s.UserIds = []int{42} })
		require.Len(t, runCapture(t, newChatRequest(`{}`), writeSSE).records, 1)
	})
}

func TestTrafficCaptureDisabledDoesNothing(t *testing.T) {
	useTrafficCaptureSetting(t, func(s *traffic_capture_setting.TrafficCaptureSetting) { s.Enabled = false })
	result := runCapture(t, newChatRequest(`{}`), writeSSE)

	require.Nil(t, result.sessionDuringHandler)
	require.Empty(t, result.records)
	require.Equal(t, sseBody, result.response.Body.String())
}

func TestTrafficCaptureSkipsWebsocketUpgrade(t *testing.T) {
	useTrafficCaptureSetting(t, func(*traffic_capture_setting.TrafficCaptureSetting) {})
	req := httptest.NewRequest(http.MethodGet, "/v1/chat/completions", nil)
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "websocket")

	result := runCapture(t, req, func(c *gin.Context) { c.Status(http.StatusOK) })

	require.Nil(t, result.sessionDuringHandler)
	require.Empty(t, result.records)
}

func TestTrafficCaptureDiscardedSessionIgnoresLateWrites(t *testing.T) {
	useTrafficCaptureSetting(t, func(s *traffic_capture_setting.TrafficCaptureSetting) {
		s.RecordMode = traffic_capture_setting.RecordModeFailed
	})
	result := runCapture(t, newChatRequest(`{}`), writeSSE)

	require.Empty(t, result.records)
	_, err := result.sessionDuringHandler.ClientResponseBuffer().Write([]byte("late"))
	require.NoError(t, err, "a discarded session must tolerate late writes")
	require.Empty(t, result.sessionDuringHandler.ClientResponseBuffer().Snapshot().Data)
}

func TestTrafficCaptureLeavesTheRecordOfASocketTurnToItsSession(t *testing.T) {
	useTrafficCaptureSetting(t, func(*traffic_capture_setting.TrafficCaptureSetting) {})
	session := trafficcapture.NewSession(1024, true)
	capture := &relaycommon.ResponsesSocketCapture{Session: session}
	req := newChatRequest(`{"stream":true}`)
	req = req.WithContext(relaycommon.AttachResponsesSocketTurn(req.Context(), &relaycommon.ResponsesSocketTurn{Capture: capture}))

	result := runCapture(t, req, writeSSE)

	require.Empty(t, result.records, "the socket session stores the record after it wrote the last frame")
	require.Same(t, session, result.sessionDuringHandler)
	require.NotNil(t, capture.Meta)
	require.Equal(t, 42, capture.Meta.UserId)
	require.Equal(t, http.MethodPost, capture.Client.Method)
	require.Equal(t, `{"stream":true}`, capture.Client.RequestBody.Data)
	rec := session.BuildRecord(*capture.Meta, capture.Client)
	require.Equal(t, sseBody, rec.Client.ResponseBody.Data)
}

func observeEnqueuedTrafficCapture(t *testing.T) *[]trafficcapture.Record {
	t.Helper()
	records := &[]trafficcapture.Record{}
	original := enqueueTrafficCapture
	enqueueTrafficCapture = func(rec trafficcapture.Record) bool {
		*records = append(*records, rec)
		return true
	}
	t.Cleanup(func() { enqueueTrafficCapture = original })
	return records
}

func TestTrafficCaptureSocketHandshakeRecordsARefusedHandshake(t *testing.T) {
	useTrafficCaptureSetting(t, func(*traffic_capture_setting.TrafficCaptureSetting) {})
	records := observeEnqueuedTrafficCapture(t)
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(BodyStorageCleanup(), RequestId())
	engine.GET("/v1/responses", TrafficCaptureSocketHandshake(), func(c *gin.Context) {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "invalid token"})
	})
	req := httptest.NewRequest(http.MethodGet, "/v1/responses", nil)
	req.Header.Set("Authorization", "Bearer sk-abcdefghijklmnop")
	recorder := httptest.NewRecorder()

	engine.ServeHTTP(recorder, req)

	require.Len(t, *records, 1)
	rec := (*records)[0]
	require.True(t, rec.Failed)
	require.NotEmpty(t, rec.RequestId)
	require.Equal(t, recorder.Header().Get(common.RequestIdKey), rec.RequestId)
	require.Equal(t, http.StatusUnauthorized, rec.Client.Status)
	require.Contains(t, rec.Client.ResponseBody.Data, "invalid token")
	require.Equal(t, []string{"***mnop"}, rec.Client.RequestHeaders["Authorization"])
	require.Empty(t, rec.SessionId)
}

func TestTrafficCaptureSocketHandshakeIgnoresAnUpgradedConnection(t *testing.T) {
	useTrafficCaptureSetting(t, func(*traffic_capture_setting.TrafficCaptureSetting) {})
	records := observeEnqueuedTrafficCapture(t)
	gin.SetMode(gin.TestMode)
	done := make(chan struct{})
	engine := gin.New()
	engine.Use(BodyStorageCleanup())
	engine.GET("/v1/responses", func(c *gin.Context) {
		c.Next()
		close(done)
	}, TrafficCaptureSocketHandshake(), func(c *gin.Context) {
		ws, err := (&websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}).Upgrade(c.Writer, c.Request, nil)
		if err == nil {
			_ = ws.Close()
		}
	})
	server := httptest.NewServer(engine)
	t.Cleanup(server.Close)

	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/v1/responses", nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		require.FailNow(t, "the handshake chain did not finish")
	}
	require.Empty(t, *records, "an accepted session records itself turn by turn")
}

func TestCaptureClientRequestBodyReadsOnlyLimitButReportsFullSize(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(strings.Repeat("a", 100)))

	body := captureClientRequestBody(c, 10)
	common.CleanupBodyStorage(c)

	require.Equal(t, strings.Repeat("a", 10), body.Data)
	require.EqualValues(t, 100, body.Size)
	require.True(t, body.Truncated)
}
