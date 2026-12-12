package middleware

import (
	"bytes"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestAccessLogLevelChanges(t *testing.T) {
	var output bytes.Buffer
	out := gin.DefaultWriter
	gin.DefaultWriter = &output
	t.Cleanup(func() {
		gin.DefaultWriter = out
		common.SetLogConfig("auto", 0)
	})
	r := gin.New()
	SetUpLogger(r)
	r.GET("/ok", func(c *gin.Context) { c.Status(200) })
	r.GET("/failed", func(c *gin.Context) { c.Status(500) })
	for _, level := range []string{"info", "warn", "error"} {
		common.SetLogConfig(level, 0)
		output.Reset()
		for _, path := range []string{"/ok", "/missing", "/failed"} {
			r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", path, nil))
		}
		require.Equal(t, level == "info", strings.Contains(output.String(), "/ok"))
		require.Equal(t, level != "error", strings.Contains(output.String(), "/missing"))
		require.Contains(t, output.String(), "/failed")
	}
}
