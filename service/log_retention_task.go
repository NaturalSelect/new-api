package service

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/bytedance/gopkg/util/gopool"
)

var logRetentionOnce sync.Once

func StartLogRetentionTask() {
	if !common.IsMasterNode {
		return
	}
	logRetentionOnce.Do(func() {
		gopool.Go(func() {
			ticker := time.NewTicker(24 * time.Hour)
			defer ticker.Stop()
			runLogRetentionOnce()
			for range ticker.C {
				runLogRetentionOnce()
			}
		})
	})
}

func runLogRetentionOnce() {
	ctx := context.Background()
	now := common.GetTimestamp()
	settings := operation_setting.GetLogRetentionSetting()
	cleanup := func(kind string, days int, remove func(context.Context, int64) (int64, error)) {
		if days <= 0 || int64(days) > now/86400 {
			return
		}
		deleted, err := remove(ctx, now-int64(days)*86400)
		if err != nil {
			logger.LogError(ctx, fmt.Sprintf("%s log cleanup failed after deleting %d rows: %v", kind, deleted, err))
		} else if deleted > 0 {
			logger.LogInfo(ctx, fmt.Sprintf("%s log cleanup deleted %d rows (retention=%dd)", kind, deleted, days))
		}
	}

	cleanup("consume", settings.ConsumeDays, func(ctx context.Context, cutoff int64) (int64, error) {
		today := model.BucketTimestampToDay(now)
		watermark := model.GetTokenStatsCacheWatermark()
		if watermark <= 0 || watermark != model.BucketTimestampToDay(watermark) {
			watermark = today
		}
		return model.DeleteExpiredConsumeLogs(ctx, cutoff, tokenStatsBackfillHistoryStart(today), watermark)
	})
	cleanup("warning", settings.WarningDays, model.DeleteExpiredWarningLogs)
	cleanup("poe", settings.PoeDays, model.DeleteExpiredPoeLogs)
}
