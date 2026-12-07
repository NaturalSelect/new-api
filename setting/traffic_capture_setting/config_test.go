package traffic_capture_setting

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestShouldRecord(t *testing.T) {
	tests := []struct {
		name     string
		setting  TrafficCaptureSetting
		userId   int
		failed   bool
		expected bool
	}{
		{"disabled records nothing", TrafficCaptureSetting{RecordMode: RecordModeAll}, 5, true, false},
		{"all mode records a success", TrafficCaptureSetting{Enabled: true, RecordMode: RecordModeAll}, 5, false, true},
		{"failed mode skips a success", TrafficCaptureSetting{Enabled: true, RecordMode: RecordModeFailed}, 5, false, false},
		{"failed mode records a failure", TrafficCaptureSetting{Enabled: true, RecordMode: RecordModeFailed}, 5, true, true},
		{"empty allow-list means every user", TrafficCaptureSetting{Enabled: true, RecordMode: RecordModeAll, UserIds: []int{}}, 5, false, true},
		{"user inside the allow-list", TrafficCaptureSetting{Enabled: true, RecordMode: RecordModeAll, UserIds: []int{1, 5}}, 5, false, true},
		{"user outside the allow-list", TrafficCaptureSetting{Enabled: true, RecordMode: RecordModeAll, UserIds: []int{1, 2}}, 5, false, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.expected, tc.setting.ShouldRecord(tc.userId, tc.failed))
		})
	}
}
