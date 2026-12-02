package middleware

import (
	"compress/gzip"
	"compress/zlib"
	"io"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/andybalholm/brotli"
	"github.com/gin-gonic/gin"
	"github.com/klauspost/compress/snappy"
	"github.com/klauspost/compress/zstd"
)

// NOTE: RFC 9659 caps the zstd content-coding window at 8MB; a larger window would let a client force a big per-request buffer.
const zstdMaxWindowBytes = 8 << 20

type readCloser struct {
	io.Reader
	closeFn func() error
}

func (rc *readCloser) Close() error {
	if rc.closeFn != nil {
		return rc.closeFn()
	}
	return nil
}

// closeBodyWith returns a reader that closes both the decoder and the original body.
func closeBodyWith(decoder io.ReadCloser, body io.ReadCloser) io.ReadCloser {
	return &readCloser{
		Reader: decoder,
		closeFn: func() error {
			_ = decoder.Close()
			return body.Close()
		},
	}
}

// requestBodyDecoders maps a Content-Encoding value to a constructor of the decoded body.
var requestBodyDecoders = map[string]func(body io.ReadCloser) (io.ReadCloser, error){
	"gzip": func(body io.ReadCloser) (io.ReadCloser, error) {
		decoder, err := gzip.NewReader(body)
		if err != nil {
			return nil, err
		}
		return closeBodyWith(decoder, body), nil
	},
	// NOTE: HTTP "deflate" is the zlib format (RFC 1950), not raw deflate.
	"deflate": func(body io.ReadCloser) (io.ReadCloser, error) {
		decoder, err := zlib.NewReader(body)
		if err != nil {
			return nil, err
		}
		return closeBodyWith(decoder, body), nil
	},
	"br": func(body io.ReadCloser) (io.ReadCloser, error) {
		return &readCloser{Reader: brotli.NewReader(body), closeFn: body.Close}, nil
	},
	// NOTE: Only the snappy framing format is accepted; the raw block format has no stream header and cannot be decoded incrementally.
	"snappy": func(body io.ReadCloser) (io.ReadCloser, error) {
		return &readCloser{Reader: snappy.NewReader(body), closeFn: body.Close}, nil
	},
	"zstd": func(body io.ReadCloser) (io.ReadCloser, error) {
		decoder, err := zstd.NewReader(body,
			zstd.WithDecoderConcurrency(1),
			zstd.WithDecoderMaxWindow(zstdMaxWindowBytes),
		)
		if err != nil {
			return nil, err
		}
		return closeBodyWith(decoder.IOReadCloser(), body), nil
	},
}

func DecompressRequestMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.Body == nil || c.Request.Method == http.MethodGet {
			c.Next()
			return
		}
		maxMB := constant.MaxRequestBodyMB
		if maxMB <= 0 {
			maxMB = 32
		}
		maxBytes := int64(maxMB) << 20

		body := c.Request.Body
		encoding := c.GetHeader("Content-Encoding")
		if newDecoder, ok := requestBodyDecoders[encoding]; ok {
			decoded, err := newDecoder(body)
			if err != nil {
				_ = body.Close()
				c.AbortWithStatus(http.StatusBadRequest)
				return
			}
			body = decoded
			c.Request.Header.Del("Content-Encoding")
			common.SetContextKey(c, constant.ContextKeyRequestContentEncoding, encoding)
		}
		// The limit applies to the decompressed size, which also bounds compression bombs.
		c.Request.Body = http.MaxBytesReader(c.Writer, body, maxBytes)

		// Continue processing the request
		c.Next()
	}
}
