package types

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNewPreviousResponseNotFoundErrorHasTheShapeOpenAIUses(t *testing.T) {
	apiErr := NewPreviousResponseNotFoundError()

	require.Equal(t, http.StatusBadRequest, apiErr.StatusCode)
	require.Equal(t, ErrorCodePreviousResponseNotFound, apiErr.GetErrorCode())
	require.True(t, IsSkipRetryError(apiErr))
	require.False(t, IsRecordErrorLog(apiErr))

	openAIError := apiErr.ToOpenAIError()
	require.Equal(t, "invalid_request_error", openAIError.Type)
	require.Equal(t, "previous_response_id", openAIError.Param)
	require.Equal(t, "previous_response_not_found", openAIError.Code)
	require.Equal(t, ErrPreviousResponseUnsupported.Error(), openAIError.Message)
}
