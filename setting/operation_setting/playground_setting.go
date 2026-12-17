package operation_setting

import (
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
)

const (
	DefaultPlaygroundMaxSessionsPerUser = 500
	DefaultPlaygroundMaxSessionSizeMB   = 32
	MinPlaygroundMaxSessionSizeMB       = 1
	MaxPlaygroundMaxSessionSizeMB       = 256
)

type PlaygroundSetting struct {
	DataMaskingEnabled bool     `json:"data_masking_enabled"`
	MaxSessionsPerUser int      `json:"max_sessions_per_user"`
	MaxSessionSizeMB   int      `json:"max_session_size_mb"`
	SessionTTLDays     int      `json:"session_ttl_days"`
	ImageModelKeywords []string `json:"image_model_keywords"`
}

var playgroundSetting = PlaygroundSetting{
	MaxSessionsPerUser: DefaultPlaygroundMaxSessionsPerUser,
	MaxSessionSizeMB:   DefaultPlaygroundMaxSessionSizeMB,
	SessionTTLDays:     0,
	ImageModelKeywords: append([]string(nil), common.DefaultImageGenerationModels...),
}

func init() {
	config.GlobalConfig.Register("playground_setting", &playgroundSetting)
	SyncPlaygroundImageModelKeywords()
}

func GetPlaygroundSetting() *PlaygroundSetting {
	return &playgroundSetting
}

func IsPlaygroundDataMaskingEnabled() bool {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	return playgroundSetting.DataMaskingEnabled
}

func GetPlaygroundImageModelKeywords() []string {
	if playgroundSetting.ImageModelKeywords == nil {
		return append([]string(nil), common.DefaultImageGenerationModels...)
	}
	return common.NormalizeImageModelKeywords(playgroundSetting.ImageModelKeywords)
}

func SyncPlaygroundImageModelKeywords() {
	common.SetImageGenerationModels(GetPlaygroundImageModelKeywords())
}

func GetPlaygroundMaxSessionsPerUser() int {
	if playgroundSetting.MaxSessionsPerUser <= 0 {
		return 0
	}
	return playgroundSetting.MaxSessionsPerUser
}

func GetPlaygroundMaxSessionSizeMB() int {
	if playgroundSetting.MaxSessionSizeMB <= 0 {
		return DefaultPlaygroundMaxSessionSizeMB
	}
	return playgroundSetting.MaxSessionSizeMB
}

func GetPlaygroundSessionTTLDays() int {
	if playgroundSetting.SessionTTLDays <= 0 {
		return 0
	}
	return playgroundSetting.SessionTTLDays
}

func GetPlaygroundSessionTTL() time.Duration {
	days := GetPlaygroundSessionTTLDays()
	if days <= 0 {
		return 0
	}
	return time.Duration(days) * 24 * time.Hour
}
