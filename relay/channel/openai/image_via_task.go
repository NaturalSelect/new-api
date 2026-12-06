package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
)

var (
	apimartPollInitialInterval = 3 * time.Second
	apimartPollLaterInterval   = 5 * time.Second
	apimartPollFastWindow      = 30 * time.Second
	apimartPollTimeout         = 15 * time.Minute
	apimartMaxPollErrors       = 5
)

type apimartError struct {
	Message string `json:"message"`
	Type    string `json:"type"`
	Code    any    `json:"code"`
	Reason  string `json:"reason"`
}

type apimartSubmitEnvelope struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	TaskID  string          `json:"task_id"`
	Data    json.RawMessage `json:"data"`
	Error   *apimartError   `json:"error"`
}

type apimartSubmitItem struct {
	Status  string `json:"status"`
	TaskID  string `json:"task_id"`
	URL     string `json:"url"`
	B64JSON string `json:"b64_json"`
}

type apimartTaskEnvelope struct {
	Code    int              `json:"code"`
	Message string           `json:"message"`
	Data    *apimartTaskData `json:"data"`
	Error   *apimartError    `json:"error"`
}

type apimartTaskData struct {
	ID        string             `json:"id"`
	Status    string             `json:"status"`
	Progress  int                `json:"progress"`
	Completed int64              `json:"completed"`
	Result    *apimartTaskResult `json:"result"`
	Error     *apimartError      `json:"error"`
}

type apimartTaskResult struct {
	Images []apimartTaskImage `json:"images"`
}

type apimartTaskImage struct {
	URL json.RawMessage `json:"url"`
}

func ShouldServeImageViaTask(info *relaycommon.RelayInfo) bool {
	return info != nil && info.ChannelMeta != nil &&
		info.ChannelType == constant.ChannelTypeAPIMart &&
		(info.RelayMode == relayconstant.RelayModeImagesGenerations || info.RelayMode == relayconstant.RelayModeImagesEdits)
}

func (a *Adaptor) convertImageRequestToTask(c *gin.Context, info *relaycommon.RelayInfo, request dto.ImageRequest) (any, error) {
	baseBytes, err := common.Marshal(request)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal image request: %w", err)
	}
	payload := make(map[string]any)
	if err := common.Unmarshal(baseBytes, &payload); err != nil {
		return nil, fmt.Errorf("failed to unmarshal image request map: %w", err)
	}

	// NOTE: APIMart rejects response_format/stream/tools and uses image_urls instead of image/images/mask.
	for _, dropKey := range []string{"response_format", "stream", "tools", "image", "images", "mask"} {
		delete(payload, dropKey)
	}
	if strings.TrimSpace(request.Prompt) == "" {
		delete(payload, "prompt")
	}

	for key, raw := range request.Extra {
		switch key {
		case "response_format", "stream", "tools":
			continue
		}
		if len(bytes.TrimSpace(raw)) == 0 {
			continue
		}
		payload[key] = raw
	}

	if info.RelayMode == relayconstant.RelayModeImagesEdits && !isJSONRequest(c) && c != nil && c.Request != nil {
		if c.Request.MultipartForm == nil {
			if _, err := c.MultipartForm(); err != nil {
				return nil, errors.New("failed to parse multipart form")
			}
		}
		if mf := c.Request.MultipartForm; mf != nil {
			for key, values := range mf.Value {
				if len(values) == 0 {
					continue
				}
				switch key {
				case "model", "prompt", "n", "size", "quality", "response_format", "watermark", "stream", "tools", "image", "images", "mask":
					continue
				}
				if _, exists := payload[key]; exists {
					continue
				}
				payload[key] = parseMultipartExtraValue(values)
			}
		}
	}

	existingURLs := extractTaskImageURLsField(payload["image_urls"])
	if info.RelayMode == relayconstant.RelayModeImagesEdits {
		editURLs, _, editErr := collectEditImageURLs(c, request)
		if editErr != nil && len(existingURLs) == 0 {
			return nil, editErr
		}
		existingURLs = append(existingURLs, editURLs...)
	} else {
		extraRefURLs := append(imageReferenceURLs(request.Images), imageReferenceURLs(request.Image)...)
		existingURLs = append(existingURLs, extraRefURLs...)
	}
	if len(existingURLs) > 0 {
		payload["image_urls"] = existingURLs
	}

	payload["model"] = request.Model
	a.imageViaTask = true
	a.imageViaTaskJSON = true
	return payload, nil
}

func parseMultipartExtraValue(values []string) any {
	if len(values) > 1 {
		return values
	}
	val := strings.TrimSpace(values[0])
	if val == "true" || val == "false" || strings.HasPrefix(val, "{") || strings.HasPrefix(val, "[") {
		var parsed any
		if err := common.Unmarshal([]byte(val), &parsed); err == nil {
			return parsed
		}
	}
	return values[0]
}

func extractTaskImageURLsField(val any) []string {
	if val == nil {
		return nil
	}
	switch v := val.(type) {
	case json.RawMessage:
		return imageReferenceURLs(v)
	case []string:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if trimmed := strings.TrimSpace(item); trimmed != "" {
				out = append(out, trimmed)
			}
		}
		return out
	default:
		return collectImageReferenceURLs(v)
	}
}

func buildAPIMartImageGenerationURL(info *relaycommon.RelayInfo) string {
	base := strings.TrimRight(info.ChannelBaseUrl, "/")
	if strings.HasSuffix(base, "/v1") {
		return base + "/images/generations"
	}
	return base + "/v1/images/generations"
}

func buildAPIMartTaskURL(info *relaycommon.RelayInfo, taskID string) string {
	base := strings.TrimRight(info.ChannelBaseUrl, "/")
	escapedID := url.PathEscape(taskID)
	if strings.HasSuffix(base, "/v1") {
		return fmt.Sprintf("%s/tasks/%s", base, escapedID)
	}
	return fmt.Sprintf("%s/v1/tasks/%s", base, escapedID)
}

func extractAPIMartSubmitResult(body []byte) (taskID string, hasSyncImages bool, submitErr *apimartError, err error) {
	var env apimartSubmitEnvelope
	if err := common.Unmarshal(body, &env); err != nil {
		return "", false, nil, err
	}
	if env.Error != nil && env.Error.Message != "" {
		return "", false, env.Error, nil
	}
	if strings.TrimSpace(env.TaskID) != "" {
		return strings.TrimSpace(env.TaskID), false, nil, nil
	}

	trimmedData := bytes.TrimSpace(env.Data)
	if len(trimmedData) > 0 && !bytes.Equal(trimmedData, []byte("null")) {
		if trimmedData[0] == '[' {
			var items []apimartSubmitItem
			if err := common.Unmarshal(trimmedData, &items); err == nil {
				for _, item := range items {
					if id := strings.TrimSpace(item.TaskID); id != "" {
						return id, false, nil, nil
					}
				}
				for _, item := range items {
					if strings.TrimSpace(item.URL) != "" || strings.TrimSpace(item.B64JSON) != "" {
						return "", true, nil, nil
					}
				}
			}
		} else if trimmedData[0] == '{' {
			var item apimartSubmitItem
			if err := common.Unmarshal(trimmedData, &item); err == nil {
				if id := strings.TrimSpace(item.TaskID); id != "" {
					return id, false, nil, nil
				}
			}
		}
	}

	if env.Code != 0 && env.Code != http.StatusOK {
		msg := strings.TrimSpace(env.Message)
		if msg == "" {
			msg = fmt.Sprintf("upstream returned code %d", env.Code)
		}
		return "", false, &apimartError{Message: msg, Code: env.Code}, nil
	}
	return "", false, nil, nil
}

func extractAPIMartResultImageURLs(result *apimartTaskResult) []string {
	if result == nil || len(result.Images) == 0 {
		return nil
	}
	var urls []string
	for _, img := range result.Images {
		raw := bytes.TrimSpace(img.URL)
		if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
			continue
		}
		if raw[0] == '[' {
			var list []string
			if err := common.Unmarshal(raw, &list); err == nil {
				for _, u := range list {
					if trimmed := strings.TrimSpace(u); trimmed != "" {
						urls = append(urls, trimmed)
					}
				}
			}
		} else {
			var single string
			if err := common.Unmarshal(raw, &single); err == nil {
				if trimmed := strings.TrimSpace(single); trimmed != "" {
					urls = append(urls, trimmed)
				}
			}
		}
	}
	return urls
}

func apimartFailureToAPIError(taskErr *apimartError, fallbackStatus string) *types.NewAPIError {
	msg := ""
	reason := ""
	if taskErr != nil {
		msg = strings.TrimSpace(taskErr.Message)
		reason = strings.TrimSpace(taskErr.Reason)
	}
	if msg == "" {
		if reason != "" {
			msg = fmt.Sprintf("image generation task failed: %s", reason)
		} else {
			msg = fmt.Sprintf("image generation task ended with status: %s", fallbackStatus)
		}
	}
	code := reason
	if code == "" {
		code = "apimart_task_failed"
	}

	statusCode := http.StatusBadGateway
	var opts []types.NewAPIErrorOptions
	switch reason {
	case "content_policy_violation", "invalid_parameter", "unsupported_option", "invalid_media", "media_unreachable":
		statusCode = http.StatusBadRequest
		opts = append(opts, types.ErrOptionWithSkipRetry())
	case "generation_timeout":
		statusCode = http.StatusGatewayTimeout
	case "service_unavailable":
		statusCode = http.StatusServiceUnavailable
	}

	return types.WithOpenAIError(types.OpenAIError{
		Message: msg,
		Type:    "apimart_error",
		Code:    code,
	}, statusCode, opts...)
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func fetchAPIMartTaskStatus(ctx context.Context, client *http.Client, info *relaycommon.RelayInfo, taskURL string) (*apimartTaskEnvelope, []byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, taskURL, nil)
	if err != nil {
		return nil, nil, 0, err
	}

	hasAuthOverride := false
	for k, v := range info.HeadersOverride {
		if strings.EqualFold(k, "Authorization") {
			hasAuthOverride = true
		}
		if strVal, ok := v.(string); ok {
			req.Header.Set(k, strVal)
		}
	}
	if !hasAuthOverride {
		req.Header.Set("Authorization", "Bearer "+info.ApiKey)
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, 0, err
	}
	defer service.CloseResponseBodyGracefully(resp)

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, nil, resp.StatusCode, err
	}

	var env apimartTaskEnvelope
	if err := common.Unmarshal(body, &env); err != nil {
		return nil, body, resp.StatusCode, err
	}
	return &env, body, resp.StatusCode, nil
}

func pollAPIMartImageTask(c *gin.Context, info *relaycommon.RelayInfo, taskID string) (*apimartTaskData, []byte, *types.NewAPIError) {
	client, err := service.NewProxyHttpClient(info.ChannelSetting.Proxy)
	if err != nil {
		return nil, nil, types.NewOpenAIError(err, types.ErrorCodeDoRequestFailed, http.StatusInternalServerError)
	}

	ctx := c.Request.Context()
	taskURL := buildAPIMartTaskURL(info, taskID)
	start := time.Now()
	deadline := start.Add(apimartPollTimeout)
	consecutiveErrors := 0

	for {
		interval := apimartPollInitialInterval
		if time.Since(start) >= apimartPollFastWindow {
			interval = apimartPollLaterInterval
		}
		if remaining := time.Until(deadline); remaining <= 0 {
			return nil, nil, types.NewOpenAIError(fmt.Errorf("apimart image task %s timed out", taskID), types.ErrorCodeBadResponse, http.StatusGatewayTimeout)
		} else if interval > remaining {
			interval = remaining
		}

		if err := sleepWithContext(ctx, interval); err != nil {
			return nil, nil, types.NewOpenAIError(err, types.ErrorCodeDoRequestFailed, http.StatusRequestTimeout, types.ErrOptionWithSkipRetry())
		}

		env, rawBody, statusCode, fetchErr := fetchAPIMartTaskStatus(ctx, client, info, taskURL)
		if fetchErr != nil {
			if ctx.Err() != nil {
				return nil, nil, types.NewOpenAIError(ctx.Err(), types.ErrorCodeDoRequestFailed, http.StatusRequestTimeout, types.ErrOptionWithSkipRetry())
			}
			consecutiveErrors++
			logger.LogWarn(c, fmt.Sprintf("apimart poll task %s error (%d/%d): %v", taskID, consecutiveErrors, apimartMaxPollErrors, fetchErr))
			if consecutiveErrors >= apimartMaxPollErrors {
				return nil, nil, types.NewOpenAIError(fmt.Errorf("failed to poll apimart task %s: %w", taskID, fetchErr), types.ErrorCodeBadResponse, http.StatusBadGateway)
			}
			continue
		}

		if statusCode >= http.StatusInternalServerError {
			consecutiveErrors++
			logger.LogWarn(c, fmt.Sprintf("apimart poll task %s upstream %d (%d/%d)", taskID, statusCode, consecutiveErrors, apimartMaxPollErrors))
			if consecutiveErrors >= apimartMaxPollErrors {
				return nil, nil, types.NewOpenAIError(fmt.Errorf("apimart task %s poll returned HTTP %d", taskID, statusCode), types.ErrorCodeBadResponse, statusCode)
			}
			continue
		}
		if statusCode != http.StatusOK {
			if env != nil && env.Error != nil && env.Error.Message != "" {
				return nil, nil, types.WithOpenAIError(types.OpenAIError{
					Message: env.Error.Message,
					Type:    "apimart_error",
					Code:    env.Error.Reason,
				}, statusCode)
			}
			msg := fmt.Sprintf("apimart task %s poll returned HTTP %d", taskID, statusCode)
			if env != nil && strings.TrimSpace(env.Message) != "" {
				msg = strings.TrimSpace(env.Message)
			}
			return nil, nil, types.NewOpenAIError(errors.New(msg), types.ErrorCodeBadResponse, statusCode)
		}

		consecutiveErrors = 0
		if env.Error != nil && env.Error.Message != "" {
			return nil, nil, apimartFailureToAPIError(env.Error, "failed")
		}
		if env.Data == nil {
			return nil, nil, types.NewOpenAIError(fmt.Errorf("apimart task %s response missing data", taskID), types.ErrorCodeBadResponseBody, http.StatusBadGateway)
		}

		status := strings.ToLower(strings.TrimSpace(env.Data.Status))
		switch status {
		case "completed", "succeeded":
			return env.Data, rawBody, nil
		case "failed", "cancelled", "canceled", "error":
			return nil, nil, apimartFailureToAPIError(env.Data.Error, status)
		case "pending", "processing", "submitted", "queued", "running", "":
			continue
		default:
			if env.Data.Error != nil && env.Data.Error.Message != "" {
				return nil, nil, apimartFailureToAPIError(env.Data.Error, status)
			}
			continue
		}
	}
}

func OaiTaskToImageHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	if resp == nil || resp.Body == nil {
		return nil, types.NewOpenAIError(fmt.Errorf("invalid response"), types.ErrorCodeBadResponse, http.StatusInternalServerError)
	}
	defer service.CloseResponseBodyGracefully(resp)

	submitBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeReadResponseBodyFailed, http.StatusInternalServerError)
	}
	logger.LogDebug(c, "apimart image submit response body: %s", submitBody)

	taskID, hasSyncImages, submitErr, err := extractAPIMartSubmitResult(submitBody)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponseBody, http.StatusBadGateway)
	}
	if submitErr != nil {
		return nil, types.WithOpenAIError(types.OpenAIError{
			Message: submitErr.Message,
			Type:    "apimart_error",
			Code:    submitErr.Reason,
		}, resp.StatusCode)
	}

	if taskID == "" && hasSyncImages {
		responseBody := submitBody
		if imageRequestWantsB64JSON(info) {
			responseBody, err = convertImageURLsToB64JSON(c, responseBody)
			if err != nil {
				return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusBadGateway)
			}
		}
		service.IOCopyBytesGracefully(c, resp, responseBody)
		return &dto.Usage{}, nil
	}
	if taskID == "" {
		return nil, types.NewOpenAIError(
			fmt.Errorf("upstream returned no task_id: %s", truncateRunes(string(submitBody), maxUpstreamTextInError)),
			types.ErrorCodeBadResponseBody, http.StatusBadGateway)
	}

	taskData, rawTaskBody, pollErr := pollAPIMartImageTask(c, info, taskID)
	if pollErr != nil {
		return nil, pollErr
	}
	logger.LogDebug(c, "apimart image task completed body: %s", rawTaskBody)

	urls := extractAPIMartResultImageURLs(taskData.Result)
	if len(urls) == 0 {
		return nil, types.NewOpenAIError(
			fmt.Errorf("apimart task %s completed without image urls", taskID),
			types.ErrorCodeBadResponseBody, http.StatusBadGateway)
	}

	created := taskData.Completed
	if created <= 0 {
		created = common.GetTimestamp()
	}
	imageResp := dto.ImageResponse{
		Created:  created,
		Data:     make([]dto.ImageData, len(urls)),
		Metadata: rawTaskBody,
	}
	for i, u := range urls {
		imageResp.Data[i] = dto.ImageData{Url: u}
	}

	responseBody, err := common.Marshal(imageResp)
	if err != nil {
		return nil, types.NewOpenAIError(err, types.ErrorCodeJsonMarshalFailed, http.StatusInternalServerError)
	}
	if imageRequestWantsB64JSON(info) {
		responseBody, err = convertImageURLsToB64JSON(c, responseBody)
		if err != nil {
			return nil, types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusBadGateway)
		}
	}

	if info.PriceData.UsePrice {
		info.PriceData.AddOtherRatio("n", float64(len(urls)))
	}
	service.IOCopyBytesGracefully(c, resp, responseBody)
	return &dto.Usage{}, nil
}
