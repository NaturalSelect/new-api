package common

import (
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
)

func (meta *ChannelMeta) usesClaudeSpeed() bool {
	return meta != nil && (meta.ChannelType == constant.ChannelTypeAnthropic || meta.ChannelType == constant.ChannelTypePoeAnthropic)
}

func (info *RelayInfo) requestedClaudeSpeed() string {
	if req, ok := info.Request.(*dto.ClaudeRequest); ok {
		return common.JsonRawMessageToString(req.Speed)
	}
	return ""
}

func (info *RelayInfo) RecordClaudeSpeed(speed string) {
	if speed == "" || !info.usesClaudeSpeed() {
		return
	}
	// NOTE: Anthropic's usage.speed can downgrade a fast request independently of service_tier.
	speed = strings.ToLower(strings.TrimSpace(speed))
	switch speed {
	case "fast", "standard":
		info.UpstreamSpeed = speed
	default:
		info.UpstreamSpeed = ""
	}
}
