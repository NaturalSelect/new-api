package middleware

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/requestcompression"
	"github.com/andybalholm/brotli"
	"github.com/gin-gonic/gin"
	"github.com/klauspost/compress/snappy"
	"github.com/klauspost/compress/zstd"
	"github.com/stretchr/testify/require"
)

func compressRequestBody(t *testing.T, encoding string, payload []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	switch encoding {
	case "gzip":
		w := gzip.NewWriter(&buf)
		_, err := w.Write(payload)
		require.NoError(t, err)
		require.NoError(t, w.Close())
	case "deflate":
		w := zlib.NewWriter(&buf)
		_, err := w.Write(payload)
		require.NoError(t, err)
		require.NoError(t, w.Close())
	case "br":
		w := brotli.NewWriter(&buf)
		_, err := w.Write(payload)
		require.NoError(t, err)
		require.NoError(t, w.Close())
	case "snappy":
		w := snappy.NewBufferedWriter(&buf)
		_, err := w.Write(payload)
		require.NoError(t, err)
		require.NoError(t, w.Close())
	case "zstd":
		w, err := zstd.NewWriter(&buf)
		require.NoError(t, err)
		_, err = w.Write(payload)
		require.NoError(t, err)
		require.NoError(t, w.Close())
	default:
		t.Fatalf("unknown encoding %q", encoding)
	}
	return buf.Bytes()
}

// servePost returns the status and the body seen by the handler behind DecompressRequestMiddleware.
func servePost(t *testing.T, encoding string, body []byte) (status int, seenBody string, seenEncoding string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(DecompressRequestMiddleware())
	engine.POST("/echo", func(c *gin.Context) {
		data, err := io.ReadAll(c.Request.Body)
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			c.Status(http.StatusRequestEntityTooLarge)
			return
		}
		if err != nil {
			c.Status(http.StatusBadRequest)
			return
		}
		seenEncoding = c.GetHeader("Content-Encoding")
		seenBody = string(data)
		c.Status(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodPost, "/echo", bytes.NewReader(body))
	if encoding != "" {
		req.Header.Set("Content-Encoding", encoding)
	}
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	return rec.Code, seenBody, seenEncoding
}

func TestDecompressRequestMiddlewareDecodesSupportedEncodings(t *testing.T) {
	payload := []byte(`{"model":"gpt-5","input":"` + strings.Repeat("hello ", 200) + `"}`)

	for _, encoding := range []string{"gzip", "deflate", "br", "snappy", "zstd"} {
		t.Run(encoding, func(t *testing.T) {
			status, seenBody, seenEncoding := servePost(t, encoding, compressRequestBody(t, encoding, payload))
			require.Equal(t, http.StatusOK, status)
			require.Equal(t, string(payload), seenBody)
			require.Empty(t, seenEncoding)
		})
	}
}

func TestDecompressRequestMiddlewareRecordsInboundEncoding(t *testing.T) {
	gin.SetMode(gin.TestMode)
	payload := []byte(`{"a":1}`)

	serve := func(encoding string, body []byte) (status int, recorded string) {
		engine := gin.New()
		engine.Use(DecompressRequestMiddleware())
		engine.POST("/echo", func(c *gin.Context) {
			recorded = common.GetContextKeyString(c, constant.ContextKeyRequestContentEncoding)
			c.Status(http.StatusOK)
		})
		req := httptest.NewRequest(http.MethodPost, "/echo", bytes.NewReader(body))
		if encoding != "" {
			req.Header.Set("Content-Encoding", encoding)
		}
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		return rec.Code, recorded
	}

	for _, encoding := range requestcompression.Algorithms {
		t.Run(encoding, func(t *testing.T) {
			status, recorded := serve(encoding, compressRequestBody(t, encoding, payload))
			require.Equal(t, http.StatusOK, status)
			require.Equal(t, encoding, recorded)
		})
	}

	t.Run("plain body records nothing", func(t *testing.T) {
		status, recorded := serve("", payload)
		require.Equal(t, http.StatusOK, status)
		require.Empty(t, recorded)
	})
	t.Run("unsupported encoding records nothing", func(t *testing.T) {
		status, recorded := serve("identity", payload)
		require.Equal(t, http.StatusOK, status)
		require.Empty(t, recorded)
	})
	t.Run("rejected body records nothing", func(t *testing.T) {
		status, recorded := serve("gzip", []byte("not compressed"))
		require.Equal(t, http.StatusBadRequest, status)
		require.Empty(t, recorded)
	})
}

func TestDecompressRequestMiddlewareDecodesUpstreamCompressionOutput(t *testing.T) {
	payload := []byte(`{"model":"gpt-5","input":"` + strings.Repeat("hello ", 200) + `"}`)

	decoderEncodings := make([]string, 0, len(requestBodyDecoders))
	for encoding := range requestBodyDecoders {
		decoderEncodings = append(decoderEncodings, encoding)
	}
	require.ElementsMatch(t, decoderEncodings, requestcompression.Algorithms)

	for _, encoding := range requestcompression.Algorithms {
		t.Run(encoding, func(t *testing.T) {
			compressed, err := requestcompression.Compress(encoding, nil, payload)
			require.NoError(t, err)
			status, seenBody, seenEncoding := servePost(t, encoding, compressed)
			require.Equal(t, http.StatusOK, status)
			require.Equal(t, string(payload), seenBody)
			require.Empty(t, seenEncoding)
		})
	}
}

func TestDecompressRequestMiddlewarePassesThroughPlainBody(t *testing.T) {
	status, seenBody, _ := servePost(t, "", []byte(`{"a":1}`))
	require.Equal(t, http.StatusOK, status)
	require.Equal(t, `{"a":1}`, seenBody)
}

func TestDecompressRequestMiddlewareRejectsCorruptHeader(t *testing.T) {
	for _, encoding := range []string{"gzip", "deflate"} {
		t.Run(encoding, func(t *testing.T) {
			status, _, _ := servePost(t, encoding, []byte("not compressed"))
			require.Equal(t, http.StatusBadRequest, status)
		})
	}
}

func TestDecompressRequestMiddlewareRejectsCorruptStream(t *testing.T) {
	// A snappy block-format body (no stream header) must be rejected rather than passed through.
	blockFormat := snappy.Encode(nil, []byte(strings.Repeat("hello ", 200)))
	bodies := map[string][]byte{
		"snappy": blockFormat,
		"zstd":   []byte("not compressed"),
	}
	for encoding, body := range bodies {
		t.Run(encoding, func(t *testing.T) {
			status, _, _ := servePost(t, encoding, body)
			require.Equal(t, http.StatusBadRequest, status)
		})
	}
}

func TestDecompressRequestMiddlewareLimitsDecompressedSize(t *testing.T) {
	previous := constant.MaxRequestBodyMB
	constant.MaxRequestBodyMB = 1
	t.Cleanup(func() { constant.MaxRequestBodyMB = previous })

	// 4MB of zeros compresses to a few bytes but exceeds the 1MB decompressed limit.
	payload := make([]byte, 4<<20)
	for _, encoding := range []string{"gzip", "deflate", "br", "snappy", "zstd"} {
		t.Run(encoding, func(t *testing.T) {
			status, _, _ := servePost(t, encoding, compressRequestBody(t, encoding, payload))
			require.Equal(t, http.StatusRequestEntityTooLarge, status)
		})
	}
}
