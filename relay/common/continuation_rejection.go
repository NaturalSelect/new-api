package common

import "net/http"

// IsRejectedContinuationStatus reports whether an upstream status means it does not know the conversation an incremental request continues.
func IsRejectedContinuationStatus(statusCode int) bool {
	return statusCode == http.StatusBadRequest || statusCode == http.StatusNotFound
}
