package service

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/setting/cpa_setting"
	"github.com/stretchr/testify/require"
)

func TestRunCPASyncOnceParsesCopilotMonthlyUsage(t *testing.T) {
	var gotPath, gotAuth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{
			"usage": [
				{
					"id": "copilot-id",
					"name": "copilot.json",
					"type": "copilot",
					"group": "premium_interactions",
					"usage_monthly": {"percent": 0}
				},
				{
					"id": "copilot-id",
					"name": "copilot.json (chat)",
					"type": "copilot-chat",
					"group": "chat",
					"usage_monthly": {"percent": 27, "reset_at": "2027-01-01T00:00:00Z"}
				},
				{
					"id": "claude-id",
					"name": "claude.json",
					"type": "claude",
					"usage_7d": {"percent": 12, "reset_at": "2026-12-30T00:00:00Z"},
					"usage_5h": {"percent": 3, "reset_at": "2026-12-23T05:00:00Z"}
				}
			]
		}`))
	}))
	defer server.Close()

	previousURL := cpa_setting.CPAUrl
	previousKey := cpa_setting.CPAManagementKey
	cpaCacheMutex.Lock()
	previousUsage := cpaCacheUsage
	previousUpdatedAt := cpaCacheUpdatedAt
	cpaCacheUsage = nil
	cpaCacheUpdatedAt = 0
	cpaCacheMutex.Unlock()
	t.Cleanup(func() {
		cpa_setting.CPAUrl = previousURL
		cpa_setting.CPAManagementKey = previousKey
		cpaCacheMutex.Lock()
		cpaCacheUsage = previousUsage
		cpaCacheUpdatedAt = previousUpdatedAt
		cpaCacheMutex.Unlock()
	})

	cpa_setting.CPAUrl = server.URL
	cpa_setting.CPAManagementKey = "management-key"

	err := runCPASyncOnce()
	usage, updatedAt := GetCPAUsage()

	require.NoError(t, err)
	require.Equal(t, cpaUsagePath, gotPath)
	require.Equal(t, "Bearer management-key", gotAuth)
	require.NotZero(t, updatedAt)
	require.Len(t, usage, 3)

	require.Equal(t, "premium_interactions", usage[0].Group)
	require.NotNil(t, usage[0].UsageMonthly)
	require.Equal(t, 0, usage[0].UsageMonthly.Percent)
	require.Empty(t, usage[0].UsageMonthly.ResetAt)

	require.Equal(t, "chat", usage[1].Group)
	require.NotNil(t, usage[1].UsageMonthly)
	require.Equal(t, 27, usage[1].UsageMonthly.Percent)
	require.Equal(t, "2027-01-01T00:00:00Z", usage[1].UsageMonthly.ResetAt)

	require.Nil(t, usage[2].UsageMonthly)
	require.NotNil(t, usage[2].Usage7D)
	require.NotNil(t, usage[2].Usage5H)
}
