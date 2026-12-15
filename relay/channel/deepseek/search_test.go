package deepseek

import (
	"io"
	"net/http"
	"strings"
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/types"
	"github.com/stretchr/testify/require"
)

func TestDeepSeekRequestURL(t *testing.T) {
	const base = "https://example.test"
	for _, tc := range []struct {
		base   string
		format types.RelayFormat
		mode   int
		path   string
	}{
		{base, types.RelayFormatDeepSeekSearch, relayconstant.RelayModeDeepSeekSearch, "/v1/tools/search"},
		{base + "/", types.RelayFormatDeepSeekSearch, relayconstant.RelayModeDeepSeekSearch, "/v1/tools/search"},
		{base, types.RelayFormatOpenAI, relayconstant.RelayModeChatCompletions, "/v1/chat/completions"},
		{base, types.RelayFormatOpenAI, relayconstant.RelayModeCompletions, "/beta/completions"},
		{base, types.RelayFormatClaude, 0, "/anthropic/v1/messages"},
	} {
		info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: tc.base}, RelayFormat: tc.format, RelayMode: tc.mode}
		url, err := (&Adaptor{}).GetRequestURL(info)
		require.NoError(t, err)
		require.Equal(t, base+tc.path, url)
	}
}

func TestReadSearchResponse(t *testing.T) {
	for _, body := range []string{`{}`, `{"results":null}`, `{"results":{}}`, `{"results":[1]}`, `{"results":[{}`, `{"results":[]} extra`} {
		_, _, err := ReadSearchResponse(&http.Response{Body: io.NopCloser(strings.NewReader(body))})
		require.Error(t, err, body)
	}
	body := `{"results":[{"content":"` + strings.Repeat("x", 1<<20) + `"},{}],"extra":true}`
	data, count, err := ReadSearchResponse(&http.Response{Body: io.NopCloser(strings.NewReader(body))})
	require.NoError(t, err)
	require.Equal(t, 2, count)
	require.Equal(t, body, string(data))
}
