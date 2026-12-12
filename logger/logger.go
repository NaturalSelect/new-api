package logger

import (
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/bytedance/gopkg/util/gopool"
	"github.com/gin-gonic/gin"
)

const maxLogCount = 1000000
const logFileLayout = "oneapi-20060102150405.log"

var logCount atomic.Int64
var setupLogLock sync.Mutex
var activeLog activeLogWriter

// NOTE: Gin captures its writer when middleware is registered, before later rotations.
type activeLogWriter struct {
	mu   sync.RWMutex
	file *os.File
}

func (w *activeLogWriter) Write(p []byte) (int, error) {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.file.Write(p)
}

func SetupLogger() {
	if *common.LogDir == "" {
		return
	}
	setupLogLock.Lock()
	defer setupLogLock.Unlock()

	logPath := filepath.Join(*common.LogDir, time.Now().Format(logFileLayout))
	fd, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		log.Fatal("failed to open log file: ", err)
	}
	activeLog.mu.Lock()
	oldFile := activeLog.file
	activeLog.file = fd
	activeLog.mu.Unlock()
	if oldFile == nil {
		common.LogWriterMu.Lock()
		gin.DefaultWriter = io.MultiWriter(os.Stdout, &activeLog)
		gin.DefaultErrorWriter = io.MultiWriter(os.Stderr, &activeLog)
		common.LogWriterMu.Unlock()
	} else {
		_ = oldFile.Close()
	}
	logCount.Store(0)
	applyLogRetentionLocked()
}

func LogInfo(ctx context.Context, msg string) {
	logHelper(ctx, common.LogInfo, msg)
}

func LogWarn(ctx context.Context, msg string) {
	logHelper(ctx, common.LogWarn, msg)
}

func LogError(ctx context.Context, msg string) {
	logHelper(ctx, common.LogError, msg)
}

func LogDebug(ctx context.Context, msg string, args ...any) {
	logHelper(ctx, common.LogDebug, msg, args...)
}

func logHelper(ctx context.Context, level common.LogLevel, msg string, args ...any) {
	if !common.ShouldLog(level) {
		return
	}
	if len(args) > 0 {
		msg = fmt.Sprintf(msg, args...)
	}
	var id any = "SYSTEM"
	if ctx != nil {
		if requestID := ctx.Value(common.RequestIdKey); requestID != nil {
			id = requestID
		}
	}
	now := time.Now()
	common.LogWriterMu.RLock()
	writer := gin.DefaultErrorWriter
	if level == common.LogInfo {
		writer = gin.DefaultWriter
	}
	_, _ = fmt.Fprintf(writer, "[%s] %v | %s | %s \n", level, now.Format("2006/01/02 - 15:04:05"), id, msg)
	common.LogWriterMu.RUnlock()
	if *common.LogDir != "" && logCount.Add(1) == maxLogCount+1 {
		gopool.Go(SetupLogger)
	}
}

func LogQuota(quota int) string {
	// 新逻辑：根据额度展示类型输出
	q := float64(quota)
	switch operation_setting.GetQuotaDisplayType() {
	case operation_setting.QuotaDisplayTypeCNY:
		usd := q / common.QuotaPerUnit
		cny := usd * operation_setting.USDExchangeRate
		return fmt.Sprintf("¥%.6f 额度", cny)
	case operation_setting.QuotaDisplayTypeCustom:
		usd := q / common.QuotaPerUnit
		rate := operation_setting.GetGeneralSetting().CustomCurrencyExchangeRate
		symbol := operation_setting.GetGeneralSetting().CustomCurrencySymbol
		if symbol == "" {
			symbol = "¤"
		}
		if rate <= 0 {
			rate = 1
		}
		v := usd * rate
		return fmt.Sprintf("%s%.6f 额度", symbol, v)
	case operation_setting.QuotaDisplayTypeTokens:
		return fmt.Sprintf("%d 点额度", quota)
	default: // USD
		return fmt.Sprintf("＄%.6f 额度", q/common.QuotaPerUnit)
	}
}

func FormatQuota(quota int) string {
	q := float64(quota)
	switch operation_setting.GetQuotaDisplayType() {
	case operation_setting.QuotaDisplayTypeCNY:
		usd := q / common.QuotaPerUnit
		cny := usd * operation_setting.USDExchangeRate
		return fmt.Sprintf("¥%.6f", cny)
	case operation_setting.QuotaDisplayTypeCustom:
		usd := q / common.QuotaPerUnit
		rate := operation_setting.GetGeneralSetting().CustomCurrencyExchangeRate
		symbol := operation_setting.GetGeneralSetting().CustomCurrencySymbol
		if symbol == "" {
			symbol = "¤"
		}
		if rate <= 0 {
			rate = 1
		}
		v := usd * rate
		return fmt.Sprintf("%s%.6f", symbol, v)
	case operation_setting.QuotaDisplayTypeTokens:
		return fmt.Sprintf("%d", quota)
	default:
		return fmt.Sprintf("＄%.6f", q/common.QuotaPerUnit)
	}
}

// LogJson 仅供测试使用 only for test
func LogJson(ctx context.Context, msg string, obj any) {
	if !common.ShouldLog(common.LogDebug) {
		return
	}
	jsonStr, err := common.Marshal(obj)
	if err != nil {
		LogError(ctx, fmt.Sprintf("json marshal failed: %s", err.Error()))
		return
	}
	LogDebug(ctx, "%s | %s", msg, jsonStr)
}
