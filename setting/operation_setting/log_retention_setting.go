package operation_setting

import (
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
)

type LogRetentionSetting struct {
	ConsumeDays int `json:"consume_days"`
	WarningDays int `json:"warning_days"`
	PoeDays     int `json:"poe_days"`
}

var logRetentionSetting LogRetentionSetting

func init() {
	config.GlobalConfig.Register("log_retention_setting", &logRetentionSetting)
}

func GetLogRetentionSetting() LogRetentionSetting {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	return logRetentionSetting
}
