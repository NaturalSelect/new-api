package helper

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestDeepSeekSearchValidation(t *testing.T) {
	for _, tc := range []struct {
		body  string
		valid bool
	}{
		{`{}`, false}, {`{"query":"  "}`, false}, {`{"query":42}`, false}, {`{"query":`, false},
		{`{"query":"` + strings.Repeat("搜", 129) + `"}`, false},
		{`{"query":"` + strings.Repeat("搜", 128) + `","ori_question":"原文"}`, true},
	} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, constant.DeepSeekSearchPath, strings.NewReader(tc.body))
		c.Request.Header.Set("Content-Type", "application/json")
		req, err := GetAndValidateRequest(c, types.RelayFormatDeepSeekSearch)
		common.CleanupBodyStorage(c)
		if !tc.valid {
			require.Error(t, err)
			continue
		}
		require.NoError(t, err)
		require.False(t, req.IsStream(c))
		require.Contains(t, req.GetTokenCountMeta().CombineText, "原文")
	}
}

func TestDeepSeekSearchRequiresFixedPrice(t *testing.T) {
	prices := ratio_setting.ModelPrice2JSONString()
	t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(prices)) })
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	info := &relaycommon.RelayInfo{RelayFormat: types.RelayFormatDeepSeekSearch, OriginModelName: constant.DeepSeekSearchModel, UsingGroup: "default"}
	info.UserSetting.AcceptUnsetRatioModel = true
	for _, price := range []string{`{}`, `{"deepseek-search":0}`, `{"deepseek-search":-1}`, `{"deepseek-search":0.0000001}`} {
		require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(price))
		_, err := ModelPriceHelper(ctx, info, 0, &types.TokenCountMeta{})
		require.ErrorContains(t, err, "per-call price")
	}
}
