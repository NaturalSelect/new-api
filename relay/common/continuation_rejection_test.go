package common

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestIsRejectedContinuationStatus(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusNotFound} {
		require.True(t, IsRejectedContinuationStatus(status), status)
	}
	for _, status := range []int{http.StatusOK, http.StatusUnauthorized, http.StatusTooManyRequests, http.StatusInternalServerError, http.StatusServiceUnavailable} {
		require.False(t, IsRejectedContinuationStatus(status), status)
	}
}
