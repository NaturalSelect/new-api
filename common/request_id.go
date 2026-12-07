package common

import (
	"crypto/sha256"
	"encoding/hex"
	"runtime/debug"
)

var requestIdBuildTag = func() string {
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Path != "" {
		h := sha256.Sum256([]byte(bi.Main.Path))
		return hex.EncodeToString(h[:4])
	}
	return GetRandomString(8)
}()

func NewRequestId() string {
	return GetTimeString() + requestIdBuildTag + GetRandomString(8)
}
