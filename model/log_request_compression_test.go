package model

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newLogTestContext(encoding string) *gin.Context {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	if encoding != "" {
		common.SetContextKey(c, constant.ContextKeyRequestContentEncoding, encoding)
	}
	return c
}

func lastLogOther(t *testing.T) map[string]interface{} {
	t.Helper()
	var log Log
	require.NoError(t, LOG_DB.Order("id desc").First(&log).Error)
	return decodeJSONObject(t, log.Other)
}

func TestRecordConsumeLog_RecordsInboundRequestCompression(t *testing.T) {
	truncateTables(t)

	RecordConsumeLog(newLogTestContext("zstd"), 1, RecordConsumeLogParams{
		ModelName: "gpt-4o",
		Other:     map[string]interface{}{"request_path": "/v1/chat/completions"},
	})
	other := lastLogOther(t)
	assert.Equal(t, "zstd", other["request_compression"])
	assert.Equal(t, "/v1/chat/completions", other["request_path"])
}

func TestRecordConsumeLog_OmitsRequestCompressionForPlainRequest(t *testing.T) {
	truncateTables(t)

	RecordConsumeLog(newLogTestContext(""), 1, RecordConsumeLogParams{ModelName: "gpt-4o"})
	assert.NotContains(t, lastLogOther(t), "request_compression")
}

func TestRecordConsumeLog_RecordsRequestCompressionWithoutOtherInfo(t *testing.T) {
	truncateTables(t)

	RecordConsumeLog(newLogTestContext("gzip"), 1, RecordConsumeLogParams{ModelName: "gpt-4o"})
	assert.Equal(t, "gzip", lastLogOther(t)["request_compression"])
}

func TestRecordErrorLog_RecordsInboundRequestCompression(t *testing.T) {
	truncateTables(t)

	RecordErrorLog(newLogTestContext("br"), 1, 2, "gpt-4o", "token", "boom", 3, 0, false, "default",
		map[string]interface{}{"status_code": 500})
	other := lastLogOther(t)
	assert.Equal(t, "br", other["request_compression"])
	assert.EqualValues(t, 500, other["status_code"])
}
