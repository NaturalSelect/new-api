package relay

import (
	"fmt"

	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

func prepareRealtimeRequest(c *gin.Context, info *relaycommon.RelayInfo) error {
	info.InitChannelMeta(c)
	if err := helper.ModelMappedHelper(c, info, nil); err != nil {
		return err
	}
	if info.ChannelType == constant.ChannelTypeAzure || info.ChannelType == constant.ChannelTypeCustom {
		return nil
	}
	upstream := *c.Request.URL
	query := upstream.Query()
	if info.IsModelMapped {
		query.Set("model", info.UpstreamModelName)
	}
	if !info.AllowsServiceTier() {
		query.Del("service_tier")
	} else {
		info.RecordOpenAIServiceTier(query.Get("service_tier"))
	}
	upstream.RawQuery = query.Encode()
	info.RequestURLPath = upstream.RequestURI()
	return nil
}

func WssHelper(c *gin.Context, info *relaycommon.RelayInfo) (newAPIError *types.NewAPIError) {
	if err := prepareRealtimeRequest(c, info); err != nil {
		return types.NewError(err, types.ErrorCodeChannelModelMappedError, types.ErrOptionWithSkipRetry())
	}

	adaptor := GetAdaptor(info.ApiType)
	if adaptor == nil {
		return types.NewError(fmt.Errorf("invalid api type: %d", info.ApiType), types.ErrorCodeInvalidApiType, types.ErrOptionWithSkipRetry())
	}
	adaptor.Init(info)
	//var requestBody io.Reader
	//firstWssRequest, _ := c.Get("first_wss_request")
	//requestBody = bytes.NewBuffer(firstWssRequest.([]byte))

	statusCodeMappingStr := c.GetString("status_code_mapping")
	resp, err := adaptor.DoRequest(c, info, nil)
	if err != nil {
		return types.NewError(err, types.ErrorCodeDoRequestFailed)
	}

	if resp != nil {
		info.TargetWs = resp.(*websocket.Conn)
		defer info.TargetWs.Close()
	}

	usage, newAPIError := adaptor.DoResponse(c, nil, info)
	if newAPIError != nil {
		// reset status code 重置状态码
		service.ResetStatusCode(newAPIError, statusCodeMappingStr)
		return newAPIError
	}
	service.PostWssConsumeQuota(c, info, info.OriginModelName, usage.(*service.RealtimeBilling), "")
	return nil
}
