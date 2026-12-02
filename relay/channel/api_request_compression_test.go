package channel

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/pkg/trafficcapture"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/klauspost/compress/zstd"
	"github.com/stretchr/testify/require"
)

type upstreamExchange struct {
	called        bool
	encoding      string
	contentLength int64
	body          []byte
}

// doRequestWithSetting sends body through doRequest with the channel setting and returns what the upstream received.
func doRequestWithSetting(t *testing.T, setting dto.ChannelSettings, body string, session *trafficcapture.Session, prepare func(*http.Request)) (upstreamExchange, error) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	service.InitHttpClient()

	var got upstreamExchange
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.called = true
		got.encoding = r.Header.Get("Content-Encoding")
		got.contentLength = r.ContentLength
		got.body, _ = io.ReadAll(r.Body)
		_, _ = w.Write([]byte("ok"))
	}))
	t.Cleanup(upstream.Close)

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	if session != nil {
		common.SetContextKey(c, constant.ContextKeyTrafficCapture, session)
	}

	req, err := http.NewRequest(http.MethodPost, upstream.URL, strings.NewReader(body))
	require.NoError(t, err)
	if prepare != nil {
		prepare(req)
	}
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelSetting: setting}}

	resp, err := doRequest(c, req, info)
	if err != nil {
		return got, err
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	require.NoError(t, resp.Body.Close())
	return got, nil
}

func ptrInt(v int) *int { return &v }

func TestDoRequest_CompressesBodyWithConfiguredAlgorithm(t *testing.T) {
	plain := `{"model":"gpt-4o","input":"` + strings.Repeat("hello ", 300) + `"}`

	tests := []struct {
		name       string
		algorithm  string
		level      *int
		decompress func(t *testing.T, compressed []byte) []byte
	}{
		{
			name:      "gzip",
			algorithm: "gzip",
			level:     ptrInt(6),
			decompress: func(t *testing.T, compressed []byte) []byte {
				r, err := gzip.NewReader(bytes.NewReader(compressed))
				require.NoError(t, err)
				out, err := io.ReadAll(r)
				require.NoError(t, err)
				return out
			},
		},
		{
			name:      "zstd",
			algorithm: "zstd",
			level:     ptrInt(2),
			decompress: func(t *testing.T, compressed []byte) []byte {
				r, err := zstd.NewReader(bytes.NewReader(compressed))
				require.NoError(t, err)
				defer r.Close()
				out, err := io.ReadAll(r)
				require.NoError(t, err)
				return out
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setting := dto.ChannelSettings{RequestCompressionAlgorithm: tt.algorithm, RequestCompressionLevel: tt.level}
			got, err := doRequestWithSetting(t, setting, plain, nil, nil)
			require.NoError(t, err)
			require.Equal(t, tt.algorithm, got.encoding)
			require.Equal(t, int64(len(got.body)), got.contentLength)
			require.Less(t, len(got.body), len(plain))
			require.Equal(t, plain, string(tt.decompress(t, got.body)))
		})
	}
}

func TestDoRequest_LeavesBodyUntouchedWhenCompressionIsOff(t *testing.T) {
	got, err := doRequestWithSetting(t, dto.ChannelSettings{}, `{"a":1}`, nil, nil)
	require.NoError(t, err)
	require.Empty(t, got.encoding)
	require.Equal(t, `{"a":1}`, string(got.body))
}

func TestDoRequest_DoesNotCompressRequestThatAlreadyHasContentEncoding(t *testing.T) {
	setting := dto.ChannelSettings{RequestCompressionAlgorithm: "gzip"}
	got, err := doRequestWithSetting(t, setting, `{"a":1}`, nil, func(req *http.Request) {
		req.Header.Set("Content-Encoding", "br")
	})
	require.NoError(t, err)
	require.Equal(t, "br", got.encoding)
	require.Equal(t, `{"a":1}`, string(got.body))
}

func TestDoRequest_CapturesPlaintextBodyAndContentEncodingWhenCompressing(t *testing.T) {
	plain := `{"model":"gpt-4o","input":"` + strings.Repeat("hello ", 300) + `"}`
	session := trafficcapture.NewSession(1<<20, true)
	setting := dto.ChannelSettings{RequestCompressionAlgorithm: "gzip"}

	got, err := doRequestWithSetting(t, setting, plain, session, nil)
	require.NoError(t, err)
	require.Equal(t, "gzip", got.encoding)

	rec := session.BuildRecord(trafficcapture.RecordMeta{}, trafficcapture.ClientInput{})
	require.Len(t, rec.Upstream, 1)
	require.Equal(t, plain, rec.Upstream[0].RequestBody.Data)
	require.Equal(t, []string{"gzip"}, rec.Upstream[0].RequestHeaders["Content-Encoding"])
}

func TestDoRequest_FailsWithoutSendingWhenCompressionSettingIsInvalid(t *testing.T) {
	session := trafficcapture.NewSession(1<<20, true)
	setting := dto.ChannelSettings{RequestCompressionAlgorithm: "zstd", RequestCompressionLevel: ptrInt(9)}

	got, err := doRequestWithSetting(t, setting, `{"a":1}`, session, nil)
	require.ErrorContains(t, err, "compress upstream request body failed")
	require.False(t, got.called, "an invalid setting must never reach the upstream")

	rec := session.BuildRecord(trafficcapture.RecordMeta{}, trafficcapture.ClientInput{})
	require.Len(t, rec.Upstream, 1)
}
