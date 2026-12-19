package controller

import (
	"io"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

func GetServiceTierSync(c *gin.Context) {
	state, err := service.GetServiceTierSync()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, state)
}

func decodeTierSyncRequest(c *gin.Context, request any) bool {
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, maxRatioConfigBytes))
	if err != nil || common.Unmarshal(body, request) != nil {
		common.ApiErrorMsg(c, "无效的服务档位同步参数")
		return false
	}
	return true
}

func PreviewServiceTierSync(c *gin.Context) {
	var request service.ServiceTierPreviewRequest
	if !decodeTierSyncRequest(c, &request) {
		return
	}
	preview, err := service.PreviewServiceTierSync(c.Request.Context(), request)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, preview)
}

func ApplyServiceTierSync(c *gin.Context) {
	var update service.ServiceTierSyncUpdate
	if !decodeTierSyncRequest(c, &update) {
		return
	}
	state, err := service.ApplyServiceTierSync(update)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, state)
}
