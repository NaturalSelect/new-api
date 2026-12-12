package common

import (
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
)

type LogLevel int32

const (
	logAuto LogLevel = iota
	LogDebug
	LogInfo
	LogWarn
	LogError
)

func (level LogLevel) String() string {
	return [...]string{"AUTO", "DEBUG", "INFO", "WARN", "ERR"}[level]
}

func ParseLogLevel(value string) (LogLevel, bool) {
	switch value {
	case "auto":
		return logAuto, true
	case "debug":
		return LogDebug, true
	case "info":
		return LogInfo, true
	case "warn":
		return LogWarn, true
	case "error":
		return LogError, true
	default:
		return logAuto, false
	}
}

var minLogLevel atomic.Int32
var logMaxFiles atomic.Int64

func SetLogConfig(level string, maxFiles int) {
	minimum, _ := ParseLogLevel(level)
	minLogLevel.Store(int32(minimum))
	logMaxFiles.Store(int64(maxFiles))
}

func LogMaxFiles() int {
	return int(logMaxFiles.Load())
}

func ShouldLog(level LogLevel) bool {
	minimum := LogLevel(minLogLevel.Load())
	if minimum == logAuto {
		return level >= LogInfo || DebugEnabled
	}
	return level >= minimum
}

// NOTE: Gin writers can be replaced during startup and in tests.
var LogWriterMu sync.RWMutex

func SysLog(s string) {
	if !ShouldLog(LogInfo) {
		return
	}
	t := time.Now()
	LogWriterMu.RLock()
	_, _ = fmt.Fprintf(gin.DefaultWriter, "[SYS] %v | %s \n", t.Format("2006/01/02 - 15:04:05"), s)
	LogWriterMu.RUnlock()
}

func SysError(s string) {
	t := time.Now()
	LogWriterMu.RLock()
	_, _ = fmt.Fprintf(gin.DefaultErrorWriter, "[SYS] %v | %s \n", t.Format("2006/01/02 - 15:04:05"), s)
	LogWriterMu.RUnlock()
}

func FatalLog(v ...any) {
	t := time.Now()
	LogWriterMu.RLock()
	_, _ = fmt.Fprintf(gin.DefaultErrorWriter, "[FATAL] %v | %v \n", t.Format("2006/01/02 - 15:04:05"), v)
	LogWriterMu.RUnlock()
	os.Exit(1)
}

func LogStartupSuccess(startTime time.Time, port string) {
	if !ShouldLog(LogInfo) {
		return
	}
	duration := time.Since(startTime)
	durationMs := duration.Milliseconds()

	// Get network IPs
	networkIps := GetNetworkIps()

	LogWriterMu.RLock()
	defer LogWriterMu.RUnlock()

	fmt.Fprintf(gin.DefaultWriter, "\n")
	fmt.Fprintf(gin.DefaultWriter, "  \033[32m%s %s\033[0m  ready in %d ms\n", SystemName, Version, durationMs)
	fmt.Fprintf(gin.DefaultWriter, "\n")

	if !IsRunningInContainer() {
		fmt.Fprintf(gin.DefaultWriter, "  ➜  \033[1mLocal:\033[0m   http://localhost:%s/\n", port)
	}

	for _, ip := range networkIps {
		fmt.Fprintf(gin.DefaultWriter, "  ➜  \033[1mNetwork:\033[0m http://%s:%s/\n", ip, port)
	}

	fmt.Fprintf(gin.DefaultWriter, "\n")
}
