package controller

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const (
	maxPlaygroundFolderBodyBytes = 1 << 20
	maxPlaygroundSessionIDLen    = 64
	maxPlaygroundTitleRunes      = 255
	maxPlaygroundModelRunes      = 255
	maxPlaygroundFolderNameRunes = 100
)

type playgroundSessionUpsertRequest struct {
	Title     string          `json:"title"`
	FolderId  string          `json:"folder_id"`
	Pinned    bool            `json:"pinned"`
	CreatedAt int64           `json:"created_at"`
	UpdatedAt int64           `json:"updated_at"`
	Config    json.RawMessage `json:"config"`
	Messages  json.RawMessage `json:"messages"`
}

type playgroundFolderUpsertRequest struct {
	Name      string `json:"name"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
}

type playgroundSessionListResponse struct {
	Sessions       []model.PlaygroundSessionSummary `json:"sessions"`
	Deleted        []model.PlaygroundDeletedSession `json:"deleted"`
	Folders        []model.PlaygroundFolderSummary  `json:"folders"`
	DeletedFolders []model.PlaygroundDeletedFolder  `json:"deleted_folders"`
	ServerTime     int64                            `json:"server_time"`
}

type playgroundSessionDetailResponse struct {
	Id        string          `json:"id"`
	Title     string          `json:"title"`
	FolderId  string          `json:"folder_id"`
	Pinned    bool            `json:"pinned"`
	CreatedAt int64           `json:"created_at"`
	UpdatedAt int64           `json:"updated_at"`
	Config    json.RawMessage `json:"config"`
	Messages  json.RawMessage `json:"messages"`
}

type playgroundSessionUpsertResponse struct {
	Id        string `json:"id"`
	UpdatedAt int64  `json:"updated_at"`
	Applied   bool   `json:"applied"`
	Deleted   bool   `json:"deleted,omitempty"`
}

func normalizePlaygroundSessionID(raw string) (string, bool) {
	id := strings.TrimSpace(raw)
	if id == "" || len(id) > maxPlaygroundSessionIDLen {
		return "", false
	}
	return id, true
}

func truncateRunes(s string, maxRunes int) string {
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	return string(runes[:maxRunes])
}

func ListPlaygroundSessions(c *gin.Context) {
	userId := c.GetInt("id")
	if userId <= 0 {
		common.ApiErrorMsg(c, "unauthorized")
		return
	}

	summaries, deleted, err := model.ListPlaygroundSessionSummaries(userId)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	folders, deletedFolders, err := model.ListPlaygroundFolders(userId)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	common.ApiSuccess(c, playgroundSessionListResponse{
		Sessions:       summaries,
		Deleted:        deleted,
		Folders:        folders,
		DeletedFolders: deletedFolders,
		ServerTime:     time.Now().UnixMilli(),
	})
}

func GetPlaygroundSession(c *gin.Context) {
	userId := c.GetInt("id")
	if userId <= 0 {
		common.ApiErrorMsg(c, "unauthorized")
		return
	}

	sessionId, ok := normalizePlaygroundSessionID(c.Param("id"))
	if !ok {
		common.ApiErrorMsg(c, "invalid playground session id")
		return
	}

	session, err := model.GetPlaygroundSessionByID(userId, sessionId)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{
				"success": false,
				"message": "playground session not found",
			})
			return
		}
		common.ApiError(c, err)
		return
	}

	configRaw := json.RawMessage("{}")
	if trimmed := strings.TrimSpace(session.ConfigJson); trimmed != "" {
		configRaw = json.RawMessage(trimmed)
	}
	messagesRaw := json.RawMessage("[]")
	if trimmed := strings.TrimSpace(session.MessagesJson); trimmed != "" {
		messagesRaw = json.RawMessage(trimmed)
	}

	common.ApiSuccess(c, playgroundSessionDetailResponse{
		Id:        session.SessionId,
		Title:     session.Title,
		FolderId:  session.FolderId,
		Pinned:    session.Pinned,
		CreatedAt: session.ClientCreatedAt,
		UpdatedAt: session.ClientUpdatedAt,
		Config:    configRaw,
		Messages:  messagesRaw,
	})
}

func UpsertPlaygroundSession(c *gin.Context) {
	userId := c.GetInt("id")
	if userId <= 0 {
		common.ApiErrorMsg(c, "unauthorized")
		return
	}

	sessionId, ok := normalizePlaygroundSessionID(c.Param("id"))
	if !ok {
		common.ApiErrorMsg(c, "invalid playground session id")
		return
	}

	maxSessionSizeMB := operation_setting.GetPlaygroundMaxSessionSizeMB()
	limitedReader := http.MaxBytesReader(c.Writer, c.Request.Body, int64(maxSessionSizeMB)<<20)
	body, err := io.ReadAll(limitedReader)
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			c.JSON(http.StatusRequestEntityTooLarge, gin.H{
				"success": false,
				"message": fmt.Sprintf("playground conversation exceeds maximum sync size (%dMB)", maxSessionSizeMB),
			})
			return
		}
		common.ApiErrorMsg(c, "failed to read request body")
		return
	}

	var req playgroundSessionUpsertRequest
	if err := common.Unmarshal(body, &req); err != nil {
		common.ApiErrorMsg(c, "invalid JSON payload")
		return
	}

	configBytes := bytes.TrimSpace(req.Config)
	if len(configBytes) == 0 || bytes.Equal(configBytes, []byte("null")) {
		configBytes = []byte("{}")
	}
	var configSummary struct {
		Model string `json:"model"`
	}
	if err := common.Unmarshal(configBytes, &configSummary); err != nil {
		common.ApiErrorMsg(c, "invalid playground session config")
		return
	}

	messagesBytes := bytes.TrimSpace(req.Messages)
	if len(messagesBytes) == 0 || bytes.Equal(messagesBytes, []byte("null")) {
		messagesBytes = []byte("[]")
	}
	var rawMessages []json.RawMessage
	if err := common.Unmarshal(messagesBytes, &rawMessages); err != nil {
		common.ApiErrorMsg(c, "invalid playground session messages")
		return
	}

	folderId := strings.TrimSpace(req.FolderId)
	if len(folderId) > maxPlaygroundSessionIDLen {
		common.ApiErrorMsg(c, "invalid playground folder id")
		return
	}

	session := &model.PlaygroundSession{
		UserId:          userId,
		SessionId:       sessionId,
		Title:           truncateRunes(strings.TrimSpace(req.Title), maxPlaygroundTitleRunes),
		FolderId:        folderId,
		Pinned:          req.Pinned,
		Model:           truncateRunes(strings.TrimSpace(configSummary.Model), maxPlaygroundModelRunes),
		MessageCount:    len(rawMessages),
		ConfigJson:      string(configBytes),
		MessagesJson:    string(messagesBytes),
		ClientCreatedAt: req.CreatedAt,
		ClientUpdatedAt: req.UpdatedAt,
	}

	applied, currentUpdatedAt, err := model.UpsertPlaygroundSession(session)
	if err != nil {
		if errors.Is(err, model.ErrPlaygroundSessionDeleted) {
			common.ApiSuccess(c, playgroundSessionUpsertResponse{
				Id:        sessionId,
				UpdatedAt: currentUpdatedAt,
				Applied:   false,
				Deleted:   true,
			})
			return
		}
		common.ApiError(c, err)
		return
	}

	common.ApiSuccess(c, playgroundSessionUpsertResponse{
		Id:        sessionId,
		UpdatedAt: currentUpdatedAt,
		Applied:   applied,
	})
}

func DeletePlaygroundSession(c *gin.Context) {
	userId := c.GetInt("id")
	if userId <= 0 {
		common.ApiErrorMsg(c, "unauthorized")
		return
	}

	sessionId, ok := normalizePlaygroundSessionID(c.Param("id"))
	if !ok {
		common.ApiErrorMsg(c, "invalid playground session id")
		return
	}

	if err := model.DeletePlaygroundSession(userId, sessionId); err != nil {
		common.ApiError(c, err)
		return
	}

	common.ApiSuccess(c, gin.H{
		"id":         sessionId,
		"deleted_at": time.Now().UnixMilli(),
	})
}

func UpsertPlaygroundFolder(c *gin.Context) {
	userId := c.GetInt("id")
	if userId <= 0 {
		common.ApiErrorMsg(c, "unauthorized")
		return
	}

	folderId, ok := normalizePlaygroundSessionID(c.Param("id"))
	if !ok {
		common.ApiErrorMsg(c, "invalid playground folder id")
		return
	}

	limitedReader := http.MaxBytesReader(c.Writer, c.Request.Body, maxPlaygroundFolderBodyBytes)
	body, err := io.ReadAll(limitedReader)
	if err != nil {
		common.ApiErrorMsg(c, "failed to read request body")
		return
	}

	var req playgroundFolderUpsertRequest
	if err := common.Unmarshal(body, &req); err != nil {
		common.ApiErrorMsg(c, "invalid JSON payload")
		return
	}

	name := truncateRunes(strings.TrimSpace(req.Name), maxPlaygroundFolderNameRunes)
	if name == "" {
		common.ApiErrorMsg(c, "folder name is required")
		return
	}

	folder := &model.PlaygroundFolder{
		UserId:          userId,
		FolderId:        folderId,
		Name:            name,
		ClientCreatedAt: req.CreatedAt,
		ClientUpdatedAt: req.UpdatedAt,
	}

	applied, currentUpdatedAt, err := model.UpsertPlaygroundFolder(folder)
	if err != nil {
		if errors.Is(err, model.ErrPlaygroundFolderDeleted) {
			common.ApiSuccess(c, playgroundSessionUpsertResponse{
				Id:        folderId,
				UpdatedAt: currentUpdatedAt,
				Applied:   false,
				Deleted:   true,
			})
			return
		}
		common.ApiError(c, err)
		return
	}

	common.ApiSuccess(c, playgroundSessionUpsertResponse{
		Id:        folderId,
		UpdatedAt: currentUpdatedAt,
		Applied:   applied,
	})
}

func DeletePlaygroundFolder(c *gin.Context) {
	userId := c.GetInt("id")
	if userId <= 0 {
		common.ApiErrorMsg(c, "unauthorized")
		return
	}

	folderId, ok := normalizePlaygroundSessionID(c.Param("id"))
	if !ok {
		common.ApiErrorMsg(c, "invalid playground folder id")
		return
	}

	if err := model.DeletePlaygroundFolder(userId, folderId); err != nil {
		common.ApiError(c, err)
		return
	}

	common.ApiSuccess(c, gin.H{
		"id":         folderId,
		"deleted_at": time.Now().UnixMilli(),
	})
}
