package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestChannelValidateSettings_RequestCompression(t *testing.T) {
	cases := []struct {
		name    string
		setting string
		wantErr bool
	}{
		{"no setting", ``, false},
		{"off", `{"request_compression_algorithm":""}`, false},
		{"gzip default level", `{"request_compression_algorithm":"gzip"}`, false},
		{"zstd upper bound", `{"request_compression_algorithm":"zstd","request_compression_level":4}`, false},
		{"level without algorithm", `{"request_compression_level":3}`, true},
		{"unknown algorithm", `{"request_compression_algorithm":"lz4"}`, true},
		{"zstd level too high", `{"request_compression_algorithm":"zstd","request_compression_level":5}`, true},
		{"snappy with level", `{"request_compression_algorithm":"snappy","request_compression_level":1}`, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			channel := &Channel{Setting: strPtr(tc.setting)}
			err := channel.ValidateSettings()
			if tc.wantErr {
				assert.Error(t, err)
				return
			}
			assert.NoError(t, err)
		})
	}
}
