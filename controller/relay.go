package controller

import (
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	perfmetrics "github.com/QuantumNous/new-api/pkg/perf_metrics"
	"github.com/QuantumNous/new-api/relay"
	"github.com/QuantumNous/new-api/relay/channel/typesafe"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/types"

	"github.com/bytedance/gopkg/util/gopool"
	"github.com/samber/lo"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

// retryOn429Backoff 渠道 429 原地重试之间的固定退避时长
const retryOn429Backoff = time.Second

func relayHandler(c *gin.Context, info *relaycommon.RelayInfo) *types.NewAPIError {
	var err *types.NewAPIError
	switch info.RelayMode {
	case relayconstant.RelayModeImagesGenerations, relayconstant.RelayModeImagesEdits:
		err = relay.ImageHelper(c, info)
	case relayconstant.RelayModeAudioSpeech:
		fallthrough
	case relayconstant.RelayModeAudioTranslation:
		fallthrough
	case relayconstant.RelayModeAudioTranscription:
		err = relay.AudioHelper(c, info)
	case relayconstant.RelayModeRerank:
		err = relay.RerankHelper(c, info)
	case relayconstant.RelayModeDeepSeekSearch, relayconstant.RelayModeDeepSeekFetch:
		err = relay.DeepSeekToolHelper(c, info)
	case relayconstant.RelayModeEmbeddings:
		err = relay.EmbeddingHelper(c, info)
	case relayconstant.RelayModeTypeSafeSystemOne:
		err = relay.TypeSafeHelper(c, info)
	case relayconstant.RelayModeResponses, relayconstant.RelayModeResponsesCompact:
		err = relay.ResponsesHelper(c, info)
	default:
		err = relay.TextHelper(c, info)
	}
	return err
}

func geminiRelayHandler(c *gin.Context, info *relaycommon.RelayInfo) *types.NewAPIError {
	var err *types.NewAPIError
	if strings.Contains(c.Request.URL.Path, "embed") {
		err = relay.GeminiEmbeddingHandler(c, info)
	} else {
		err = relay.GeminiHelper(c, info)
	}
	return err
}

// renderRelayError writes the final relay error to the client. Once the response is committed the HTTP
// status can no longer change, so SSE responses get an in-stream error event and anything else is left untouched.
func renderRelayError(c *gin.Context, relayFormat types.RelayFormat, ws *websocket.Conn, apiErr *types.NewAPIError) {
	renderRelayErrorWithMasking(c, relayFormat, ws, apiErr, nil)
}

func renderRelayErrorWithMasking(c *gin.Context, relayFormat types.RelayFormat, ws *websocket.Conn, apiErr *types.NewAPIError, relayMasking *service.RelayMasking) {
	common.SetContextKey(c, constant.ContextKeyRelayFailed, true)
	if relayMasking != nil && apiErr != nil {
		if restored, changed := relayMasking.Masker.RestoreText(apiErr.Error()); changed {
			errCopy := *apiErr
			errCopy.SetMessage(restored)
			apiErr = &errCopy
		}
	}
	switch {
	case relayFormat == types.RelayFormatOpenAIRealtime:
		helper.WssError(c, ws, apiErr.ToOpenAIError())
	case relayFormat == types.RelayFormatTypeSafe && !c.Writer.Written():
		typesafe.WriteError(c, apiErr)
	case !c.Writer.Written():
		// NOTE: Stream headers may have been set before the upstream answered; the error body is JSON.
		c.Writer.Header().Set("Content-Type", "application/json; charset=utf-8")
		if relayFormat == types.RelayFormatClaude {
			c.JSON(apiErr.StatusCode, gin.H{
				"type":  "error",
				"error": apiErr.ToClaudeError(),
			})
		} else {
			c.JSON(apiErr.StatusCode, gin.H{
				"error": apiErr.ToOpenAIError(),
			})
		}
	case strings.HasPrefix(c.Writer.Header().Get("Content-Type"), "text/event-stream"):
		helper.WriteStreamError(c, relayFormat, apiErr)
	default:
		logger.LogWarn(c, "relay error after response committed, skip writing error body")
	}
}

func Relay(c *gin.Context, relayFormat types.RelayFormat) {

	requestId := c.GetString(common.RequestIdKey)
	//group := common.GetContextKeyString(c, constant.ContextKeyUsingGroup)
	//originalModel := common.GetContextKeyString(c, constant.ContextKeyOriginalModel)

	var (
		newAPIError  *types.NewAPIError
		ws           *websocket.Conn
		relayMasking *service.RelayMasking
	)

	if relayFormat == types.RelayFormatOpenAIRealtime {
		var err error
		ws, err = upgrader.Upgrade(c.Writer, c.Request, nil)
		if err != nil {
			helper.WssError(c, ws, types.NewError(err, types.ErrorCodeGetChannelFailed, types.ErrOptionWithSkipRetry()).ToOpenAIError())
			return
		}
		defer ws.Close()
	}

	defer func() {
		if newAPIError != nil {
			logger.LogError(c, fmt.Sprintf("relay error: %s", common.LocalLogPreview(newAPIError.Error())))
			newAPIError.SetMessage(common.MessageWithRequestId(newAPIError.Error(), requestId))
			renderRelayErrorWithMasking(c, relayFormat, ws, newAPIError, relayMasking)
		}
	}()

	relayMode := relayconstant.Path2RelayMode(c.Request.URL.Path)
	dataMaskingEnabled, dmErr := service.ResolveTokenDataMasking(c, relayFormat, relayMode)
	if dmErr != nil {
		newAPIError = dmErr
		return
	}
	socketTurn := relaycommon.GetResponsesSocketTurn(c.Request.Context())
	if socketTurn != nil {
		if socketTurn.HandshakeTokenID != c.GetInt("token_id") || socketTurn.HandshakeDataMasking != dataMaskingEnabled {
			newAPIError = types.NewErrorWithStatusCode(errors.New("websocket token state changed, please reconnect"), types.ErrorCodeInvalidRequest, http.StatusConflict, types.ErrOptionWithSkipRetry())
			return
		}
	}
	if dataMaskingEnabled {
		var err error
		relayMasking, err = service.NewRelayMaskingForRequest(c, relayFormat)
		if err != nil {
			newAPIError = types.NewErrorWithStatusCode(err, types.ErrorCodeQueryDataError, http.StatusServiceUnavailable, types.ErrOptionWithSkipRetry())
			return
		}
	}

	if relayFormat == types.RelayFormatClaude {
		threadTurn, threadErr := service.BeginMessageThreadTurn(c)
		if threadErr != nil {
			newAPIError = threadErr
			return
		}
		if threadTurn != nil {
			finishThreadReply := relay.ObserveClientReply(c, threadTurn)
			defer func() {
				// NOTE: Runs before the error renderer above, which needs the client's own writer back.
				finishThreadReply()
				if newAPIError == nil {
					threadTurn.Commit()
				}
			}()
		}
	}

	if relayFormat == types.RelayFormatOpenAIResponses {
		conversationTurn, conversationErr := service.BeginResponsesHTTPConversationTurn(c)
		if conversationErr != nil {
			newAPIError = conversationErr
			return
		}
		if conversationTurn != nil {
			finishConversationReply := relay.ObserveClientReply(c, conversationTurn)
			defer func() {
				// NOTE: Runs before the error renderer above, which needs the client's own writer back.
				finishConversationReply()
				if newAPIError == nil {
					conversationTurn.Commit()
				}
			}()
		}
	}

	if relayMasking != nil {
		finishRestore := relay.RestoreClientReply(c, relayMasking)
		defer func() {
			if err := finishRestore(); err != nil && newAPIError == nil {
				newAPIError = types.NewError(err, types.ErrorCodeReadResponseBodyFailed, types.ErrOptionWithSkipRetry())
			}
		}()
	}

	request, err := helper.GetAndValidateRequest(c, relayFormat)
	if err != nil {
		// Map "request body too large" to 413 so clients can handle it correctly
		if common.IsRequestBodyTooLargeError(err) || errors.Is(err, common.ErrRequestBodyTooLarge) {
			newAPIError = types.NewErrorWithStatusCode(err, types.ErrorCodeReadRequestBodyFailed, http.StatusRequestEntityTooLarge, types.ErrOptionWithSkipRetry())
		} else {
			newAPIError = types.NewError(err, types.ErrorCodeInvalidRequest, types.ErrOptionWithStatusCode(http.StatusBadRequest), types.ErrOptionWithSkipRetry())
		}
		return
	}

	relayInfo, err := relaycommon.GenRelayInfo(c, relayFormat, request, ws)
	if err != nil {
		newAPIError = types.NewError(err, types.ErrorCodeGenRelayInfoFailed)
		return
	}

	if common.GetContextKeyBool(c, constant.ContextKeyEasterEggModel) {
		recordEasterEggConsumeLog(c, relayInfo)
		newAPIError = relay.EasterEggHelper(c, relayInfo)
		return
	}

	needSensitiveCheck := setting.ShouldCheckPromptSensitive()
	needCountToken := constant.CountToken
	// Avoid building huge CombineText (strings.Join) when token counting and sensitive check are both disabled.
	var meta *types.TokenCountMeta
	if needSensitiveCheck || needCountToken {
		meta = request.GetTokenCountMeta()
	} else {
		meta = fastTokenCountMetaForPricing(request)
	}

	if needSensitiveCheck && meta != nil {
		contains, words := service.CheckSensitiveText(meta.CombineText)
		if contains {
			if dataMaskingEnabled {
				logger.LogWarn(c, fmt.Sprintf("user sensitive words detected (count=%d)", len(words)))
			} else {
				logger.LogWarn(c, fmt.Sprintf("user sensitive words detected: %s", strings.Join(words, ", ")))
			}
			newAPIError = types.NewError(err, types.ErrorCodeSensitiveWordsDetected)
			return
		}
	}

	if relayMasking != nil {
		bodyStorage, bodyErr := common.GetBodyStorage(c)
		if bodyErr != nil {
			newAPIError = types.NewErrorWithStatusCode(bodyErr, types.ErrorCodeReadRequestBodyFailed, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
			return
		}
		rawBody, bodyErr := bodyStorage.Bytes()
		if bodyErr != nil {
			newAPIError = types.NewErrorWithStatusCode(bodyErr, types.ErrorCodeReadRequestBodyFailed, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
			return
		}
		maskedBody, changed, maskErr := relayMasking.MaskRequestBody(rawBody)
		if maskErr != nil {
			newAPIError = types.NewErrorWithStatusCode(maskErr, types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
			return
		}
		if changed {
			if replaceErr := common.ReplaceRequestBody(c, maskedBody); replaceErr != nil {
				newAPIError = types.NewErrorWithStatusCode(replaceErr, types.ErrorCodeReadRequestBodyFailed, http.StatusInternalServerError, types.ErrOptionWithSkipRetry())
				return
			}
			request, err = helper.GetAndValidateRequest(c, relayFormat)
			if err != nil {
				newAPIError = types.NewErrorWithStatusCode(err, types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
				return
			}
			relayInfo.Request = request
			if needCountToken {
				meta = request.GetTokenCountMeta()
			} else {
				meta = fastTokenCountMetaForPricing(request)
			}
			if socketTurn != nil && socketTurn.Continuation != nil {
				if newInput, ok := service.LastResponsesInputItems(maskedBody, socketTurn.NewItemCount); ok {
					socketTurn.Continuation.NewInput = newInput
				} else {
					socketTurn.Continuation = nil
				}
			}
		}
		middleware.CaptureMaskedTraffic(c)
	}

	tokens, err := service.EstimateRequestToken(c, meta, relayInfo)
	if err != nil {
		newAPIError = types.NewError(err, types.ErrorCodeCountTokenFailed)
		return
	}

	relayInfo.SetEstimatePromptTokens(tokens)

	priceData, err := helper.ModelPriceHelper(c, relayInfo, tokens, meta)
	if err != nil {
		newAPIError = types.NewError(err, types.ErrorCodeModelPriceError, types.ErrOptionWithStatusCode(http.StatusBadRequest))
		return
	}

	// common.SetContextKey(c, constant.ContextKeyTokenCountMeta, meta)

	if priceData.FreeModel {
		logger.LogInfo(c, fmt.Sprintf("模型 %s 免费，跳过预扣费", relayInfo.OriginModelName))
	} else {
		newAPIError = service.PreConsumeBilling(c, priceData.QuotaToPreConsume, relayInfo)
		if newAPIError != nil {
			return
		}
	}

	defer func() {
		// Only return quota if downstream failed and quota was actually pre-consumed
		if newAPIError != nil {
			newAPIError = service.NormalizeViolationFeeError(newAPIError)
			if relayInfo.Billing != nil {
				relayInfo.Billing.Refund(c)
			}
			service.ChargeViolationFeeIfNeeded(c, relayInfo, newAPIError)
		}
	}()

	retryParam := &service.RetryParam{
		Ctx:        c,
		TokenGroup: relayInfo.TokenGroup,
		ModelName:  relayInfo.OriginModelName,
		Retry:      common.GetPointer(0),
	}
	relayInfo.RetryIndex = 0
	relayInfo.LastError = nil

	for ; retryParam.GetRetry() <= common.RetryTimes; retryParam.IncreaseRetry() {
		relayInfo.RetryIndex = retryParam.GetRetry()
		channel, channelErr := getChannel(c, relayInfo, retryParam)
		if channelErr != nil {
			logger.LogError(c, channelErr.Error())
			newAPIError = channelErr
			break
		}

		addUsedChannel(c, channel.Id)
		// NOTE: 首选渠道经 getChannel 返回的是裸 Channel（无 Setting），
		// 直接 channel.GetSetting().RetryOn429 会得到零值，导致 429 原地重试永不触发。
		// 中间件（distributor / SetupContextForSelectedChannel）已把渠道设置写入 context，从 context 读取即可。
		inPlaceMax := channelInPlace429Max(c, channel)
		var bodyStorage common.BodyStorage
		var bodyErr error

		for inPlaceAttempt := 0; ; inPlaceAttempt++ {
			bodyStorage, bodyErr = common.GetBodyStorage(c)
			if bodyErr != nil {
				// Ensure consistent 413 for oversized bodies even when error occurs later (e.g., retry path)
				if common.IsRequestBodyTooLargeError(bodyErr) || errors.Is(bodyErr, common.ErrRequestBodyTooLarge) {
					newAPIError = types.NewErrorWithStatusCode(bodyErr, types.ErrorCodeReadRequestBodyFailed, http.StatusRequestEntityTooLarge, types.ErrOptionWithSkipRetry())
				} else {
					newAPIError = types.NewErrorWithStatusCode(bodyErr, types.ErrorCodeReadRequestBodyFailed, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
				}
				break
			}
			c.Request.Body = io.NopCloser(bodyStorage)

			switch relayFormat {
			case types.RelayFormatOpenAIRealtime:
				newAPIError = relay.WssHelper(c, relayInfo)
			case types.RelayFormatClaude:
				newAPIError = relay.ClaudeHelper(c, relayInfo)
			case types.RelayFormatGemini:
				newAPIError = geminiRelayHandler(c, relayInfo)
			case types.RelayFormatGeminiDecision:
				newAPIError = relay.GeminiDecisionHelper(c, relayInfo)
			default:
				newAPIError = relayHandler(c, relayInfo)
			}

			if newAPIError == nil {
				relayInfo.LastError = nil
				return
			}

			if newAPIError.StatusCode == http.StatusTooManyRequests && inPlaceAttempt < inPlaceMax && !helper.HasWrittenPayload(c) {
				logger.LogInfo(c, fmt.Sprintf("渠道 #%d 返回 429，原地重试 %d/%d", channel.Id, inPlaceAttempt+1, inPlaceMax))
				record429RetryConsumeLog(c, relayInfo, channel, inPlaceAttempt, inPlaceMax, common.LocalLogPreview(newAPIError.Error()))
				select {
				case <-time.After(retryOn429Backoff):
				case <-c.Request.Context().Done():
				}
				continue
			}
			break
		}
		// NOTE: bodyErr != nil 说明 GetBodyStorage 失败(如 413)，需同时跳出外层循环
		if bodyErr != nil {
			break
		}

		newAPIError = service.NormalizeViolationFeeError(newAPIError)
		relayInfo.LastError = newAPIError

		channelError := *types.NewChannelError(channel.Id, channel.Type, channel.Name, channel.ChannelInfo.IsMultiKey, common.GetContextKeyString(c, constant.ContextKeyChannelKey), channel.GetAutoBan())
		processChannelError(c, channelError, newAPIError)
		recordContentPolicyWarning(c, relayInfo, channelError, newAPIError)

		if !shouldRetry(c, newAPIError, common.RetryTimes-retryParam.GetRetry()) {
			break
		}
	}

	useChannel := c.GetStringSlice("use_channel")
	if len(useChannel) > 1 {
		retryLogStr := fmt.Sprintf("重试：%s", strings.Trim(strings.Join(strings.Fields(fmt.Sprint(useChannel)), "->"), "[]"))
		logger.LogInfo(c, retryLogStr)
	}
	if newAPIError != nil {
		gopool.Go(func() {
			perfmetrics.RecordRelaySample(relayInfo, false, 0)
		})
	}
}

var upgrader = websocket.Upgrader{
	Subprotocols: []string{"realtime"}, // WS 握手支持的协议，如果有使用 Sec-WebSocket-Protocol，则必须在此声明对应的 Protocol TODO add other protocol
	CheckOrigin: func(r *http.Request) bool {
		return true // 允许跨域
	},
}

// RelayResponsesSocket serves the Responses API over WebSocket. turnHandler is the engine that
// handles the POST /v1/responses request each response.create frame is turned into.
func RelayResponsesSocket(c *gin.Context, turnHandler http.Handler) {
	if _, dmErr := service.ResolveTokenDataMasking(c, types.RelayFormatOpenAIResponses, relayconstant.RelayModeResponses); dmErr != nil {
		c.JSON(dmErr.StatusCode, gin.H{"error": dmErr.ToOpenAIError()})
		return
	}
	ws, err := upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		// NOTE: Upgrade has already written the HTTP error response.
		return
	}
	defer ws.Close()
	relay.ServeResponsesSocket(c, ws, turnHandler)
}

func addUsedChannel(c *gin.Context, channelId int) {
	useChannel := c.GetStringSlice("use_channel")
	useChannel = append(useChannel, fmt.Sprintf("%d", channelId))
	c.Set("use_channel", useChannel)
}

func fastTokenCountMetaForPricing(request dto.Request) *types.TokenCountMeta {
	if request == nil {
		return &types.TokenCountMeta{}
	}
	meta := &types.TokenCountMeta{
		TokenType: types.TokenTypeTokenizer,
	}
	switch r := request.(type) {
	case *dto.GeneralOpenAIRequest:
		maxCompletionTokens := lo.FromPtrOr(r.MaxCompletionTokens, uint(0))
		maxTokens := lo.FromPtrOr(r.MaxTokens, uint(0))
		if maxCompletionTokens > maxTokens {
			meta.MaxTokens = int(maxCompletionTokens)
		} else {
			meta.MaxTokens = int(maxTokens)
		}
	case *dto.OpenAIResponsesRequest:
		meta.MaxTokens = int(lo.FromPtrOr(r.MaxOutputTokens, uint(0)))
	case *dto.ClaudeRequest:
		meta.MaxTokens = int(lo.FromPtr(r.MaxTokens))
	case *dto.ImageRequest:
		// Pricing for image requests depends on ImagePriceRatio; safe to compute even when CountToken is disabled.
		return r.GetTokenCountMeta()
	default:
		// Best-effort: leave CombineText empty to avoid large allocations.
	}
	return meta
}

func getChannel(c *gin.Context, info *relaycommon.RelayInfo, retryParam *service.RetryParam) (*model.Channel, *types.NewAPIError) {
	if info.ChannelMeta == nil {
		autoBan := c.GetBool("auto_ban")
		autoBanInt := 1
		if !autoBan {
			autoBanInt = 0
		}
		return &model.Channel{
			Id:      c.GetInt("channel_id"),
			Type:    c.GetInt("channel_type"),
			Name:    c.GetString("channel_name"),
			AutoBan: &autoBanInt,
		}, nil
	}
	channel, selectGroup, err := service.CacheGetRandomSatisfiedChannel(retryParam)

	info.PriceData.GroupRatioInfo = helper.HandleGroupRatio(c, info)

	if err != nil {
		return nil, types.NewError(fmt.Errorf("获取分组 %s 下模型 %s 的可用渠道失败（retry）: %s", selectGroup, info.OriginModelName, err.Error()), types.ErrorCodeGetChannelFailed, types.ErrOptionWithSkipRetry())
	}
	if channel == nil {
		return nil, types.NewError(fmt.Errorf("分组 %s 下模型 %s 的可用渠道不存在（retry）", selectGroup, info.OriginModelName), types.ErrorCodeGetChannelFailed, types.ErrOptionWithSkipRetry())
	}

	newAPIError := middleware.SetupContextForSelectedChannel(c, channel, info.OriginModelName)
	if newAPIError != nil {
		return nil, newAPIError
	}
	return channel, nil
}

// channelInPlace429Max 取得当前渠道的 429 原地重试上限。
// 优先使用中间件写入 context 的渠道设置（首选渠道在 getChannel 中是裸 Channel，没有 Setting）；
// 若 context 中没有（如 channel test 等无 distributor 的路径），回退到 channel.GetSetting()。
func channelInPlace429Max(c *gin.Context, channel *model.Channel) int {
	if cs, ok := common.GetContextKeyType[dto.ChannelSettings](c, constant.ContextKeyChannelSetting); ok {
		return cs.RetryOn429
	}
	return channel.GetSetting().RetryOn429
}

// record429RetryConsumeLog 在 429 触发原地重试时，向使用日志（consume log）写入一条失败记录，
// 便于在「使用日志」面板查看 429 限流与重试情况。Quota 记为 0（限流未消耗额度）。
func record429RetryConsumeLog(c *gin.Context, info *relaycommon.RelayInfo, channel *model.Channel, inPlaceAttempt, inPlaceMax int, message string) {
	if !common.LogConsumeEnabled {
		return
	}
	content := fmt.Sprintf("渠道 #%d 返回 429，原地重试 %d/%d：%s", channel.Id, inPlaceAttempt+1, inPlaceMax, message)
	other := map[string]interface{}{
		"status_code":  http.StatusTooManyRequests,
		"channel_id":   channel.Id,
		"channel_name": channel.Name,
		"channel_type": channel.Type,
		"is_429_retry": true,
		"retry_index":  inPlaceAttempt + 1,
		"retry_max":    inPlaceMax,
		"request_path": func() string {
			if c.Request != nil && c.Request.URL != nil {
				return c.Request.URL.Path
			}
			return ""
		}(),
	}
	model.RecordConsumeLog(c, info.UserId, model.RecordConsumeLogParams{
		ChannelId:        channel.Id,
		PromptTokens:     0,
		CompletionTokens: 0,
		ModelName:        info.OriginModelName,
		TokenName:        c.GetString("token_name"),
		Quota:            0,
		Content:          content,
		TokenId:          info.TokenId,
		UseTimeSeconds:   int(time.Since(info.StartTime).Seconds()),
		IsStream:         info.IsStream,
		Group:            info.UsingGroup,
		Other:            other,
	})
}

// recordEasterEggConsumeLog 命中彩蛋模型时记录一条 quota=0 的消费日志，
// 便于在使用日志与模型用量统计中正常显示，但不产生任何真实计费副作用。
func recordEasterEggConsumeLog(c *gin.Context, info *relaycommon.RelayInfo) {
	if !common.LogConsumeEnabled {
		return
	}
	model.RecordConsumeLog(c, info.UserId, model.RecordConsumeLogParams{
		ChannelId:        0,
		PromptTokens:     0,
		CompletionTokens: 0,
		ModelName:        info.OriginModelName,
		TokenName:        c.GetString("token_name"),
		Quota:            0,
		Content:          "奶龙彩蛋模型触发，未实际请求上游渠道，不计费",
		TokenId:          info.TokenId,
		UseTimeSeconds:   int(time.Since(info.StartTime).Seconds()),
		IsStream:         info.IsStream,
		Group:            info.UsingGroup,
		Other: map[string]interface{}{
			"easter_egg": true,
		},
	})
}

func shouldRetry(c *gin.Context, openaiErr *types.NewAPIError, retryTimes int) bool {
	if openaiErr == nil {
		return false
	}
	if helper.HasWrittenPayload(c) {
		return false
	}
	if service.ShouldSkipRetryAfterChannelAffinityFailure(c) {
		return false
	}
	if types.IsChannelError(openaiErr) {
		return true
	}
	if types.IsSkipRetryError(openaiErr) {
		return false
	}
	if retryTimes <= 0 {
		return false
	}
	if _, ok := c.Get("specific_channel_id"); ok {
		return false
	}
	code := openaiErr.StatusCode
	if code >= 200 && code < 300 {
		return false
	}
	if code < 100 || code > 599 {
		return true
	}
	if operation_setting.IsAlwaysSkipRetryCode(openaiErr.GetErrorCode()) {
		return false
	}
	return operation_setting.ShouldRetryByStatusCode(code)
}

func processChannelError(c *gin.Context, channelError types.ChannelError, err *types.NewAPIError) {
	logger.LogError(c, fmt.Sprintf("channel error (channel #%d, status code: %d): %s", channelError.ChannelId, err.StatusCode, common.LocalLogPreview(err.Error())))
	// 不要使用context获取渠道信息，异步处理时可能会出现渠道信息不一致的情况
	// do not use context to get channel info, there may be inconsistent channel info when processing asynchronously
	if service.ShouldDisableChannel(err) && channelError.AutoBan {
		gopool.Go(func() {
			service.DisableChannel(channelError, err.ErrorWithStatusCode())
		})
	}

	if constant.ErrorLogEnabled && types.IsRecordErrorLog(err) {
		// 保存错误日志到mysql中
		userId := c.GetInt("id")
		tokenName := c.GetString("token_name")
		modelName := c.GetString("original_model")
		tokenId := c.GetInt("token_id")
		userGroup := c.GetString("group")
		channelId := c.GetInt("channel_id")
		other := make(map[string]interface{})
		if c.Request != nil && c.Request.URL != nil {
			other["request_path"] = c.Request.URL.Path
		}
		other["error_type"] = err.GetErrorType()
		other["error_code"] = err.GetErrorCode()
		other["status_code"] = err.StatusCode
		other["channel_id"] = channelId
		other["channel_name"] = c.GetString("channel_name")
		other["channel_type"] = c.GetInt("channel_type")
		adminInfo := make(map[string]interface{})
		adminInfo["use_channel"] = c.GetStringSlice("use_channel")
		isMultiKey := common.GetContextKeyBool(c, constant.ContextKeyChannelIsMultiKey)
		if isMultiKey {
			adminInfo["is_multi_key"] = true
			adminInfo["multi_key_index"] = common.GetContextKeyInt(c, constant.ContextKeyChannelMultiKeyIndex)
		}
		service.AppendChannelAffinityAdminInfo(c, adminInfo)
		other["admin_info"] = adminInfo
		startTime := common.GetContextKeyTime(c, constant.ContextKeyRequestStartTime)
		if startTime.IsZero() {
			startTime = time.Now()
		}
		useTimeSeconds := int(time.Since(startTime).Seconds())
		model.RecordErrorLog(c, userId, channelId, modelName, tokenName, err.MaskSensitiveErrorWithStatusCode(), tokenId, useTimeSeconds, common.GetContextKeyBool(c, constant.ContextKeyIsStream), userGroup, other)
	}

}

// recordContentPolicyWarning detects upstream content-policy rejections (e.g. OpenAI's
// "your prompt was flagged as potentially violating our usage policy") and persists the
// complete original request — including the full raw body and prompt text — into
// WarningLog for later investigation. Every field is read from c/info/channelError
// synchronously here, before handing off to a goroutine, since c becomes invalid once
// the request ends and common.CleanupBodyStorage(c) closes the cached body storage.
func recordContentPolicyWarning(c *gin.Context, info *relaycommon.RelayInfo, channelError types.ChannelError, err *types.NewAPIError) {
	if !constant.WarningLogEnabled {
		return
	}
	if common.GetContextKeyBool(c, constant.ContextKeyWarningLogRecorded) {
		return
	}
	matched, keyword := service.MatchContentPolicyWarning(err)
	if !matched {
		return
	}
	common.SetContextKey(c, constant.ContextKeyWarningLogRecorded, true)

	requestPath := ""
	if c.Request != nil && c.Request.URL != nil {
		requestPath = c.Request.URL.Path
	}
	requestBody, bodySize := readWarningLogRequestBody(c)

	other := map[string]interface{}{
		"retry_index": info.RetryIndex,
		"use_channel": c.GetStringSlice("use_channel"),
	}
	if common.GetContextKeyBool(c, constant.ContextKeyChannelIsMultiKey) {
		other["is_multi_key"] = true
		other["multi_key_index"] = common.GetContextKeyInt(c, constant.ContextKeyChannelMultiKeyIndex)
	}

	entry := &model.WarningLog{
		CreatedAt:         common.GetTimestamp(),
		UserId:            info.UserId,
		Username:          c.GetString("username"),
		TokenId:           info.TokenId,
		TokenName:         c.GetString("token_name"),
		ChannelId:         channelError.ChannelId,
		ChannelName:       channelError.ChannelName,
		ChannelType:       channelError.ChannelType,
		ModelName:         info.OriginModelName,
		Group:             info.UsingGroup,
		Ip:                c.ClientIP(),
		RequestId:         c.GetString(common.RequestIdKey),
		UpstreamRequestId: c.GetString(common.UpstreamRequestIdKey),
		StatusCode:        err.StatusCode,
		ErrorCode:         string(err.GetErrorCode()),
		MatchedKeyword:    keyword,
		ErrorMessage:      err.Error(),
		RequestPath:       requestPath,
		PromptText:        warningLogPromptText(info),
		RequestBody:       requestBody,
		BodySize:          bodySize,
		Other:             common.MapToJsonStr(other),
	}

	gopool.Go(func() {
		model.RecordWarningLog(entry)
	})
}

// readWarningLogRequestBody reads the complete cached request body for WarningLog
// capture. This feature exists specifically to preserve the full original request for
// investigation, so the body is never truncated.
func readWarningLogRequestBody(c *gin.Context) (body string, size int64) {
	bs, err := common.GetBodyStorage(c)
	if err != nil {
		return "", 0
	}
	data, err := bs.Bytes()
	if err != nil {
		return "", bs.Size()
	}
	return string(data), bs.Size()
}

// warningLogPromptText extracts the same prompt text used for token counting/sensitive
// checking (see the needSensitiveCheck path above in Relay), reused here so the warning
// log carries the prompt without a second extraction pass. Returns "" for relay paths
// that never attach a parsed request, such as Task relay (MJ/Suno/video).
func warningLogPromptText(info *relaycommon.RelayInfo) string {
	if info == nil || info.Request == nil {
		return ""
	}
	meta := info.Request.GetTokenCountMeta()
	if meta == nil {
		return ""
	}
	return meta.CombineText
}

func RelayMidjourney(c *gin.Context) {
	relayInfo, err := relaycommon.GenRelayInfo(c, types.RelayFormatMjProxy, nil, nil)

	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"description": fmt.Sprintf("failed to generate relay info: %s", err.Error()),
			"type":        "upstream_error",
			"code":        4,
		})
		return
	}

	var mjErr *dto.MidjourneyResponse
	switch relayInfo.RelayMode {
	case relayconstant.RelayModeMidjourneyNotify:
		mjErr = relay.RelayMidjourneyNotify(c)
	case relayconstant.RelayModeMidjourneyTaskFetch, relayconstant.RelayModeMidjourneyTaskFetchByCondition:
		mjErr = relay.RelayMidjourneyTask(c, relayInfo.RelayMode)
	case relayconstant.RelayModeMidjourneyTaskImageSeed:
		mjErr = relay.RelayMidjourneyTaskImageSeed(c)
	case relayconstant.RelayModeSwapFace:
		mjErr = relay.RelaySwapFace(c, relayInfo)
	default:
		mjErr = relay.RelayMidjourneySubmit(c, relayInfo)
	}
	//err = relayMidjourneySubmit(c, relayMode)
	log.Println(mjErr)
	if mjErr != nil {
		statusCode := http.StatusBadRequest
		if mjErr.Code == 30 {
			mjErr.Result = "当前分组负载已饱和，请稍后再试，或升级账户以提升服务质量。"
			statusCode = http.StatusTooManyRequests
		}
		c.JSON(statusCode, gin.H{
			"description": fmt.Sprintf("%s %s", mjErr.Description, mjErr.Result),
			"type":        "upstream_error",
			"code":        mjErr.Code,
		})
		channelId := c.GetInt("channel_id")
		logger.LogError(c, fmt.Sprintf("relay error (channel #%d, status code %d): %s", channelId, statusCode, fmt.Sprintf("%s %s", mjErr.Description, mjErr.Result)))
	}
}

func RelayNotImplemented(c *gin.Context) {
	err := types.OpenAIError{
		Message: "API not implemented",
		Type:    "new_api_error",
		Param:   "",
		Code:    "api_not_implemented",
	}
	c.JSON(http.StatusNotImplemented, gin.H{
		"error": err,
	})
}

func RelayNotFound(c *gin.Context) {
	err := types.OpenAIError{
		Message: fmt.Sprintf("Invalid URL (%s %s)", c.Request.Method, c.Request.URL.Path),
		Type:    "invalid_request_error",
		Param:   "",
		Code:    "",
	}
	c.JSON(http.StatusNotFound, gin.H{
		"error": err,
	})
}

func RelayTaskFetch(c *gin.Context) {
	relayInfo, err := relaycommon.GenRelayInfo(c, types.RelayFormatTask, nil, nil)
	if err != nil {
		c.JSON(http.StatusInternalServerError, &dto.TaskError{
			Code:       "gen_relay_info_failed",
			Message:    err.Error(),
			StatusCode: http.StatusInternalServerError,
		})
		return
	}
	if taskErr := relay.RelayTaskFetch(c, relayInfo.RelayMode); taskErr != nil {
		respondTaskError(c, taskErr)
	}
}

func RelayTask(c *gin.Context) {
	relayInfo, err := relaycommon.GenRelayInfo(c, types.RelayFormatTask, nil, nil)
	if err != nil {
		c.JSON(http.StatusInternalServerError, &dto.TaskError{
			Code:       "gen_relay_info_failed",
			Message:    err.Error(),
			StatusCode: http.StatusInternalServerError,
		})
		return
	}

	if taskErr := relay.ResolveOriginTask(c, relayInfo); taskErr != nil {
		respondTaskError(c, taskErr)
		return
	}

	var result *relay.TaskSubmitResult
	var taskErr *dto.TaskError
	defer func() {
		if taskErr != nil && relayInfo.Billing != nil {
			relayInfo.Billing.Refund(c)
		}
	}()

	retryParam := &service.RetryParam{
		Ctx:        c,
		TokenGroup: relayInfo.TokenGroup,
		ModelName:  relayInfo.OriginModelName,
		Retry:      common.GetPointer(0),
	}

	for ; retryParam.GetRetry() <= common.RetryTimes; retryParam.IncreaseRetry() {
		var channel *model.Channel

		if lockedCh, ok := relayInfo.LockedChannel.(*model.Channel); ok && lockedCh != nil {
			channel = lockedCh
			if retryParam.GetRetry() > 0 {
				if setupErr := middleware.SetupContextForSelectedChannel(c, channel, relayInfo.OriginModelName); setupErr != nil {
					taskErr = service.TaskErrorWrapperLocal(setupErr.Err, "setup_locked_channel_failed", http.StatusInternalServerError)
					break
				}
			}
		} else {
			var channelErr *types.NewAPIError
			channel, channelErr = getChannel(c, relayInfo, retryParam)
			if channelErr != nil {
				logger.LogError(c, channelErr.Error())
				taskErr = service.TaskErrorWrapperLocal(channelErr.Err, "get_channel_failed", http.StatusInternalServerError)
				break
			}
		}

		addUsedChannel(c, channel.Id)
		// NOTE: 首选渠道经 getChannel 返回的是裸 Channel（无 Setting），
		// 直接 channel.GetSetting().RetryOn429 会得到零值，导致 429 原地重试永不触发。
		// 中间件（distributor / SetupContextForSelectedChannel）已把渠道设置写入 context，从 context 读取即可。
		inPlaceMax := channelInPlace429Max(c, channel)
		var bodyStorage common.BodyStorage
		var bodyErr error

		for inPlaceAttempt := 0; ; inPlaceAttempt++ {
			bodyStorage, bodyErr = common.GetBodyStorage(c)
			if bodyErr != nil {
				if common.IsRequestBodyTooLargeError(bodyErr) || errors.Is(bodyErr, common.ErrRequestBodyTooLarge) {
					taskErr = service.TaskErrorWrapperLocal(bodyErr, "read_request_body_failed", http.StatusRequestEntityTooLarge)
				} else {
					taskErr = service.TaskErrorWrapperLocal(bodyErr, "read_request_body_failed", http.StatusBadRequest)
				}
				break
			}
			c.Request.Body = io.NopCloser(bodyStorage)

			result, taskErr = relay.RelayTaskSubmit(c, relayInfo)
			if taskErr == nil {
				break
			}

			if taskErr.StatusCode == http.StatusTooManyRequests && inPlaceAttempt < inPlaceMax {
				logger.LogInfo(c, fmt.Sprintf("渠道 #%d 返回 429，Task 原地重试 %d/%d", channel.Id, inPlaceAttempt+1, inPlaceMax))
				_429Msg := taskErr.Message
				if _429Msg == "" && taskErr.Error != nil {
					_429Msg = taskErr.Error.Error()
				}
				record429RetryConsumeLog(c, relayInfo, channel, inPlaceAttempt, inPlaceMax, common.LocalLogPreview(_429Msg))
				select {
				case <-time.After(retryOn429Backoff):
				case <-c.Request.Context().Done():
				}
				continue
			}
			break
		}
		// NOTE: bodyErr != nil 说明 GetBodyStorage 失败(如 413)，需同时跳出外层循环
		if bodyErr != nil {
			break
		}
		if taskErr == nil {
			break
		}

		if !taskErr.LocalError {
			channelError := *types.NewChannelError(channel.Id, channel.Type, channel.Name, channel.ChannelInfo.IsMultiKey,
				common.GetContextKeyString(c, constant.ContextKeyChannelKey), channel.GetAutoBan())
			taskAPIError := types.NewOpenAIError(taskErr.Error, types.ErrorCodeBadResponseStatusCode, taskErr.StatusCode)
			processChannelError(c, channelError, taskAPIError)
			recordContentPolicyWarning(c, relayInfo, channelError, taskAPIError)
		}

		if !shouldRetryTaskRelay(c, channel.Id, taskErr, common.RetryTimes-retryParam.GetRetry()) {
			break
		}
	}

	useChannel := c.GetStringSlice("use_channel")
	if len(useChannel) > 1 {
		retryLogStr := fmt.Sprintf("重试：%s", strings.Trim(strings.Join(strings.Fields(fmt.Sprint(useChannel)), "->"), "[]"))
		logger.LogInfo(c, retryLogStr)
	}

	// ── 成功：结算 + 日志 + 插入任务 ──
	if taskErr == nil {
		if settleErr := service.SettleBilling(c, relayInfo, result.Quota); settleErr != nil {
			common.SysError("settle task billing error: " + settleErr.Error())
		}
		service.LogTaskConsumption(c, relayInfo, result.ServiceTier)

		task := model.InitTask(result.Platform, relayInfo)
		task.PrivateData.UpstreamTaskID = result.UpstreamTaskID
		task.PrivateData.BillingSource = relayInfo.BillingSource
		task.PrivateData.SubscriptionId = relayInfo.SubscriptionId
		task.PrivateData.TokenId = relayInfo.TokenId
		task.PrivateData.BillingContext = &model.TaskBillingContext{
			ModelPrice:      relayInfo.PriceData.ModelPrice,
			GroupRatio:      relayInfo.PriceData.GroupRatioInfo.GroupRatio,
			ModelRatio:      relayInfo.PriceData.ModelRatio,
			OtherRatios:     relayInfo.PriceData.OtherRatios,
			ServiceTier:     result.ServiceTier,
			OriginModelName: relayInfo.OriginModelName,
			PerCallBilling:  common.StringsContains(constant.TaskPricePatches, relayInfo.OriginModelName) || relayInfo.PriceData.UsePrice,
		}
		task.Quota = result.Quota
		task.Data = result.TaskData
		task.Action = relayInfo.Action
		if insertErr := task.Insert(); insertErr != nil {
			common.SysError("insert task error: " + insertErr.Error())
		}
	}

	if taskErr != nil {
		respondTaskError(c, taskErr)
	}
}

// respondTaskError 统一输出 Task 错误响应（含 429 限流提示改写）
func respondTaskError(c *gin.Context, taskErr *dto.TaskError) {
	if taskErr.StatusCode == http.StatusTooManyRequests {
		taskErr.Message = "当前分组上游负载已饱和，请稍后再试"
	}
	c.JSON(taskErr.StatusCode, taskErr)
}

func shouldRetryTaskRelay(c *gin.Context, channelId int, taskErr *dto.TaskError, retryTimes int) bool {
	if taskErr == nil {
		return false
	}
	if service.ShouldSkipRetryAfterChannelAffinityFailure(c) {
		return false
	}
	if retryTimes <= 0 {
		return false
	}
	if _, ok := c.Get("specific_channel_id"); ok {
		return false
	}
	if taskErr.StatusCode == http.StatusTooManyRequests {
		return true
	}
	if taskErr.StatusCode == 307 {
		return true
	}
	if taskErr.StatusCode/100 == 5 {
		// 超时不重试
		if operation_setting.IsAlwaysSkipRetryStatusCode(taskErr.StatusCode) {
			return false
		}
		return true
	}
	if taskErr.StatusCode == http.StatusBadRequest {
		return false
	}
	if taskErr.StatusCode == 408 {
		// azure处理超时不重试
		return false
	}
	if taskErr.LocalError {
		return false
	}
	if taskErr.StatusCode/100 == 2 {
		return false
	}
	return true
}
