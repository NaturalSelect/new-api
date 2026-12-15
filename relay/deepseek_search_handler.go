package relay

import (
	"errors"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relay/channel/deepseek"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
)

func DeepSeekToolHelper(c *gin.Context, info *relaycommon.RelayInfo) *types.NewAPIError {
	info.InitChannelMeta(c)
	if info.ApiType != constant.APITypeDeepSeek {
		return types.NewError(errors.New("DeepSeek tools require a DeepSeek channel"), types.ErrorCodeInvalidApiType)
	}
	if apiErr := service.ReserveDeepSeekToolQuota(c, info); apiErr != nil {
		return apiErr
	}
	storage, err := common.GetBodyStorage(c)
	if err != nil {
		return types.NewError(err, types.ErrorCodeReadRequestBodyFailed, types.ErrOptionWithSkipRetry())
	}
	info.UpstreamRequestBodySize = storage.Size()
	adaptor := GetAdaptor(info.ApiType)
	adaptor.Init(info)
	c.Set(common.UpstreamRequestIdKey, "")
	response, err := adaptor.DoRequest(c, info, common.ReaderOnly(storage))
	if err != nil {
		return types.NewOpenAIError(err, types.ErrorCodeDoRequestFailed, http.StatusBadGateway)
	}
	resp := response.(*http.Response)
	info.SetFirstResponseTime()
	if id := resp.Header.Get("X-Request-Id"); id != "" {
		c.Set(common.UpstreamRequestIdKey, id)
	}
	if resp.StatusCode != http.StatusOK {
		var apiErr *types.NewAPIError
		if info.RelayFormat == types.RelayFormatDeepSeekFetch {
			apiErr = deepseek.FetchError(resp)
		} else {
			apiErr = service.RelayErrorHandler(c.Request.Context(), resp, false)
			// NOTE: Error and retry logs must not include queries echoed by the upstream.
			apiErr.SetMessage("DeepSeek search failed: " + resp.Status)
		}
		service.ResetStatusCode(apiErr, c.GetString("status_code_mapping"))
		return apiErr
	}
	readResponse := deepseek.ReadSearchResponse
	if info.RelayFormat == types.RelayFormatDeepSeekFetch {
		readResponse = deepseek.ReadFetchResponse
	}
	body, resultCount, err := readResponse(resp)
	if err != nil {
		return types.NewOpenAIError(err, types.ErrorCodeBadResponse, http.StatusBadGateway)
	}
	if err := service.PostDeepSeekToolConsumeQuota(c, info, resultCount); err != nil {
		return types.NewError(err, types.ErrorCodeUpdateDataError, types.ErrOptionWithSkipRetry())
	}
	service.IOCopyBytesGracefully(c, resp, body)
	return nil
}
