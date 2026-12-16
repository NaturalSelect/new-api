package controller

import (
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

type MigrateChannelConfigRequest struct {
	SourceChannelId int  `json:"source_channel_id" binding:"required"`
	TargetChannelId int  `json:"target_channel_id" binding:"required"`
	OverwriteName   bool `json:"overwrite_name"`
	OverwriteStatus bool `json:"overwrite_status"`
}

func MigrateChannelConfig(c *gin.Context) {
	var req MigrateChannelConfigRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiError(c, err)
		return
	}
	if req.SourceChannelId <= 0 || req.TargetChannelId <= 0 {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "source and target channel IDs must be positive",
		})
		return
	}
	if req.SourceChannelId == req.TargetChannelId {
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": "source and target channels cannot be the same",
		})
		return
	}

	updated, err := model.MigrateChannelConfig(model.MigrateChannelConfigParams{
		SourceChannelId: req.SourceChannelId,
		TargetChannelId: req.TargetChannelId,
		OverwriteName:   req.OverwriteName,
		OverwriteStatus: req.OverwriteStatus,
	})
	if err != nil {
		common.ApiError(c, err)
		return
	}

	model.InitChannelCache()
	service.ResetProxyClientCache()

	updated.Key = ""
	clearChannelInfo(updated)
	common.ApiSuccess(c, updated)
}
