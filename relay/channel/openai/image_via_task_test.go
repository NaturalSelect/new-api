package openai

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newAPIMartImageInfo(baseURL, model string, relayMode int, request *dto.ImageRequest) *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		OriginModelName: model,
		RelayMode:       relayMode,
		RequestURLPath:  "/v1/images/generations",
		Request:         request,
		PriceData: types.PriceData{
			UsePrice:    true,
			OtherRatios: make(map[string]float64),
		},
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:       constant.ChannelTypeAPIMart,
			ChannelBaseUrl:    baseURL,
			ApiKey:            "test-apimart-key",
			UpstreamModelName: model,
		},
	}
}

func withFastAPIMartPolling(t *testing.T) {
	t.Helper()
	origInit := apimartPollInitialInterval
	origLater := apimartPollLaterInterval
	origWindow := apimartPollFastWindow
	origTimeout := apimartPollTimeout
	origMaxErr := apimartMaxPollErrors

	apimartPollInitialInterval = 5 * time.Millisecond
	apimartPollLaterInterval = 5 * time.Millisecond
	apimartPollFastWindow = 20 * time.Millisecond
	apimartPollTimeout = 2 * time.Second
	apimartMaxPollErrors = 3

	t.Cleanup(func() {
		apimartPollInitialInterval = origInit
		apimartPollLaterInterval = origLater
		apimartPollFastWindow = origWindow
		apimartPollTimeout = origTimeout
		apimartMaxPollErrors = origMaxErr
	})
}

func TestShouldServeImageViaTaskOnlyForAPIMartImageModes(t *testing.T) {
	require.True(t, ShouldServeImageViaTask(newAPIMartImageInfo("https://api.apimart.ai", "seedream-5-5", relayconstant.RelayModeImagesGenerations, nil)))
	require.True(t, ShouldServeImageViaTask(newAPIMartImageInfo("https://api.apimart.ai", "seedream-5-5", relayconstant.RelayModeImagesEdits, nil)))
	require.False(t, ShouldServeImageViaTask(newAPIMartImageInfo("https://api.apimart.ai", "gpt-5", relayconstant.RelayModeChatCompletions, nil)))

	openAIInfo := newAPIMartImageInfo("https://api.openai.com", "gpt-image-1", relayconstant.RelayModeImagesGenerations, nil)
	openAIInfo.ChannelType = constant.ChannelTypeOpenAI
	require.False(t, ShouldServeImageViaTask(openAIInfo))
	require.False(t, ShouldServeImageViaTask(nil))
}

func TestConvertImageRequestAPIMartGenerationPreservesExtraAndDropsUnsupported(t *testing.T) {
	rawReq := `{
		"model": "seedream-5-5",
		"size": "16:9",
		"resolution": "1.5K",
		"background": "transparent",
		"output_format": "png",
		"response_format": "b64_json",
		"stream": false,
		"nsfw_check": true,
		"layer_decomposition": true,
		"layer_decomposition_options": {"max_images": 10, "text_recognition": true},
		"image_urls": ["https://example.com/poster.png"],
		"optimize_prompt_options": {"mode": "standard"}
	}`
	var req dto.ImageRequest
	require.NoError(t, common.Unmarshal([]byte(rawReq), &req))

	info := newAPIMartImageInfo("https://api.apimart.ai/v1/", "seedream-5-5", relayconstant.RelayModeImagesGenerations, &req)
	adaptor := &Adaptor{}
	adaptor.Init(info)

	converted, err := adaptor.ConvertImageRequest(nil, info, req)
	require.NoError(t, err)

	encoded, err := common.Marshal(converted)
	require.NoError(t, err)

	var out map[string]any
	require.NoError(t, common.Unmarshal(encoded, &out))

	assert.Equal(t, "seedream-5-5", out["model"])
	assert.Equal(t, "16:9", out["size"])
	assert.Equal(t, "1.5K", out["resolution"])
	assert.Equal(t, "transparent", out["background"])
	assert.Equal(t, "png", out["output_format"])
	assert.Equal(t, true, out["nsfw_check"])
	assert.Equal(t, true, out["layer_decomposition"])
	assert.Equal(t, []any{"https://example.com/poster.png"}, out["image_urls"])
	assert.NotContains(t, out, "prompt")
	assert.NotContains(t, out, "response_format")
	assert.NotContains(t, out, "stream")

	opts, ok := out["layer_decomposition_options"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, float64(10), opts["max_images"])
	assert.Equal(t, true, opts["text_recognition"])

	reqURL, err := adaptor.GetRequestURL(info)
	require.NoError(t, err)
	assert.Equal(t, "https://api.apimart.ai/v1/images/generations", reqURL)
}

func TestConvertImageRequestAPIMartMultipartEditConvertsToImageURLs(t *testing.T) {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	require.NoError(t, writer.WriteField("model", "seedream-5-5"))
	require.NoError(t, writer.WriteField("prompt", "Turn into sticker"))
	require.NoError(t, writer.WriteField("resolution", "2K"))
	require.NoError(t, writer.WriteField("nsfw_check", "true"))
	require.NoError(t, writer.WriteField("layer_decomposition_options", `{"max_images":8,"text_recognition":true}`))

	part, err := writer.CreateFormFile("image", "cat.png")
	require.NoError(t, err)
	pngBytes := []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}
	_, err = part.Write(pngBytes)
	require.NoError(t, err)
	require.NoError(t, writer.Close())

	c, _ := newImageTestContext(writer.FormDataContentType(), &body)
	req := dto.ImageRequest{Model: "seedream-5-5", Prompt: "Turn into sticker", Size: "1:1"}
	info := newAPIMartImageInfo("https://api.apimart.ai", "seedream-5-5", relayconstant.RelayModeImagesEdits, &req)
	info.RequestURLPath = "/v1/images/edits"

	adaptor := &Adaptor{}
	adaptor.Init(info)

	converted, err := adaptor.ConvertImageRequest(c, info, req)
	require.NoError(t, err)

	encoded, err := common.Marshal(converted)
	require.NoError(t, err)

	var out map[string]any
	require.NoError(t, common.Unmarshal(encoded, &out))

	assert.Equal(t, "seedream-5-5", out["model"])
	assert.Equal(t, "Turn into sticker", out["prompt"])
	assert.Equal(t, "2K", out["resolution"])
	assert.Equal(t, true, out["nsfw_check"])

	expectedDataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)
	assert.Equal(t, []any{expectedDataURL}, out["image_urls"])
	assert.NotContains(t, out, "image")

	header := make(http.Header)
	require.NoError(t, adaptor.SetupRequestHeader(c, &header, info))
	assert.Equal(t, "application/json", header.Get("Content-Type"))

	reqURL, err := adaptor.GetRequestURL(info)
	require.NoError(t, err)
	assert.Equal(t, "https://api.apimart.ai/v1/images/generations", reqURL)
}

func TestConvertImageRequestAPIMartJSONEditMergesImageField(t *testing.T) {
	c, _ := newImageTestContext("application/json", bytes.NewBufferString(`{}`))
	req := dto.ImageRequest{
		Model:  "seedream-5-5",
		Prompt: "Combine",
		Images: json.RawMessage(`["https://example.com/a.png", {"image_url": "https://example.com/b.png"}]`),
	}
	info := newAPIMartImageInfo("https://api.apimart.ai", "seedream-5-5", relayconstant.RelayModeImagesEdits, &req)
	adaptor := &Adaptor{}
	adaptor.Init(info)

	converted, err := adaptor.ConvertImageRequest(c, info, req)
	require.NoError(t, err)

	encoded, err := common.Marshal(converted)
	require.NoError(t, err)
	var out map[string]any
	require.NoError(t, common.Unmarshal(encoded, &out))

	assert.Equal(t, []any{"https://example.com/a.png", "https://example.com/b.png"}, out["image_urls"])
	assert.NotContains(t, out, "images")
	assert.NotContains(t, out, "image")
}

func TestOaiTaskToImageHandlerPollsUntilCompletedAndHandlesMultiLayerURLs(t *testing.T) {
	withFastAPIMartPolling(t)

	var polls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/v1/tasks/task_example_seedream55", r.URL.Path)
		assert.Equal(t, "Bearer test-apimart-key", r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		n := polls.Add(1)
		switch n {
		case 1:
			_, _ = io.WriteString(w, `{"code":200,"data":{"id":"task_example_seedream55","status":"pending","progress":10}}`)
		case 2:
			w.WriteHeader(http.StatusBadGateway)
			_, _ = io.WriteString(w, `{"error":{"message":"transient"}}`)
		case 3:
			_, _ = io.WriteString(w, `{"code":200,"data":{"id":"task_example_seedream55","status":"processing","progress":60}}`)
		default:
			_, _ = io.WriteString(w, `{
				"code": 200,
				"data": {
					"id": "task_example_seedream55",
					"status": "completed",
					"progress": 100,
					"completed": 1794302642,
					"result": {
						"images": [{
							"url": ["https://example.com/base.png", "https://example.com/title.png"],
							"layer_decomposition": true
						}]
					}
				}
			}`)
		}
	}))
	defer srv.Close()

	c, rec := newImageTestContext("application/json", bytes.NewBufferString(`{}`))
	info := newAPIMartImageInfo(srv.URL, "seedream-5-5", relayconstant.RelayModeImagesGenerations, &dto.ImageRequest{Model: "seedream-5-5"})
	submitResp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(bytes.NewBufferString(`{"code":200,"data":[{"status":"submitted","task_id":"task_example_seedream55"}]}`)),
	}

	usage, apiErr := OaiTaskToImageHandler(c, info, submitResp)
	require.Nil(t, apiErr)
	require.NotNil(t, usage)
	assert.Equal(t, int32(4), polls.Load())
	assert.Equal(t, float64(2), info.PriceData.OtherRatios["n"])

	var imgResp dto.ImageResponse
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &imgResp))
	assert.Equal(t, int64(1794302642), imgResp.Created)
	require.Len(t, imgResp.Data, 2)
	assert.Equal(t, "https://example.com/base.png", imgResp.Data[0].Url)
	assert.Equal(t, "https://example.com/title.png", imgResp.Data[1].Url)
	assert.NotEmpty(t, imgResp.Metadata)
}

func TestOaiTaskToImageHandlerMapsFailureReasons(t *testing.T) {
	withFastAPIMartPolling(t)

	for _, tc := range []struct {
		name           string
		reason         string
		expectedStatus int
		expectSkip     bool
	}{
		{"policy violation", "content_policy_violation", http.StatusBadRequest, true},
		{"timeout", "generation_timeout", http.StatusGatewayTimeout, false},
		{"unavailable", "service_unavailable", http.StatusServiceUnavailable, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"code":200,"data":{"id":"t1","status":"failed","error":{"message":"boom","reason":"`+tc.reason+`"}}}`)
			}))
			defer srv.Close()

			c, _ := newImageTestContext("application/json", bytes.NewBufferString(`{}`))
			info := newAPIMartImageInfo(srv.URL, "seedream-5-5", relayconstant.RelayModeImagesGenerations, &dto.ImageRequest{Model: "seedream-5-5"})
			submitResp := &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(bytes.NewBufferString(`{"code":200,"data":[{"status":"submitted","task_id":"t1"}]}`)),
			}

			_, apiErr := OaiTaskToImageHandler(c, info, submitResp)
			require.NotNil(t, apiErr)
			assert.Equal(t, tc.expectedStatus, apiErr.StatusCode)
			assert.Equal(t, tc.expectSkip, types.IsSkipRetryError(apiErr))
			assert.Contains(t, apiErr.Error(), "boom")
		})
	}
}

func TestOaiTaskToImageHandlerCancelsOnContextCancel(t *testing.T) {
	origInit := apimartPollInitialInterval
	apimartPollInitialInterval = 5 * time.Second
	t.Cleanup(func() { apimartPollInitialInterval = origInit })

	ctx, cancel := context.WithCancel(context.Background())
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", bytes.NewBufferString(`{}`)).WithContext(ctx)

	info := newAPIMartImageInfo("https://api.apimart.ai", "seedream-5-5", relayconstant.RelayModeImagesGenerations, &dto.ImageRequest{Model: "seedream-5-5"})
	submitResp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(bytes.NewBufferString(`{"code":200,"data":[{"status":"submitted","task_id":"t-cancel"}]}`)),
	}

	go func() {
		time.Sleep(25 * time.Millisecond)
		cancel()
	}()

	start := time.Now()
	_, apiErr := OaiTaskToImageHandler(c, info, submitResp)
	require.NotNil(t, apiErr)
	assert.Less(t, time.Since(start), time.Second)
	assert.True(t, types.IsSkipRetryError(apiErr))
}

func TestOaiTaskToImageHandlerSyncFallback(t *testing.T) {
	c, rec := newImageTestContext("application/json", bytes.NewBufferString(`{}`))
	info := newAPIMartImageInfo("https://api.apimart.ai", "gpt-image-1", relayconstant.RelayModeImagesGenerations, &dto.ImageRequest{Model: "gpt-image-1"})
	syncBody := `{"created":1700000000,"data":[{"url":"https://example.com/sync.png"}]}`
	submitResp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(bytes.NewBufferString(syncBody)),
	}

	usage, apiErr := OaiTaskToImageHandler(c, info, submitResp)
	require.Nil(t, apiErr)
	require.NotNil(t, usage)

	var imgResp dto.ImageResponse
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &imgResp))
	require.Len(t, imgResp.Data, 1)
	assert.Equal(t, "https://example.com/sync.png", imgResp.Data[0].Url)
}
