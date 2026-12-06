package operation_setting

import (
	"time"

	"github.com/QuantumNous/new-api/setting/config"
)

const DefaultPlaygroundMaxSessionsPerUser = 500

type PlaygroundSetting struct {
	MaxSessionsPerUser int `json:"max_sessions_per_user"`
	SessionTTLDays     int `json:"session_ttl_days"`
}

var playgroundSetting = PlaygroundSetting{
	MaxSessionsPerUser: DefaultPlaygroundMaxSessionsPerUser,
	SessionTTLDays:     0,
}

func init() {
	config.GlobalConfig.Register("playground_setting", &playgroundSetting)
}

func GetPlaygroundSetting() *PlaygroundSetting {
	return &playgroundSetting
}

func GetPlaygroundMaxSessionsPerUser() int {
	if playgroundSetting.MaxSessionsPerUser <= 0 {
		return 0
	}
	return playgroundSetting.MaxSessionsPerUser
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
