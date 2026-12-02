package requestcompression

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"fmt"
	"io"
	"sync"

	"github.com/andybalholm/brotli"
	"github.com/klauspost/compress/snappy"
	"github.com/klauspost/compress/zstd"
)

// Algorithms lists the HTTP Content-Encoding tokens that can be used to compress an upstream request body.
// NOTE: Keep in sync with requestBodyDecoders in middleware/gzip.go; middleware/gzip_test.go enforces it.
var Algorithms = []string{"gzip", "deflate", "br", "zstd", "snappy"}

type levelRange struct {
	min, max int
}

// levelRanges holds the accepted level range per algorithm; snappy has no level and is absent.
var levelRanges = map[string]levelRange{
	"gzip":    {min: gzip.BestSpeed, max: gzip.BestCompression},
	"deflate": {min: zlib.BestSpeed, max: zlib.BestCompression},
	"br":      {min: brotli.BestSpeed, max: brotli.BestCompression},
	// NOTE: zstd levels map one-to-one to zstd.SpeedFastest..zstd.SpeedBestCompression.
	"zstd": {min: int(zstd.SpeedFastest), max: int(zstd.SpeedBestCompression)},
}

// Validate checks an algorithm and level pair. An empty algorithm means compression is off and takes no level.
func Validate(algorithm string, level *int) error {
	if algorithm == "" {
		if level != nil {
			return fmt.Errorf("request compression level requires a compression algorithm")
		}
		return nil
	}
	if !isSupported(algorithm) {
		return fmt.Errorf("unsupported request compression algorithm: %s", algorithm)
	}
	if level == nil {
		return nil
	}
	r, hasLevel := levelRanges[algorithm]
	if !hasLevel {
		return fmt.Errorf("request compression algorithm %s does not accept a level", algorithm)
	}
	if *level < r.min || *level > r.max {
		return fmt.Errorf("request compression level for %s must be between %d and %d", algorithm, r.min, r.max)
	}
	return nil
}

// Compress encodes body with the algorithm; a nil level selects the algorithm's default level.
func Compress(algorithm string, level *int, body []byte) ([]byte, error) {
	if algorithm == "" {
		return nil, fmt.Errorf("request compression algorithm is empty")
	}
	if err := Validate(algorithm, level); err != nil {
		return nil, err
	}
	switch algorithm {
	case "gzip":
		return compressWith(body, func(w io.Writer) (io.WriteCloser, error) {
			return gzip.NewWriterLevel(w, levelOr(level, gzip.DefaultCompression))
		})
	// NOTE: HTTP "deflate" is the zlib format (RFC 1950), not raw deflate.
	case "deflate":
		return compressWith(body, func(w io.Writer) (io.WriteCloser, error) {
			return zlib.NewWriterLevel(w, levelOr(level, zlib.DefaultCompression))
		})
	case "br":
		return compressWith(body, func(w io.Writer) (io.WriteCloser, error) {
			return brotli.NewWriterLevel(w, levelOr(level, brotli.DefaultCompression)), nil
		})
	// NOTE: Only the snappy framing format is produced; the raw block format has no stream header and the decoder side rejects it.
	case "snappy":
		return compressWith(body, func(w io.Writer) (io.WriteCloser, error) {
			return snappy.NewBufferedWriter(w), nil
		})
	case "zstd":
		encoder, err := zstdEncoder(zstd.EncoderLevel(levelOr(level, int(zstd.SpeedDefault))))
		if err != nil {
			return nil, err
		}
		return encoder.EncodeAll(body, make([]byte, 0, len(body)/2)), nil
	}
	return nil, fmt.Errorf("unsupported request compression algorithm: %s", algorithm)
}

func isSupported(algorithm string) bool {
	for _, a := range Algorithms {
		if a == algorithm {
			return true
		}
	}
	return false
}

func levelOr(level *int, fallback int) int {
	if level == nil {
		return fallback
	}
	return *level
}

func compressWith(body []byte, newWriter func(io.Writer) (io.WriteCloser, error)) ([]byte, error) {
	var buf bytes.Buffer
	w, err := newWriter(&buf)
	if err != nil {
		return nil, err
	}
	if _, err = w.Write(body); err != nil {
		_ = w.Close()
		return nil, err
	}
	if err = w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// zstdEncoders caches one shared encoder per level; EncodeAll is safe for concurrent use.
var zstdEncoders sync.Map

func zstdEncoder(level zstd.EncoderLevel) (*zstd.Encoder, error) {
	if cached, ok := zstdEncoders.Load(level); ok {
		return cached.(*zstd.Encoder), nil
	}
	encoder, err := zstd.NewWriter(nil, zstd.WithEncoderLevel(level))
	if err != nil {
		return nil, err
	}
	actual, loaded := zstdEncoders.LoadOrStore(level, encoder)
	if loaded {
		_ = encoder.Close()
	}
	return actual.(*zstd.Encoder), nil
}
