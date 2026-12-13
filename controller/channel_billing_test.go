package controller

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

func TestDeepSeekBalanceUSDInvalidRate(t *testing.T) {
	var response DeepSeekUsageResponse
	require.NoError(t, common.UnmarshalJsonStr(`{"balance_infos":[{"currency":"CNY","total_balance":"7.30"}]}`, &response))

	_, err := response.balanceUSD(0)
	require.Error(t, err)
}

func TestDeepSeekBalanceUSD(t *testing.T) {
	tests := []struct {
		name    string
		infos   string
		want    float64
		wantErr bool
	}{
		{
			name:  "zero USD before CNY",
			infos: `[{"currency":"USD","total_balance":"0.00"},{"currency":"CNY","total_balance":"14.60"}]`,
			want:  2,
		},
		{
			name:  "zero CNY before USD",
			infos: `[{"currency":"CNY","total_balance":"0.00"},{"currency":"USD","total_balance":"1.25"}]`,
			want:  1.25,
		},
		{
			name:  "both currencies funded",
			infos: `[{"currency":"CNY","total_balance":"14.60"},{"currency":"USD","total_balance":"1.25"}]`,
			want:  3.25,
		},
		{
			name:  "CNY total already includes grants and top ups",
			infos: `[{"currency":"CNY","total_balance":"7.30","granted_balance":"2.30","topped_up_balance":"5.00"}]`,
			want:  1,
		},
		{
			name:  "USD only",
			infos: `[{"currency":"USD","total_balance":"0.75"}]`,
			want:  0.75,
		},
		{
			name:  "CNY debt retains its sign after conversion",
			infos: `[{"currency":"CNY","total_balance":"-3.65"}]`,
			want:  -0.5,
		},
		{
			name:  "zero CNY before USD debt",
			infos: `[{"currency":"CNY","total_balance":"0"},{"currency":"USD","total_balance":"-0.25"}]`,
			want:  -0.25,
		},
		{
			name:  "both currencies in debt",
			infos: `[{"currency":"USD","total_balance":"-0.25"},{"currency":"CNY","total_balance":"-7.30"}]`,
			want:  -1.25,
		},
		{
			name:  "CNY credit exceeds USD debt",
			infos: `[{"currency":"USD","total_balance":"-0.25"},{"currency":"CNY","total_balance":"7.30"}]`,
			want:  0.75,
		},
		{
			name:  "CNY debt exceeds USD credit",
			infos: `[{"currency":"CNY","total_balance":"-7.30"},{"currency":"USD","total_balance":"0.25"}]`,
			want:  -0.75,
		},
		{
			name:  "USD credit exactly offsets CNY debt",
			infos: `[{"currency":"USD","total_balance":"1.00"},{"currency":"CNY","total_balance":"-7.30"}]`,
			want:  0,
		},
		{
			name:  "both currencies depleted",
			infos: `[{"currency":"CNY","total_balance":"0"},{"currency":"USD","total_balance":"0"}]`,
		},
		{
			name:    "no supported currency",
			infos:   `[{"currency":"EUR","total_balance":"10"}]`,
			wantErr: true,
		},
		{
			name:    "invalid second balance must not yield a partial total",
			infos:   `[{"currency":"USD","total_balance":"0"},{"currency":"CNY","total_balance":"invalid"}]`,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var response DeepSeekUsageResponse
			require.NoError(t, common.UnmarshalJsonStr(`{"balance_infos":`+tt.infos+`}`, &response))

			balance, err := response.balanceUSD(7.3)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.InDelta(t, tt.want, balance, 1e-9)
		})
	}
}
