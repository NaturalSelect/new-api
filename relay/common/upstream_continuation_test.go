package common

import "testing"

func TestUpstreamContinuationOf(t *testing.T) {
	tests := []struct {
		name        string
		continued   bool
		incremental bool
		want        string
	}{
		{"a request that continues nothing", false, false, ""},
		{"a continuation sent in full", true, false, UpstreamContinuationFull},
		{"a continuation sent as only what is new", true, true, UpstreamContinuationIncremental},
		{"an incremental request is a continuation even when the caller did not say so", false, true, UpstreamContinuationIncremental},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := UpstreamContinuationOf(tc.continued, tc.incremental); got != tc.want {
				t.Fatalf("UpstreamContinuationOf(%v, %v) = %q, want %q", tc.continued, tc.incremental, got, tc.want)
			}
		})
	}
}
