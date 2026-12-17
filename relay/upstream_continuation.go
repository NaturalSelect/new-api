package relay

import (
	"io"
	"net/http"

	"github.com/QuantumNous/new-api/relay/channel"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
)

// upstreamContinuation is a conversation turn whose upstream request may carry only what is new since the previous turn.
type upstreamContinuation interface {
	ShapeUpstreamBody(fullBody []byte) (body []byte, incremental bool, err error)
	RecoverRejectedContinue(statusCode int) (resendInFull bool, apiErr *types.NewAPIError)
}

// resendRejectedContinuationInFull answers an upstream that refused a request carrying only the new part of a conversation.
// It returns the response to go on with, and the closer of the body it sent, which the caller closes after the response is read.
func resendRejectedContinuationInFull(c *gin.Context, info *relaycommon.RelayInfo, adaptor channel.Adaptor, continuation upstreamContinuation, rejected *http.Response, fullJSON []byte) (*http.Response, io.Closer, *types.NewAPIError) {
	resendInFull, recoverErr := continuation.RecoverRejectedContinue(rejected.StatusCode)
	if recoverErr != nil {
		service.CloseResponseBodyGracefully(rejected)
		return nil, nil, recoverErr
	}
	if !resendInFull {
		return rejected, nil, nil
	}
	// NOTE: Upstream may no longer hold the conversation, so retry once with all of it.
	service.CloseResponseBodyGracefully(rejected)
	info.UpstreamContinuation = relaycommon.UpstreamContinuationFull
	jsonData, _, err := continuation.ShapeUpstreamBody(fullJSON)
	if err != nil {
		return nil, nil, types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
	}
	return resendUpstreamJSON(c, info, adaptor, jsonData)
}

func resendUpstreamJSON(c *gin.Context, info *relaycommon.RelayInfo, adaptor channel.Adaptor, jsonData []byte) (*http.Response, io.Closer, *types.NewAPIError) {
	body, size, closer, err := relaycommon.NewOutboundJSONBody(jsonData)
	if err != nil {
		return nil, nil, types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
	}
	info.UpstreamRequestBodySize = size
	resp, err := adaptor.DoRequest(c, info, body)
	if err != nil {
		closer.Close()
		return nil, nil, types.NewOpenAIError(err, types.ErrorCodeDoRequestFailed, http.StatusInternalServerError)
	}
	return resp.(*http.Response), closer, nil
}
