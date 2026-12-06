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

const (
	playgroundSessionCleanupBatch  = 200
	playgroundSessionCleanupPeriod = 10 * time.Minute
)

var playgroundSessionCleanupOnce sync.Once

func StartPlaygroundSessionCleanupTask() {
	if !common.IsMasterNode {
		return
	}
	playgroundSessionCleanupOnce.Do(func() {
		ctx := context.Background()
		gopool.Go(func() {
			logger.LogInfo(ctx, fmt.Sprintf("playground session cleanup task started: tick=%s", playgroundSessionCleanupPeriod))
			_, _ = CleanupExpiredPlaygroundSessionsOnce(ctx)
			ticker := time.NewTicker(playgroundSessionCleanupPeriod)
			defer ticker.Stop()
			for range ticker.C {
				_, _ = CleanupExpiredPlaygroundSessionsOnce(ctx)
			}
		})
	})
}

func CleanupExpiredPlaygroundSessionsOnce(ctx context.Context) (int64, error) {
	ttl := operation_setting.GetPlaygroundSessionTTL()
	if ttl <= 0 {
		return 0, nil
	}
	cutoffMs := time.Now().Add(-ttl).UnixMilli()
	reclaimed, err := model.CleanupExpiredPlaygroundSessions(cutoffMs, playgroundSessionCleanupBatch)
	if err != nil {
		logger.LogWarn(ctx, fmt.Sprintf("playground session cleanup failed: %v", err))
		return reclaimed, err
	}
	if reclaimed > 0 {
		logger.LogInfo(ctx, fmt.Sprintf("playground session cleanup reclaimed %d expired unpinned sessions (ttl=%dd)", reclaimed, operation_setting.GetPlaygroundSessionTTLDays()))
	}
	return reclaimed, nil
}
