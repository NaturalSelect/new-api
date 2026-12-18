package controller

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/stretchr/testify/require"
)

func TestServiceTierOptionHotReload(t *testing.T) {
	const key = "ServiceTierRatio"
	const raw = `{"gpt-5*":{"flex":0.5}}`
	update := setupLogOptions(t)
	saved := ratio_setting.ServiceTierRatio2JSONString()
	t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateServiceTierRatioByJSONString(saved)) })
	require.JSONEq(t, saved, common.OptionMap[key])
	require.True(t, update(key, raw))
	require.Equal(t, 0.5, ratio_setting.GetOpenAIServiceTierRatio("gpt-5.4", "flex", time.Time{}))
	require.False(t, update(key, `{"*":{"flex":-1}}`))
	require.Equal(t, raw, common.OptionMap[key])
	require.NoError(t, ratio_setting.UpdateServiceTierRatioByJSONString(`{}`))
	model.InitOptionMap()
	require.JSONEq(t, raw, ratio_setting.ServiceTierRatio2JSONString())
	require.True(t, update(key, `{}`))
	require.Equal(t, 1.0, ratio_setting.GetOpenAIServiceTierRatio("gpt-5.4", "flex", time.Time{}))
}
