package requestcompression

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"io"
	"strings"
	"testing"

	"github.com/andybalholm/brotli"
	"github.com/klauspost/compress/snappy"
	"github.com/klauspost/compress/zstd"
	"github.com/stretchr/testify/require"
)

func intPtr(v int) *int { return &v }

func TestValidate(t *testing.T) {
	tests := []struct {
		name      string
		algorithm string
		level     *int
		wantErr   string
	}{
		{name: "off without level", algorithm: "", level: nil},
		{name: "off with level", algorithm: "", level: intPtr(1), wantErr: "requires a compression algorithm"},
		{name: "unknown algorithm", algorithm: "lz4", wantErr: "unsupported"},
		{name: "gzip default level", algorithm: "gzip"},
		{name: "gzip min", algorithm: "gzip", level: intPtr(1)},
		{name: "gzip max", algorithm: "gzip", level: intPtr(9)},
		{name: "gzip below min", algorithm: "gzip", level: intPtr(0), wantErr: "between 1 and 9"},
		{name: "gzip above max", algorithm: "gzip", level: intPtr(10), wantErr: "between 1 and 9"},
		{name: "deflate min", algorithm: "deflate", level: intPtr(1)},
		{name: "deflate above max", algorithm: "deflate", level: intPtr(10), wantErr: "between 1 and 9"},
		{name: "br zero", algorithm: "br", level: intPtr(0)},
		{name: "br max", algorithm: "br", level: intPtr(11)},
		{name: "br above max", algorithm: "br", level: intPtr(12), wantErr: "between 0 and 11"},
		{name: "br negative", algorithm: "br", level: intPtr(-1), wantErr: "between 0 and 11"},
		{name: "zstd min", algorithm: "zstd", level: intPtr(1)},
		{name: "zstd max", algorithm: "zstd", level: intPtr(4)},
		{name: "zstd above max", algorithm: "zstd", level: intPtr(5), wantErr: "between 1 and 4"},
		{name: "snappy no level", algorithm: "snappy"},
		{name: "snappy with level", algorithm: "snappy", level: intPtr(1), wantErr: "does not accept a level"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := Validate(tt.algorithm, tt.level)
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tt.wantErr)
		})
	}
}

func TestCompressRoundTrip(t *testing.T) {
	payload := []byte(strings.Repeat(`{"model":"gpt-4o","messages":[{"role":"user","content":"hello"}]}`, 200))

	levels := map[string][]*int{
		"gzip":    {nil, intPtr(1), intPtr(9)},
		"deflate": {nil, intPtr(1), intPtr(9)},
		"br":      {nil, intPtr(0), intPtr(11)},
		"zstd":    {nil, intPtr(1), intPtr(2), intPtr(3), intPtr(4)},
		"snappy":  {nil},
	}
	require.Len(t, levels, len(Algorithms), "every supported algorithm must be covered")

	for _, algorithm := range Algorithms {
		for _, level := range levels[algorithm] {
			name := algorithm + "/default"
			if level != nil {
				name = algorithm + "/level"
			}
			t.Run(name, func(t *testing.T) {
				compressed, err := Compress(algorithm, level, payload)
				require.NoError(t, err)
				require.Less(t, len(compressed), len(payload))
				require.Equal(t, payload, decompress(t, algorithm, compressed))
			})
		}
	}
}

func TestCompressEmptyBody(t *testing.T) {
	for _, algorithm := range Algorithms {
		t.Run(algorithm, func(t *testing.T) {
			compressed, err := Compress(algorithm, nil, nil)
			require.NoError(t, err)
			require.Empty(t, decompress(t, algorithm, compressed))
		})
	}
}

func TestCompressRejectsInvalidInput(t *testing.T) {
	_, err := Compress("", nil, []byte("x"))
	require.Error(t, err)

	_, err = Compress("zstd", intPtr(5), []byte("x"))
	require.ErrorContains(t, err, "between 1 and 4")

	_, err = Compress("snappy", intPtr(1), []byte("x"))
	require.ErrorContains(t, err, "does not accept a level")
}

func decompress(t *testing.T, algorithm string, compressed []byte) []byte {
	t.Helper()
	src := bytes.NewReader(compressed)
	var reader io.Reader
	switch algorithm {
	case "gzip":
		r, err := gzip.NewReader(src)
		require.NoError(t, err)
		reader = r
	case "deflate":
		r, err := zlib.NewReader(src)
		require.NoError(t, err)
		reader = r
	case "br":
		reader = brotli.NewReader(src)
	case "snappy":
		reader = snappy.NewReader(src)
	case "zstd":
		r, err := zstd.NewReader(src)
		require.NoError(t, err)
		defer r.Close()
		reader = r
	default:
		t.Fatalf("no decoder for %s", algorithm)
	}
	out, err := io.ReadAll(reader)
	require.NoError(t, err)
	return out
}
