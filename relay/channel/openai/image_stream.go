package openai

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// imageStreamTally follows the image_generation.* / image_edit.* SSE events of one request.
type imageStreamTally struct {
	usage           dto.Usage
	hasUsage        bool
	partialImages   int
	completedImages int
}

func (t *imageStreamTally) observe(eventType string, data string) {
	switch {
	case strings.HasSuffix(eventType, ".partial_image"):
		t.partialImages++
	case strings.HasSuffix(eventType, ".completed"):
		t.completedImages++
		t.addCompletedUsage(gjson.Get(data, "usage"))
	}
}

func (t *imageStreamTally) addCompletedUsage(usageJSON gjson.Result) {
	if !usageJSON.IsObject() {
		return
	}
	var usage dto.Usage
	if err := common.UnmarshalJsonStr(usageJSON.Raw, &usage); err != nil {
		return
	}
	normalizeImageUsage(&usage)
	t.usage.PromptTokens += usage.PromptTokens
	t.usage.CompletionTokens += usage.CompletionTokens
	t.usage.TotalTokens += usage.TotalTokens
	t.usage.PromptTokensDetails.ImageTokens += usage.PromptTokensDetails.ImageTokens
	t.usage.PromptTokensDetails.TextTokens += usage.PromptTokensDetails.TextTokens
	t.hasUsage = true
}

func (t *imageStreamTally) billedUsage(info *relaycommon.RelayInfo) *dto.Usage {
	if t.hasUsage {
		usage := t.usage
		return &usage
	}
	// NOTE: Without a completed event the preview images are the only output known to have been produced.
	usage := &dto.Usage{
		PromptTokens:     info.GetEstimatePromptTokens(),
		CompletionTokens: t.partialImages * operation_setting.GPTImagePartialImageOutputTokens,
	}
	usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
	return usage
}

func OpenaiImageStreamHandler(c *gin.Context, info *relaycommon.RelayInfo, resp *http.Response) (*dto.Usage, *types.NewAPIError) {
	if resp == nil || resp.Body == nil {
		logger.LogError(c, "invalid response or response body")
		return nil, types.NewError(fmt.Errorf("invalid response"), types.ErrorCodeBadResponse)
	}

	defer service.CloseResponseBodyGracefully(resp)

	var tally imageStreamTally
	helper.StreamScannerHandler(c, resp, info, func(data string, sr *helper.StreamResult) {
		eventType := gjson.Get(data, "type").String()
		if eventType == "" {
			_ = helper.StringData(c, data)
			return
		}
		helper.EventChunkData(c, eventType, data)
		tally.observe(eventType, data)
	})

	if info.PriceData.UsePrice && tally.completedImages > 0 {
		info.PriceData.AddOtherRatio("n", float64(tally.completedImages))
	}
	return tally.billedUsage(info), nil
}
