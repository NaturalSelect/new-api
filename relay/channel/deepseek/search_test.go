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
		{base, types.RelayFormatDeepSeekFetch, relayconstant.RelayModeDeepSeekFetch, "/v1/tools/fetch"},
		{base + "/", types.RelayFormatDeepSeekFetch, relayconstant.RelayModeDeepSeekFetch, "/v1/tools/fetch"},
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

func TestReadFetchResponse(t *testing.T) {
	for _, body := range []string{
		`{}`, `{"content":"body"}`, `{"title":""}`, `{"title":null,"content":"body"}`,
		`{"title":"","content":null}`, `{"title":1,"content":"body"}`, `{"title":"","content":[]}`,
		`{"title":"","content":"body"`, `{"title":"","content":"body"} extra`,
	} {
		_, _, err := ReadFetchResponse(&http.Response{Body: io.NopCloser(strings.NewReader(body))})
		require.Error(t, err, body)
	}
	for _, tc := range []struct {
		body  string
		count int
	}{
		{`{ "title":"", "content":"# Heading\nBody", "extra":false }`, 1},
		{`{"title":"Title","content":""}`, 0},
		{`{"title":"Title","content":" \n\t"}`, 0},
	} {
		data, count, err := ReadFetchResponse(&http.Response{Body: io.NopCloser(strings.NewReader(tc.body))})
		require.NoError(t, err)
		require.Equal(t, tc.count, count)
		require.Equal(t, tc.body, string(data))
	}
}

func TestDeepSeekFetchError(t *testing.T) {
	for _, status := range []int{403, 404, 429, 500} {
		err := FetchError(&http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader("private-url"))})
		require.Equal(t, status, err.StatusCode)
		require.Equal(t, status == 403 || status == 404, types.IsSkipRetryError(err))
		require.NotContains(t, err.Error(), "private-url")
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
