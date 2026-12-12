package logger

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/QuantumNous/new-api/common"
)

type LogFileInfo struct {
	Name    string    `json:"name"`
	Size    int64     `json:"size"`
	ModTime time.Time `json:"mod_time"`
}

type CleanupResult struct {
	DeletedCount int      `json:"deleted_count"`
	FreedBytes   int64    `json:"freed_bytes"`
	FailedFiles  []string `json:"failed_files"`
}

func ListLogFiles() ([]LogFileInfo, error) {
	entries, err := os.ReadDir(*common.LogDir)
	if err != nil {
		return nil, err
	}
	var files []LogFileInfo
	for _, entry := range entries {
		if len(entry.Name()) != len(logFileLayout) {
			continue
		}
		if _, err := time.Parse(logFileLayout, entry.Name()); err != nil {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		files = append(files, LogFileInfo{Name: entry.Name(), Size: info.Size(), ModTime: info.ModTime()})
	}
	// NOTE: os.ReadDir returns filenames in ascending order.
	slices.Reverse(files)
	return files, nil
}

func ApplyLogRetention() {
	setupLogLock.Lock()
	defer setupLogLock.Unlock()
	applyLogRetentionLocked()
}

func applyLogRetentionLocked() {
	limit := common.LogMaxFiles()
	if limit <= 0 || *common.LogDir == "" || activeLog.file == nil {
		return
	}
	result, err := cleanupLogFilesLocked("by_count", limit)
	if err != nil {
		common.SysError("failed to list log files: " + err.Error())
	} else if len(result.FailedFiles) > 0 {
		common.SysError(fmt.Sprintf("failed to remove log files: %v", result.FailedFiles))
	}
}

func CleanupLogFiles(mode string, value int) (CleanupResult, error) {
	setupLogLock.Lock()
	defer setupLogLock.Unlock()
	return cleanupLogFilesLocked(mode, value)
}

func cleanupLogFilesLocked(mode string, value int) (CleanupResult, error) {
	var result CleanupResult
	files, err := ListLogFiles()
	if err != nil {
		return result, err
	}
	keep := value
	if activeLog.file != nil {
		activePath := activeLog.file.Name()
		for i, f := range files {
			if filepath.Join(*common.LogDir, f.Name) == activePath {
				files = slices.Delete(files, i, i+1)
				keep--
				break
			}
		}
	}
	switch mode {
	case "by_count":
		files = files[min(keep, len(files)):]
	case "by_days":
		cutoff := time.Now().AddDate(0, 0, -value)
		files = slices.DeleteFunc(files, func(f LogFileInfo) bool { return !f.ModTime.Before(cutoff) })
	default:
		return result, fmt.Errorf("invalid log cleanup mode: %s", mode)
	}
	for _, f := range files {
		if err := os.Remove(filepath.Join(*common.LogDir, f.Name)); err != nil {
			result.FailedFiles = append(result.FailedFiles, f.Name)
			continue
		}
		result.DeletedCount++
		result.FreedBytes += f.Size
	}
	return result, nil
}
