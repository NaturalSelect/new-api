package deepseek

import (
	"errors"
	"io"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/service"
)

const maxSearchResponseBytes = 64 << 20

func ReadSearchResponse(resp *http.Response) ([]byte, int, error) {
	defer service.CloseResponseBodyGracefully(resp)
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxSearchResponseBytes+1))
	if err != nil {
		return nil, 0, err
	}
	if len(body) > maxSearchResponseBytes {
		return nil, 0, errors.New("DeepSeek search response too large")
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
