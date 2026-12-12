package logger

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestLogLevels(t *testing.T) {
	var output bytes.Buffer
	out, errOut, debug := gin.DefaultWriter, gin.DefaultErrorWriter, common.DebugEnabled
	gin.DefaultWriter, gin.DefaultErrorWriter = &output, &output
	t.Cleanup(func() {
		gin.DefaultWriter, gin.DefaultErrorWriter, common.DebugEnabled = out, errOut, debug
		common.SetLogConfig("auto", 0)
		logCount.Store(0)
	})
	for _, tc := range []struct {
		level   string
		debug   bool
		minimum common.LogLevel
	}{
		{"auto", false, common.LogInfo}, {"auto", true, common.LogDebug},
		{"debug", false, common.LogDebug}, {"info", true, common.LogInfo},
		{"warn", false, common.LogWarn}, {"error", true, common.LogError},
	} {
		common.DebugEnabled = tc.debug
		common.SetLogConfig(tc.level, 0)
		output.Reset()
		logCount.Store(0)
		LogJson(nil, "payload", 42)
		LogInfo(nil, "info")
		LogWarn(nil, "warn")
		LogError(nil, "error")
		common.SysLog("system info")
		common.SysError("system error")
		text := output.String()
		for level, prefix := range map[common.LogLevel]string{
			common.LogDebug: "[DEBUG]", common.LogInfo: "[INFO]", common.LogWarn: "[WARN]", common.LogError: "[ERR]",
		} {
			require.Equal(t, level >= tc.minimum, strings.Contains(text, prefix), "%s: %s", tc.level, text)
		}
		require.Equal(t, tc.minimum <= common.LogInfo, strings.Contains(text, "system info"))
		require.Contains(t, text, "system error")
		require.Equal(t, int64(common.LogError-tc.minimum+1), logCount.Load())
	}
}

func setupLogDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	out, errOut, oldDir := gin.DefaultWriter, gin.DefaultErrorWriter, *common.LogDir
	*common.LogDir = dir
	SetupLogger()
	t.Cleanup(func() {
		gin.DefaultWriter, gin.DefaultErrorWriter, *common.LogDir = out, errOut, oldDir
		common.SetLogConfig("auto", 0)
		require.NoError(t, activeLog.file.Close())
		activeLog.file = nil
	})
	return dir
}

func TestLogRetentionIncludesActiveFile(t *testing.T) {
	dir := setupLogDir(t)
	active := activeLog.file.Name()
	old := filepath.Join(dir, "oneapi-20010101000000.log")
	newest := filepath.Join(dir, "oneapi-29990101000000.log")
	unrelated := filepath.Join(dir, "oneapi-backup.log")
	archive := filepath.Join(dir, "oneapi-20010101000000.1.log")
	link := filepath.Join(dir, "oneapi-20020101000000.log")
	for _, name := range []string{old, newest, unrelated, archive} {
		require.NoError(t, os.WriteFile(name, []byte("log"), 0600))
	}
	require.NoError(t, os.Symlink(unrelated, link))
	ApplyLogRetention()
	require.FileExists(t, old)
	common.SetLogConfig("auto", 2)
	ApplyLogRetention()
	require.NoFileExists(t, old)
	require.FileExists(t, newest)
	require.FileExists(t, active)
	common.SetLogConfig("auto", 1)
	SetupLogger()
	require.NoFileExists(t, newest)
	require.FileExists(t, activeLog.file.Name())
	require.FileExists(t, link)
	require.FileExists(t, unrelated)
	require.FileExists(t, archive)
	files, err := ListLogFiles()
	require.NoError(t, err)
	require.Len(t, files, 1)
}

func TestManualLogCleanup(t *testing.T) {
	dir := setupLogDir(t)
	old := filepath.Join(dir, "oneapi-20010101000000.log")
	recent := filepath.Join(dir, "oneapi-20020101000000.log")
	for _, name := range []string{old, recent} {
		require.NoError(t, os.WriteFile(name, []byte("log"), 0600))
	}
	past := time.Now().AddDate(0, 0, -5)
	for _, name := range []string{old, activeLog.file.Name()} {
		require.NoError(t, os.Chtimes(name, past, past))
	}
	result, err := CleanupLogFiles("by_days", 2)
	require.NoError(t, err)
	require.Equal(t, CleanupResult{DeletedCount: 1, FreedBytes: 3}, result)
	require.NoFileExists(t, old)
	require.FileExists(t, recent)
	result, err = CleanupLogFiles("by_count", 1)
	require.NoError(t, err)
	require.Equal(t, 1, result.DeletedCount)
	require.NoFileExists(t, recent)
	require.FileExists(t, activeLog.file.Name())
}

func TestLogRetentionFailureLogged(t *testing.T) {
	dir := setupLogDir(t)
	var output bytes.Buffer
	gin.DefaultErrorWriter = &output
	*common.LogDir = filepath.Join(dir, "missing")
	common.SetLogConfig("error", 1)
	ApplyLogRetention()
	require.Contains(t, output.String(), "failed to list log files")
	require.FileExists(t, activeLog.file.Name())
}

func TestLogWriterSurvivesRotation(t *testing.T) {
	setupLogDir(t)
	writer := gin.DefaultWriter
	var wg sync.WaitGroup
	wg.Go(func() {
		for range 10 {
			SetupLogger()
		}
	})
	for range 10 {
		_, err := writer.Write([]byte("during rotation\n"))
		require.NoError(t, err)
	}
	wg.Wait()
	_, err := writer.Write([]byte("after rotation\n"))
	require.NoError(t, err)
	content, err := os.ReadFile(activeLog.file.Name())
	require.NoError(t, err)
	require.Contains(t, string(content), "after rotation")
}
