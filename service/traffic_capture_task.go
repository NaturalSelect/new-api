package service

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/trafficcapture"
	"github.com/QuantumNous/new-api/setting/traffic_capture_setting"

	"github.com/bytedance/gopkg/util/gopool"
	"github.com/gin-gonic/gin"
)

const (
	trafficCaptureQueueSize     = 512
	trafficCaptureWriteBatch    = 50
	trafficCaptureDeleteBatch   = 500
	trafficCaptureCleanupPeriod = 1 * time.Minute
)

var (
	trafficCaptureQueue = make(chan trafficcapture.Record, trafficCaptureQueueSize)
	trafficCaptureOnce  sync.Once

	trafficCaptureDropped      atomic.Int64
	trafficCaptureWriteFailed  atomic.Int64
	trafficCaptureLastCleanup  atomic.Int64
	trafficCaptureLastDeletion atomic.Int64
)

type TrafficCaptureView struct {
	CreatedAt  int64                 `json:"created_at"`
	StoredSize int64                 `json:"stored_size"`
	RawSize    int64                 `json:"raw_size"`
	Record     trafficcapture.Record `json:"record"`
}

type TrafficCaptureStatsView struct {
	Count              int64 `json:"count"`
	StoredBytes        int64 `json:"stored_bytes"`
	RawBytes           int64 `json:"raw_bytes"`
	OldestCreatedAt    int64 `json:"oldest_created_at"`
	RetentionSizeBytes int64 `json:"retention_size_bytes"`
	TtlSeconds         int64 `json:"ttl_seconds"`
	Dropped            int64 `json:"dropped"`
	WriteFailures      int64 `json:"write_failures"`
	QueueLen           int   `json:"queue_len"`
	LastCleanupAt      int64 `json:"last_cleanup_at"`
	LastCleanupDeleted int64 `json:"last_cleanup_deleted"`
}

// NewTrafficCaptureRecordMeta describes the request of c as the identity of its traffic capture record.
func NewTrafficCaptureRecordMeta(c *gin.Context, failed bool) trafficcapture.RecordMeta {
	return trafficcapture.RecordMeta{
		RequestId: c.GetString(common.RequestIdKey),
		NodeName:  common.NodeName,
		UserId:    c.GetInt("id"),
		TokenId:   c.GetInt("token_id"),
		ModelName: c.GetString("original_model"),
		Group:     common.GetContextKeyString(c, constant.ContextKeyUsingGroup),
		ClientIp:  c.ClientIP(),
		Failed:    failed,
	}
}

var toolCaptureURL = regexp.MustCompile(`(?i)https?://[^\s<>"']+`)

func MaskDeepSeekToolCapture(record *trafficcapture.Record, limit int64) {
	masker, initErr := NewTokenMasker(record.TokenId)
	maskField := func(name, text string) (string, bool, error) {
		original := text
		// NOTE: An upstream error can embed the requested URL in a longer message.
		if strings.Contains(text, "://") {
			text = toolCaptureURL.ReplaceAllStringFunc(text, trafficcapture.MaskRawURL)
		}
		masked, changed, err := masker.MaskField(name, text)
		return masked, changed || original != text, err
	}
	maskBody := func(body *trafficcapture.CapturedBody) {
		raw := body.Data
		body.Data = ""
		// NOTE: Incomplete JSON may cut through a sensitive value, so keep only its metadata.
		if initErr != nil || body.Truncated || body.Encoding != trafficcapture.EncodingText || len(raw) > maxMaskingBodyBytes {
			return
		}
		masked, _, maskErr := transformJSONStrings([]byte(raw), maskField)
		if maskErr != nil {
			return
		}
		if int64(len(masked)) > limit {
			body.Truncated = true
			return
		}
		body.Data = string(masked)
	}
	maskBody(&record.Client.RequestBody)
	maskBody(&record.Client.ResponseBody)
	for i := range record.Upstream {
		attempt := &record.Upstream[i]
		attempt.Error = ""
		maskBody(&attempt.RequestBody)
		maskBody(&attempt.ResponseBody)
	}
}

// EnqueueTrafficCapture never blocks the request path: when the writer falls behind and
// the queue is full, the record is dropped and counted instead.
func EnqueueTrafficCapture(rec trafficcapture.Record) bool {
	select {
	case trafficCaptureQueue <- rec:
		return true
	default:
		trafficCaptureDropped.Add(1)
		return false
	}
}

// StartTrafficCaptureTask starts the DB writer on every node, so each node persists the
// requests it captured. Expiry runs on the master node only, like the other singleton
// background tasks, and re-reads the retention settings on every tick so changes made in
// the admin UI apply without a restart.
func StartTrafficCaptureTask() {
	trafficCaptureOnce.Do(func() {
		ctx := context.Background()
		gopool.Go(runTrafficCaptureWriter)
		if !common.IsMasterNode {
			return
		}
		gopool.Go(func() {
			logger.LogInfo(ctx, fmt.Sprintf("traffic capture cleanup task started: tick=%s", trafficCaptureCleanupPeriod))
			ticker := time.NewTicker(trafficCaptureCleanupPeriod)
			defer ticker.Stop()
			for range ticker.C {
				cleanupTrafficCaptures(ctx)
			}
		})
	})
}

func runTrafficCaptureWriter() {
	for first := range trafficCaptureQueue {
		batch := append(make([]trafficcapture.Record, 0, trafficCaptureWriteBatch), first)
	drain:
		for len(batch) < trafficCaptureWriteBatch {
			select {
			case next := <-trafficCaptureQueue:
				batch = append(batch, next)
			default:
				break drain
			}
		}
		writeTrafficCaptureBatch(batch)
	}
}

func writeTrafficCaptureBatch(records []trafficcapture.Record) {
	rows := make([]*model.TrafficCapture, 0, len(records))
	for _, rec := range records {
		payload, rawSize, err := trafficcapture.Encode(rec)
		if err != nil {
			trafficCaptureWriteFailed.Add(1)
			common.SysError("failed to encode traffic capture: " + err.Error())
			continue
		}
		rows = append(rows, &model.TrafficCapture{
			CreatedAt:  time.Now().Unix(),
			RequestId:  rec.RequestId,
			SessionId:  rec.SessionId,
			UserId:     rec.UserId,
			ModelName:  rec.ModelName,
			StatusCode: rec.StatusCode(),
			Failed:     rec.Failed,
			NodeName:   rec.NodeName,
			RawSize:    rawSize,
			StoredSize: int64(len(payload)),
			Payload:    payload,
		})
	}
	if err := model.InsertTrafficCaptures(rows); err != nil {
		trafficCaptureWriteFailed.Add(int64(len(rows)))
		common.SysError("failed to write traffic captures: " + err.Error())
	}
}

func cleanupTrafficCaptures(ctx context.Context) {
	expired, err := model.DeleteTrafficCapturesBefore(
		time.Now().Add(-traffic_capture_setting.GetTTL()).Unix(), trafficCaptureDeleteBatch)
	if err != nil {
		logger.LogWarn(ctx, fmt.Sprintf("traffic capture expiry failed: %v", err))
	}
	overflow, err := model.DeleteOldestTrafficCapturesUntil(
		traffic_capture_setting.GetRetentionSizeBytes(), trafficCaptureDeleteBatch)
	if err != nil {
		logger.LogWarn(ctx, fmt.Sprintf("traffic capture size trim failed: %v", err))
	}
	trafficCaptureLastCleanup.Store(time.Now().Unix())
	trafficCaptureLastDeletion.Store(expired + overflow)
}

func GetTrafficCaptureRecord(requestId string) (*TrafficCaptureView, error) {
	row, err := model.GetTrafficCaptureByRequestId(requestId)
	if err != nil {
		return nil, err
	}
	rec, err := trafficcapture.Decode(row.Payload)
	if err != nil {
		return nil, fmt.Errorf("decode traffic capture: %w", err)
	}
	return &TrafficCaptureView{
		CreatedAt:  row.CreatedAt,
		StoredSize: row.StoredSize,
		RawSize:    row.RawSize,
		Record:     rec,
	}, nil
}

// ListTrafficCaptureSession lists the stored records of one client WebSocket session, oldest first.
func ListTrafficCaptureSession(sessionId string) ([]*model.TrafficCapture, error) {
	return model.GetTrafficCapturesBySessionId(sessionId)
}

func GetTrafficCaptureStats() (*TrafficCaptureStatsView, error) {
	stats, err := model.GetTrafficCaptureStats()
	if err != nil {
		return nil, err
	}
	return &TrafficCaptureStatsView{
		Count:              stats.Count,
		StoredBytes:        stats.StoredBytes,
		RawBytes:           stats.RawBytes,
		OldestCreatedAt:    stats.OldestCreatedAt,
		RetentionSizeBytes: traffic_capture_setting.GetRetentionSizeBytes(),
		TtlSeconds:         int64(traffic_capture_setting.GetTTL().Seconds()),
		Dropped:            trafficCaptureDropped.Load(),
		WriteFailures:      trafficCaptureWriteFailed.Load(),
		QueueLen:           len(trafficCaptureQueue),
		LastCleanupAt:      trafficCaptureLastCleanup.Load(),
		LastCleanupDeleted: trafficCaptureLastDeletion.Load(),
	}, nil
}

func PurgeTrafficCaptures() (int64, error) {
	return model.DeleteAllTrafficCaptures()
}
