package trafficcapture

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func setInflightBudget(t *testing.T, budget int64) {
	t.Helper()
	previous := inflightBudgetBytes
	inflightBudgetBytes = budget
	t.Cleanup(func() { inflightBudgetBytes = previous })
}

func TestBoundedBufferTruncatesButKeepsCountingSize(t *testing.T) {
	buf := NewBoundedBuffer(time.Now(), 10)
	defer buf.Release()

	n, err := buf.Write([]byte("0123456789abcdef"))
	require.NoError(t, err)
	require.Equal(t, 16, n)
	_, _ = buf.Write([]byte("more"))

	body := buf.Snapshot()
	require.Equal(t, "0123456789", body.Data)
	require.EqualValues(t, 20, body.Size)
	require.True(t, body.Truncated)
	require.Equal(t, EncodingText, body.Encoding)
}

func TestCaptureUnreadBodyOnlyReadsUntilTruncationWhenEnabled(t *testing.T) {
	source := strings.NewReader("abcdefghij")
	body := io.NopCloser(source)
	CaptureUnreadBody(body)
	require.Equal(t, 10, source.Len())

	buf := NewBoundedBuffer(time.Now(), 4)
	defer buf.Release()
	CaptureUnreadBody(TeeReadCloser(body, buf))
	require.Equal(t, 5, source.Len())
	captured := buf.Snapshot()
	require.Equal(t, "abcd", captured.Data)
	require.True(t, captured.Truncated)
}

func TestBoundedBufferUntruncatedKeepsEverything(t *testing.T) {
	buf := NewBoundedBuffer(time.Now(), 1024)
	defer buf.Release()
	_, _ = buf.Write([]byte("data: a\n\n"))
	_, _ = buf.Write([]byte(": PING\n\n"))

	body := buf.Snapshot()
	require.Equal(t, "data: a\n\n: PING\n\n", body.Data)
	require.False(t, body.Truncated)
	require.EqualValues(t, len(body.Data), body.Size)
	require.GreaterOrEqual(t, body.LastByteMs, body.FirstByteMs)
}

func TestBoundedBufferEncodingChoice(t *testing.T) {
	t.Run("valid utf8 stays text", func(t *testing.T) {
		buf := NewBoundedBuffer(time.Now(), 1024)
		defer buf.Release()
		_, _ = buf.Write([]byte("你好"))
		require.Equal(t, CapturedBody{Encoding: EncodingText, Data: "你好", Size: 6}, withoutTiming(buf.Snapshot()))
	})
	t.Run("binary becomes base64", func(t *testing.T) {
		buf := NewBoundedBuffer(time.Now(), 1024)
		defer buf.Release()
		_, _ = buf.Write([]byte{0xff, 0xfe, 0x00, 0x01})
		body := buf.Snapshot()
		require.Equal(t, EncodingBase64, body.Encoding)
		require.Equal(t, "//4AAQ==", body.Data)
	})
	t.Run("truncation inside a multibyte rune stays text", func(t *testing.T) {
		buf := NewBoundedBuffer(time.Now(), 4)
		defer buf.Release()
		_, _ = buf.Write([]byte("你好"))
		body := buf.Snapshot()
		require.Equal(t, EncodingText, body.Encoding)
		require.Equal(t, "你", body.Data)
		require.True(t, body.Truncated)
	})
	t.Run("empty body is empty text", func(t *testing.T) {
		buf := NewBoundedBuffer(time.Now(), 1024)
		defer buf.Release()
		require.Equal(t, CapturedBody{Encoding: EncodingText}, buf.Snapshot())
	})
}

func withoutTiming(b CapturedBody) CapturedBody {
	b.FirstByteMs, b.LastByteMs = 0, 0
	return b
}

func TestInflightBudgetExhaustionTruncatesAndReleaseRestores(t *testing.T) {
	setInflightBudget(t, 8)
	startingInflight := inflightBytes.Load()

	first := NewBoundedBuffer(time.Now(), 1024)
	_, _ = first.Write([]byte("12345"))
	second := NewBoundedBuffer(time.Now(), 1024)
	_, _ = second.Write([]byte("abcdef"))

	require.Equal(t, "12345", first.Snapshot().Data)
	secondBody := second.Snapshot()
	require.Equal(t, "abc", secondBody.Data)
	require.True(t, secondBody.Truncated)
	require.EqualValues(t, 6, secondBody.Size)

	first.Release()
	second.Release()
	require.Equal(t, startingInflight, inflightBytes.Load())

	third := NewBoundedBuffer(time.Now(), 1024)
	defer third.Release()
	_, _ = third.Write([]byte("12345678"))
	require.False(t, third.Snapshot().Truncated)
}

func TestBoundedBufferIgnoresWritesAfterRelease(t *testing.T) {
	buf := NewBoundedBuffer(time.Now(), 1024)
	_, _ = buf.Write([]byte("abc"))
	buf.Release()
	buf.Release()
	n, err := buf.Write([]byte("late"))
	require.NoError(t, err)
	require.Equal(t, 4, n)
	require.Empty(t, buf.Snapshot().Data)
}

func TestReadBodyReportsRealSizeWhenOnlyPrefixIsRead(t *testing.T) {
	body := ReadBody(strings.NewReader("abcdefghij"), 100, 4)
	require.Equal(t, "abcd", body.Data)
	require.EqualValues(t, 100, body.Size)
	require.True(t, body.Truncated)

	whole := ReadBody(strings.NewReader("abc"), 3, 1024)
	require.Equal(t, "abc", whole.Data)
	require.False(t, whole.Truncated)
}

func TestTeeReadCloserCopiesReadsAndPassesClose(t *testing.T) {
	closed := false
	source := &closeSpy{Reader: strings.NewReader("payload"), onClose: func() { closed = true }}
	buf := NewBoundedBuffer(time.Now(), 1024)
	defer buf.Release()

	tee := TeeReadCloser(source, buf)
	got, err := io.ReadAll(tee)
	require.NoError(t, err)
	require.Equal(t, "payload", string(got))
	require.Equal(t, "payload", buf.Snapshot().Data)

	require.NoError(t, tee.Close())
	require.True(t, closed)
}

type closeSpy struct {
	io.Reader
	onClose func()
}

func (c *closeSpy) Close() error {
	c.onClose()
	return nil
}

func TestMaskHeaders(t *testing.T) {
	headers := http.Header{}
	headers.Set("Authorization", "Bearer sk-abcdefghijklmnop")
	headers.Set("X-Api-Key", "short")
	headers.Set("X-Goog-Api-Key", "AIzaSyABCDEFGHIJKLMN")
	headers.Set("X-Custom-Secret", "supersecretvalue1234")
	headers.Set("X-Auth-Token", "tok_1234567890abcdef")
	headers.Set("Content-Type", "application/json")
	headers.Set("X-Ratelimit-Remaining-Tokens", "999")
	headers.Add("Set-Cookie", "session=abcdefghijklmnop")

	masked := MaskHeaders(headers)

	require.Equal(t, []string{"***mnop"}, masked["Authorization"])
	require.Equal(t, []string{"***"}, masked["X-Api-Key"])
	require.Equal(t, []string{"***KLMN"}, masked["X-Goog-Api-Key"])
	require.Equal(t, []string{"***1234"}, masked["X-Custom-Secret"])
	require.Equal(t, []string{"***cdef"}, masked["X-Auth-Token"])
	require.Equal(t, []string{"***mnop"}, masked["Set-Cookie"])
	require.Equal(t, []string{"application/json"}, masked["Content-Type"])
	require.Equal(t, []string{"999"}, masked["X-Ratelimit-Remaining-Tokens"])
	require.Equal(t, "Bearer sk-abcdefghijklmnop", headers.Get("Authorization"), "input must not be mutated")
}

func TestMaskURL(t *testing.T) {
	parse := func(raw string) *url.URL {
		u, err := url.Parse(raw)
		require.NoError(t, err)
		return u
	}

	require.Equal(t,
		"https://example.com/v1beta/models/x:streamGenerateContent?alt=sse&key=***WXYZ",
		MaskURL(parse("https://example.com/v1beta/models/x:streamGenerateContent?alt=sse&key=AIzaSyABCDEFGHIJKLMNWXYZ")),
	)
	require.Equal(t,
		"https://example.com/p?access_token=***&other=1",
		MaskURL(parse("https://example.com/p?access_token=short&other=1")),
	)
	require.Equal(t, "https://example.com/plain?a=1", MaskURL(parse("https://example.com/plain?a=1")))
	require.Equal(t, "", MaskURL(nil))
}

func TestCaptureCredentialNames(t *testing.T) {
	headers := http.Header{}
	headers.Set("X-Session-Id", "short")
	require.Equal(t, []string{"***"}, MaskHeaders(headers)["X-Session-Id"])
	const raw = "https://example.org/a?X-Amz-Signature=abc&X-Amz-Credential=def&refresh%5Ftoken=xyz&sig=val&format=text"
	require.Equal(t, "https://example.org/a?X-Amz-Signature=***&X-Amz-Credential=***&refresh%5Ftoken=***&sig=***&format=text", MaskRawURL(raw))
}

func TestMaskRawURL(t *testing.T) {
	require.Equal(t,
		"wss://example.com/v1/responses?api-version=1&key=***WXYZ&authorization=***cdef",
		MaskRawURL("wss://example.com/v1/responses?api-version=1&key=AIzaSyABCDEFGHIJKLMNWXYZ&authorization=hmac-1234567890abcdef"),
	)
	require.Equal(t, "://bad-url", MaskRawURL("://bad-url?key=secret-value"))
	require.Equal(t, "", MaskRawURL(""))
}

func TestCodecRoundTrip(t *testing.T) {
	original := Record{
		Version:    RecordVersion,
		RequestId:  "20260101000000000000abcd",
		UserId:     7,
		ModelName:  "gpt-test",
		Failed:     true,
		DurationMs: 1234,
		Client: Exchange{
			Method:         "POST",
			Url:            "/v1/chat/completions",
			RequestHeaders: map[string][]string{"Content-Type": {"application/json"}},
			RequestBody:    CapturedBody{Encoding: EncodingText, Data: `{"stream":true}`, Size: 15},
			Status:         200,
			ResponseBody:   CapturedBody{Encoding: EncodingText, Data: strings.Repeat("data: x\n\n", 500), Size: 4500},
		},
		Upstream: []UpstreamAttempt{{
			RetryIndex: 1, ChannelId: 3, ChannelType: 1, Error: "boom",
			Exchange: Exchange{Method: "POST", Status: 502},
		}},
	}

	payload, rawSize, err := Encode(original)
	require.NoError(t, err)
	require.Greater(t, rawSize, int64(len(payload)), "repetitive SSE should compress")

	decoded, err := Decode(payload)
	require.NoError(t, err)
	require.Equal(t, original, decoded)
}

func TestDecodeRejectsGarbage(t *testing.T) {
	_, err := Decode([]byte("not zstd"))
	require.Error(t, err)
}

func TestSessionRecordsUpstreamAttemptsAndMasksSecrets(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Set-Cookie", "upstream-session-0123456789")
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer upstream.Close()

	session := NewSession(1024, true)
	req, err := http.NewRequest(http.MethodPost, upstream.URL+"/v1/chat?key=AIzaSyABCDEFGHIJKLMNWXYZ", bytes.NewReader([]byte(`{}`)))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer sk-abcdefghijklmnop")

	recorder := session.BeginUpstream(req, 2, 11, 1)
	resp, err := http.DefaultClient.Do(req)
	recorder.Finish(resp, err)
	require.NoError(t, err)
	_, err = io.Copy(io.Discard, resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())

	_, _ = session.ClientResponseBuffer().Write([]byte("client-bytes"))
	rec := session.BuildRecord(RecordMeta{RequestId: "rid", UserId: 5}, ClientInput{Method: "POST", Status: 200})

	require.Equal(t, "client-bytes", rec.Client.ResponseBody.Data)
	require.Len(t, rec.Upstream, 1)
	attempt := rec.Upstream[0]
	require.Equal(t, 2, attempt.RetryIndex)
	require.Equal(t, 11, attempt.ChannelId)
	require.Equal(t, 200, attempt.Status)
	require.Equal(t, []string{"***mnop"}, attempt.RequestHeaders["Authorization"])
	require.Contains(t, attempt.Url, "key=***WXYZ")
	require.NotContains(t, attempt.Url, "AIzaSy")
	require.Equal(t, "{}", attempt.RequestBody.Data)
	require.Equal(t, "data: [DONE]\n\n", attempt.ResponseBody.Data)
	require.Equal(t, []string{"***6789"}, attempt.ResponseHeaders["Set-Cookie"])
}

func TestSessionRecordsTransportError(t *testing.T) {
	session := NewSession(1024, true)
	req, err := http.NewRequest(http.MethodGet, "http://127.0.0.1:1/unreachable", nil)
	require.NoError(t, err)

	recorder := session.BeginUpstream(req, 0, 1, 1)
	resp, doErr := http.DefaultClient.Do(req)
	recorder.Finish(resp, doErr)
	require.Error(t, doErr)

	rec := session.BuildRecord(RecordMeta{}, ClientInput{})
	require.Len(t, rec.Upstream, 1)
	require.NotEmpty(t, rec.Upstream[0].Error)
	require.Zero(t, rec.Upstream[0].Status)
}

func TestSessionWithUpstreamCaptureDisabledAndNilRecorderAreNoOps(t *testing.T) {
	req, err := http.NewRequest(http.MethodPost, "http://example.com", bytes.NewReader([]byte("x")))
	require.NoError(t, err)

	session := NewSession(1024, false)
	recorder := session.BeginUpstream(req, 0, 1, 1)
	require.Nil(t, recorder)
	_, wrapped := req.Body.(*teeReadCloser)
	require.False(t, wrapped, "request body must be left untouched when upstream capture is off")
	recorder.Finish(nil, nil)

	require.Empty(t, session.BuildRecord(RecordMeta{}, ClientInput{}).Upstream)
}

func TestSessionReleaseReturnsInflightBudget(t *testing.T) {
	startingInflight := inflightBytes.Load()

	built := NewSession(1024, true)
	_, _ = built.ClientResponseBuffer().Write([]byte("hello"))
	require.Greater(t, inflightBytes.Load(), startingInflight)
	built.BuildRecord(RecordMeta{}, ClientInput{})
	require.Equal(t, startingInflight, inflightBytes.Load())

	discarded := NewSession(1024, true)
	_, _ = discarded.ClientResponseBuffer().Write([]byte("hello"))
	discarded.Discard()
	require.Equal(t, startingInflight, inflightBytes.Load())
}

func TestSessionBeginUpstreamExchangeRecordsFramesAndMasksSecrets(t *testing.T) {
	startingInflight := inflightBytes.Load()
	session := NewSession(1024, true)

	reqHeaders := http.Header{"Authorization": {"Bearer sk-abcdefghijklmnop"}, "OpenAI-Beta": {"responses=v1"}}
	respHeaders := http.Header{"Upgrade": {"websocket"}, "Set-Cookie": {"sid=0123456789abcdef"}}

	recorder := session.BeginUpstreamExchange(MethodWebSocket, "wss://api.example.com/v1/responses?key=AIzaSyABCDEFGHIJKLMNWXYZ", reqHeaders, 1, 9, 2)
	recorder.WriteRequest([]byte(`{"type":"response.create","model":"gpt-5"}`))
	recorder.SetResponseHeaders(respHeaders)
	recorder.SetStatus(http.StatusOK)
	recorder.WriteResponseFrame([]byte(`{"type":"response.created"}`))
	recorder.WriteResponseFrame([]byte(`{"type":"response.completed"}`))

	rec := session.BuildRecord(RecordMeta{RequestId: "ws-rid"}, ClientInput{Method: http.MethodPost, Status: http.StatusOK})
	require.Equal(t, startingInflight, inflightBytes.Load())
	require.Len(t, rec.Upstream, 1)

	attempt := rec.Upstream[0]
	require.Equal(t, MethodWebSocket, attempt.Method)
	require.Equal(t, "wss://api.example.com/v1/responses?key=***WXYZ", attempt.Url)
	require.Equal(t, 1, attempt.RetryIndex)
	require.Equal(t, 9, attempt.ChannelId)
	require.Equal(t, 2, attempt.ChannelType)
	require.Equal(t, http.StatusOK, attempt.Status)
	require.Empty(t, attempt.Error)
	require.Equal(t, []string{"***mnop"}, attempt.RequestHeaders["Authorization"])
	require.Equal(t, []string{"responses=v1"}, attempt.RequestHeaders["OpenAI-Beta"])
	require.Equal(t, []string{"websocket"}, attempt.ResponseHeaders["Upgrade"])
	require.Equal(t, []string{"***cdef"}, attempt.ResponseHeaders["Set-Cookie"])
	require.Equal(t, `{"type":"response.create","model":"gpt-5"}`, attempt.RequestBody.Data)
	require.Equal(t, "{\"type\":\"response.created\"}\n{\"type\":\"response.completed\"}", attempt.ResponseBody.Data)
}

func TestBoundedBufferWriteFrameSeparatesFramesWithNewlines(t *testing.T) {
	buf := NewBoundedBuffer(time.Now(), 1024)
	defer buf.Release()

	buf.WriteFrame(nil)
	buf.WriteFrame([]byte("a"))
	buf.WriteFrame([]byte("b"))
	buf.WriteFrame([]byte("c"))

	body := buf.Snapshot()
	require.Equal(t, "a\nb\nc", body.Data)
	require.Equal(t, int64(5), body.Size)
}

func TestSessionBuildRecordKeepsClientSocketFramesAndSessionId(t *testing.T) {
	startingInflight := inflightBytes.Load()
	session := NewSession(1024, false)

	socketURL, err := url.Parse("https://gw.example.com/v1/responses?key=AIzaSyABCDEFGHIJKLMNWXYZ")
	require.NoError(t, err)
	header := http.Header{"Authorization": {"Bearer sk-abcdefghijklmnop"}}
	recorder := session.BeginClientSocket(socketURL, header, []byte(`{"type":"response.create","previous_response_id":"resp_1"}`))
	recorder.WriteFrame([]byte(`{"type":"response.created","stream_id":"s1"}`))
	recorder.WriteFrame([]byte(`{"type":"response.completed","stream_id":"s1"}`))
	recorder.SetStatus(http.StatusOK)

	rec := session.BuildRecord(RecordMeta{RequestId: "turn-rid", SessionId: "handshake-rid"}, ClientInput{Method: http.MethodPost, Status: http.StatusOK})
	require.Equal(t, startingInflight, inflightBytes.Load())
	require.Equal(t, "handshake-rid", rec.SessionId)
	require.NotNil(t, rec.ClientSocket)
	require.Equal(t, MethodWebSocket, rec.ClientSocket.Method)
	require.Equal(t, "https://gw.example.com/v1/responses?key=***WXYZ", rec.ClientSocket.Url)
	require.Equal(t, []string{"***mnop"}, rec.ClientSocket.RequestHeaders["Authorization"])
	require.Equal(t, `{"type":"response.create","previous_response_id":"resp_1"}`, rec.ClientSocket.RequestBody.Data)
	require.Equal(t, http.StatusOK, rec.ClientSocket.Status)
	require.Equal(t, "{\"type\":\"response.created\",\"stream_id\":\"s1\"}\n{\"type\":\"response.completed\",\"stream_id\":\"s1\"}", rec.ClientSocket.ResponseBody.Data)

	discarded := NewSession(1024, false)
	discarded.BeginClientSocket(socketURL, header, []byte("frame")).WriteFrame([]byte("reply"))
	discarded.Discard()
	require.Equal(t, startingInflight, inflightBytes.Load())
}

func TestRecordStatusCodeFallsBackToTheClientSocket(t *testing.T) {
	require.Equal(t, http.StatusBadGateway, Record{Client: Exchange{Status: http.StatusBadGateway}, ClientSocket: &Exchange{Status: http.StatusOK}}.StatusCode())
	require.Equal(t, http.StatusBadRequest, Record{ClientSocket: &Exchange{Status: http.StatusBadRequest}}.StatusCode())
	require.Equal(t, 0, Record{}.StatusCode())
}

func TestUpstreamRecorderCopyResponseBodyRespectsLimit(t *testing.T) {
	session := NewSession(5, true)
	short := session.BeginUpstreamExchange(MethodWebSocket, "wss://example.com/short", nil, 0, 1, 1)
	short.CopyResponseBody(strings.NewReader("abc"))

	long := session.BeginUpstreamExchange(MethodWebSocket, "wss://example.com/long", nil, 1, 1, 1)
	long.CopyResponseBody(strings.NewReader("0123456789"))

	rec := session.BuildRecord(RecordMeta{}, ClientInput{})
	require.Len(t, rec.Upstream, 2)
	require.Equal(t, "abc", rec.Upstream[0].ResponseBody.Data)
	require.False(t, rec.Upstream[0].ResponseBody.Truncated)
	require.Equal(t, "01234", rec.Upstream[1].ResponseBody.Data)
	require.True(t, rec.Upstream[1].ResponseBody.Truncated)
}

func TestUpstreamExchangeDisabledAndNilRecorderAreNoOps(t *testing.T) {
	session := NewSession(1024, false)
	recorder := session.BeginUpstreamExchange(MethodWebSocket, "wss://example.com", nil, 0, 1, 1)
	require.Nil(t, recorder)

	recorder.WriteRequest([]byte("req"))
	recorder.WriteResponse([]byte("resp"))
	recorder.WriteResponseFrame([]byte("frame"))
	recorder.CopyResponseBody(strings.NewReader("body"))
	recorder.SetStatus(http.StatusBadGateway)
	recorder.SetResponseHeaders(http.Header{"X-Test": {"1"}})
	recorder.SetError(io.EOF)

	require.Empty(t, session.BuildRecord(RecordMeta{}, ClientInput{}).Upstream)
}
