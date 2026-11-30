package opencodefree

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const systemOneBody = `{"state":"My payments failed.","model":"jev-1.13-free","questions":{"is_urgent":{"type":"noul","instructions":"Is it urgent?"}}}`

func newSystemOneInfo(t *testing.T, body string) *relaycommon.RelayInfo {
	t.Helper()
	request, err := dto.NewTypeSafeRequest([]byte(body), false, false)
	require.NoError(t, err)
	return &relaycommon.RelayInfo{
		RelayFormat: types.RelayFormatTypeSafe,
		RelayMode:   relayconstant.RelayModeTypeSafeSystemOne,
		Request:     request,
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:       constant.ChannelTypeOpenCodeFree,
			ChannelBaseUrl:    "https://opencode.ai/inference/",
			ApiKey:            "public",
			UpstreamModelName: "jev-1.13-free",
		},
	}
}

func newSystemOneContext() *gin.Context {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/systemone", nil)
	c.Request.Header.Set("Content-Type", "application/json")
	return c
}

func TestGetRequestURLSystemOne(t *testing.T) {
	url, err := (&Adaptor{}).GetRequestURL(newSystemOneInfo(t, systemOneBody))
	require.NoError(t, err)
	require.Equal(t, "https://opencode.ai/inference/systemone/v1/systemone", url)
}

func TestGetRequestURLChatIsUnchanged(t *testing.T) {
	info := newSystemOneInfo(t, systemOneBody)
	info.RelayMode = relayconstant.RelayModeChatCompletions
	url, err := (&Adaptor{}).GetRequestURL(info)
	require.NoError(t, err)
	require.Equal(t, "https://opencode.ai/inference/v1/chat/completions", url)
}

func TestSetupRequestHeaderSystemOneUsesFreeTierIdentity(t *testing.T) {
	info := newSystemOneInfo(t, systemOneBody)
	info.ApiKey = "channel-key-that-must-not-be-sent"
	header := http.Header{}

	require.NoError(t, (&Adaptor{}).SetupRequestHeader(newSystemOneContext(), &header, info))

	require.Equal(t, "Bearer "+upstreamToken, header.Get("Authorization"))
	require.Equal(t, upstreamUserAgent, header.Get("User-Agent"))
	require.Equal(t, "application/json", header.Get("Accept"))
	require.Equal(t, "application/json", header.Get("Content-Type"))
	require.NotEmpty(t, header.Get("x-opencode-session"))
	require.Equal(t, header.Get("x-opencode-session"), header.Get("x-session-affinity"))
}

func TestSetupRequestHeaderSystemOneForwardsImagesHeader(t *testing.T) {
	info := newSystemOneInfo(t, `{"model":"jev-1.13-free","state":"s","questions":{"q":{"type":"box","instructions":"find it"}}}`)
	header := http.Header{}

	require.NoError(t, (&Adaptor{}).SetupRequestHeader(newSystemOneContext(), &header, info))

	require.Equal(t, "true", header.Get(dto.TypeSafeImagesHeader))
}

func TestSetupRequestHeaderChatKeepsEventStream(t *testing.T) {
	info := newSystemOneInfo(t, systemOneBody)
	info.RelayMode = relayconstant.RelayModeChatCompletions
	header := http.Header{}

	require.NoError(t, (&Adaptor{}).SetupRequestHeader(newSystemOneContext(), &header, info))

	require.Equal(t, "text/event-stream", header.Get("Accept"))
	require.Equal(t, "application/json", header.Get("Content-Type"))
}

func TestDoResponseSystemOneRelaysAnswersWithoutChatPlan(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/systemone", nil)
	upstream := `{"model":"jev-1.13-free","answers":{"is_urgent":{"type":"noul","noul":0.97,"confidence":0.97}},"usage":{"input_tokens":321}}`
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(upstream)),
	}

	usage, apiErr := (&Adaptor{}).DoResponse(c, resp, newSystemOneInfo(t, systemOneBody))

	require.Nil(t, apiErr)
	require.Equal(t, upstream, recorder.Body.String())
	require.Equal(t, &dto.Usage{PromptTokens: 321, TotalTokens: 321}, usage)
}
