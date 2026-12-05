package relay

import (
	"net/http"
	"testing"

	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"

	"github.com/stretchr/testify/require"
)

func TestClaudeHelperRecordsHowAThreadContinuationWentUpstream(t *testing.T) {
	tests := []struct {
		name       string
		userID     int
		holder     *relaycommon.RelayInfo
		switchOn   bool
		body       string
		statuses   []int
		continuing string
	}{
		{"only the new messages went to the holder", 7480, threadChannelInfo(12, "sk-a", true), true, threadHelperContinueBody, []int{http.StatusTooManyRequests}, relaycommon.UpstreamContinuationIncremental},
		{"the full conversation was resent after the holder refused", 7481, threadChannelInfo(12, "sk-a", true), true, threadHelperContinueBody, []int{http.StatusNotFound, http.StatusTooManyRequests}, relaycommon.UpstreamContinuationFull},
		{"a channel without the switch got the full conversation", 7482, threadChannelInfo(99, "sk-z", false), false, threadHelperContinueBody, []int{http.StatusTooManyRequests}, relaycommon.UpstreamContinuationFull},
		{"a thread the gateway lost went upstream as it was", 7483, nil, true, threadHelperContinueBody, []int{http.StatusTooManyRequests}, relaycommon.UpstreamContinuationIncremental},
		{"a new thread continues nothing", 7484, nil, true, threadHelperCreateBody, []int{http.StatusTooManyRequests}, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.holder != nil {
				completeThreadOnChannel(t, tc.userID, tc.holder)
			}
			_, upstreamURL := startThreadUpstream(t, tc.statuses...)

			info, apiErr := runClaudeHelperForInfo(t, newThreadRequestContext(tc.userID, tc.body), upstreamURL, dto.ChannelSettings{MessageThreadsEnabled: tc.switchOn}, dto.ChannelOtherSettings{})

			require.NotNil(t, apiErr)
			require.Equal(t, tc.continuing, info.UpstreamContinuation)
		})
	}
}
