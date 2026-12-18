package deepseek

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/trafficcapture"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/types"
)

const maxToolResponseBytes = 64 << 20

func readToolResponse(resp *http.Response) ([]byte, error) {
	defer service.CloseResponseBodyGracefully(resp)
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxToolResponseBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxToolResponseBytes {
		return nil, errors.New("DeepSeek tool response too large")
	}
	return body, nil
}

func FetchError(resp *http.Response) *types.NewAPIError {
	// NOTE: Upstream error bodies can echo private URLs, so avoid logging even a preview.
	trafficcapture.CaptureUnreadBody(resp.Body)
	service.CloseResponseBodyGracefully(resp)
	var opts []types.NewAPIErrorOptions
	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusNotFound {
		opts = append(opts, types.ErrOptionWithSkipRetry())
	}
	return types.NewOpenAIError(fmt.Errorf("DeepSeek fetch failed: %d %s", resp.StatusCode, http.StatusText(resp.StatusCode)), types.ErrorCodeBadResponseStatusCode, resp.StatusCode, opts...)
}

func ReadFetchResponse(resp *http.Response) ([]byte, int, error) {
	body, err := readToolResponse(resp)
	if err != nil {
		return nil, 0, err
	}
	var response struct {
		Title   *string `json:"title"`
		Content *string `json:"content"`
	}
	if err := common.Unmarshal(body, &response); err != nil || response.Title == nil || response.Content == nil {
		return nil, 0, errors.New("invalid DeepSeek fetch response")
	}
	if strings.TrimSpace(*response.Content) == "" {
		return body, 0, nil
	}
	return body, 1, nil
}

func ReadSearchResponse(resp *http.Response) ([]byte, int, error) {
	body, err := readToolResponse(resp)
	if err != nil {
		return nil, 0, err
	}
	// NOTE: An empty array is a valid free search. Missing or null results are protocol errors.
	var response struct {
		Results []struct{} `json:"results"`
	}
	if err := common.Unmarshal(body, &response); err != nil || response.Results == nil {
		return nil, 0, errors.New("invalid DeepSeek search response")
	}
	return body, len(response.Results), nil
}
