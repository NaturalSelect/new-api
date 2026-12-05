package common

const (
	UpstreamContinuationIncremental = "incremental"
	UpstreamContinuationFull        = "full"
)

// NOTE: Empty means the request continues nothing, so its log carries no continuation at all.
func UpstreamContinuationOf(continued, incremental bool) string {
	switch {
	case incremental:
		return UpstreamContinuationIncremental
	case continued:
		return UpstreamContinuationFull
	}
	return ""
}
