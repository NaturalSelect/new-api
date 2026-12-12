package model

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"

	"github.com/bytedance/gopkg/util/gopool"
	"gorm.io/gorm"
)

func applyExplicitLogTextFilter(tx *gorm.DB, column string, value string) (*gorm.DB, error) {
	if value == "" {
		return tx, nil
	}
	if strings.Contains(value, "%") {
		pattern, err := sanitizeLikePattern(value)
		if err != nil {
			return nil, err
		}
		return tx.Where(column+" LIKE ? ESCAPE '!'", pattern), nil
	}
	return tx.Where(column+" = ?", value), nil
}

type Log struct {
	Id                int    `json:"id" gorm:"index:idx_created_at_id,priority:1;index:idx_user_id_id,priority:2"`
	UserId            int    `json:"user_id" gorm:"index;index:idx_user_id_id,priority:1"`
	CreatedAt         int64  `json:"created_at" gorm:"bigint;index:idx_created_at_id,priority:2;index:idx_created_at_type"`
	Type              int    `json:"type" gorm:"index:idx_created_at_type"`
	Content           string `json:"content"`
	Username          string `json:"username" gorm:"index;index:index_username_model_name,priority:2;default:''"`
	TokenName         string `json:"token_name" gorm:"index;default:''"`
	ModelName         string `json:"model_name" gorm:"index;index:index_username_model_name,priority:1;default:''"`
	Quota             int    `json:"quota" gorm:"default:0"`
	PromptTokens      int    `json:"prompt_tokens" gorm:"default:0"`
	CompletionTokens  int    `json:"completion_tokens" gorm:"default:0"`
	UseTime           int    `json:"use_time" gorm:"default:0"`
	IsStream          bool   `json:"is_stream"`
	ChannelId         int    `json:"channel" gorm:"index"`
	ChannelName       string `json:"channel_name" gorm:"->"`
	TokenId           int    `json:"token_id" gorm:"default:0;index"`
	Group             string `json:"group" gorm:"index"`
	Ip                string `json:"ip" gorm:"index;default:''"`
	RequestId         string `json:"request_id,omitempty" gorm:"type:varchar(64);index:idx_logs_request_id;default:''"`
	UpstreamRequestId string `json:"upstream_request_id,omitempty" gorm:"type:varchar(128);index:idx_logs_upstream_request_id;default:''"`
	Other             string `json:"other"`
}

// don't use iota, avoid change log type value
const (
	LogTypeUnknown = 0
	LogTypeTopup   = 1
	LogTypeConsume = 2
	LogTypeManage  = 3
	LogTypeSystem  = 4
	LogTypeError   = 5
	LogTypeRefund  = 6
)

func formatUserLogs(logs []*Log, startIdx int) {
	for i := range logs {
		logs[i].ChannelName = ""
		var otherMap map[string]interface{}
		otherMap, _ = common.StrToMap(logs[i].Other)
		if otherMap != nil {
			// Remove admin-only debug fields.
			delete(otherMap, "admin_info")
			// delete(otherMap, "reject_reason")
			delete(otherMap, "stream_status")
		}
		logs[i].Other = common.MapToJsonStr(otherMap)
		logs[i].Id = startIdx + i + 1
	}
}

func GetLogByTokenId(tokenId int) (logs []*Log, err error) {
	err = LOG_DB.Model(&Log{}).Where("token_id = ?", tokenId).Order("id desc").Limit(common.MaxRecentItems).Find(&logs).Error
	formatUserLogs(logs, 0)
	return logs, err
}

func RecordLog(userId int, logType int, content string) {
	if logType == LogTypeConsume && !common.LogConsumeEnabled {
		return
	}
	username, _ := GetUsernameById(userId, false)
	log := &Log{
		UserId:    userId,
		Username:  username,
		CreatedAt: common.GetTimestamp(),
		Type:      logType,
		Content:   content,
	}
	err := LOG_DB.Create(log).Error
	if err != nil {
		common.SysLog("failed to record log: " + err.Error())
	}
}

// RecordLogWithAdminInfo 记录操作日志，并将管理员相关信息存入 Other.admin_info，
func RecordLogWithAdminInfo(userId int, logType int, content string, adminInfo map[string]interface{}) {
	if logType == LogTypeConsume && !common.LogConsumeEnabled {
		return
	}
	username, _ := GetUsernameById(userId, false)
	log := &Log{
		UserId:    userId,
		Username:  username,
		CreatedAt: common.GetTimestamp(),
		Type:      logType,
		Content:   content,
	}
	if len(adminInfo) > 0 {
		other := map[string]interface{}{
			"admin_info": adminInfo,
		}
		log.Other = common.MapToJsonStr(other)
	}
	if err := LOG_DB.Create(log).Error; err != nil {
		common.SysLog("failed to record log: " + err.Error())
	}
}

func RecordTopupLog(userId int, content string, callerIp string, paymentMethod string, callbackPaymentMethod string) {
	username, _ := GetUsernameById(userId, false)
	adminInfo := map[string]interface{}{
		"server_ip":               common.GetIp(),
		"node_name":               common.NodeName,
		"caller_ip":               callerIp,
		"payment_method":          paymentMethod,
		"callback_payment_method": callbackPaymentMethod,
		"version":                 common.Version,
	}
	other := map[string]interface{}{
		"admin_info": adminInfo,
	}
	log := &Log{
		UserId:    userId,
		Username:  username,
		CreatedAt: common.GetTimestamp(),
		Type:      LogTypeTopup,
		Content:   content,
		Ip:        callerIp,
		Other:     common.MapToJsonStr(other),
	}
	err := LOG_DB.Create(log).Error
	if err != nil {
		common.SysLog("failed to record topup log: " + err.Error())
	}
}

// withRequestCompression adds the algorithm the client compressed its request body with, so every log written for a request carries it.
func withRequestCompression(c *gin.Context, other map[string]interface{}) map[string]interface{} {
	encoding := common.GetContextKeyString(c, constant.ContextKeyRequestContentEncoding)
	if encoding == "" {
		return other
	}
	if other == nil {
		other = make(map[string]interface{})
	}
	other["request_compression"] = encoding
	return other
}

func RecordErrorLog(c *gin.Context, userId int, channelId int, modelName string, tokenName string, content string, tokenId int, useTimeSeconds int,
	isStream bool, group string, other map[string]interface{}) {
	logger.LogInfo(c, fmt.Sprintf("record error log: userId=%d, channelId=%d, modelName=%s, tokenName=%s, content=%s", userId, channelId, modelName, tokenName, common.LocalLogPreview(content)))
	username := c.GetString("username")
	requestId := c.GetString(common.RequestIdKey)
	upstreamRequestId := c.GetString(common.UpstreamRequestIdKey)
	otherStr := common.MapToJsonStr(withRequestCompression(c, other))
	// 判断是否需要记录 IP
	needRecordIp := false
	if settingMap, err := GetUserSetting(userId, false); err == nil {
		if settingMap.RecordIpLog {
			needRecordIp = true
		}
	}
	log := &Log{
		UserId:           userId,
		Username:         username,
		CreatedAt:        common.GetTimestamp(),
		Type:             LogTypeError,
		Content:          content,
		PromptTokens:     0,
		CompletionTokens: 0,
		TokenName:        tokenName,
		ModelName:        modelName,
		Quota:            0,
		ChannelId:        channelId,
		TokenId:          tokenId,
		UseTime:          useTimeSeconds,
		IsStream:         isStream,
		Group:            group,
		Ip: func() string {
			if needRecordIp {
				return c.ClientIP()
			}
			return ""
		}(),
		RequestId:         requestId,
		UpstreamRequestId: upstreamRequestId,
		Other:             otherStr,
	}
	err := LOG_DB.Create(log).Error
	if err != nil {
		logger.LogError(c, "failed to record log: "+err.Error())
	}
}

type RecordConsumeLogParams struct {
	ChannelId        int                    `json:"channel_id"`
	PromptTokens     int                    `json:"prompt_tokens"`
	CompletionTokens int                    `json:"completion_tokens"`
	ModelName        string                 `json:"model_name"`
	TokenName        string                 `json:"token_name"`
	Quota            int                    `json:"quota"`
	Content          string                 `json:"content"`
	TokenId          int                    `json:"token_id"`
	UseTimeSeconds   int                    `json:"use_time_seconds"`
	IsStream         bool                   `json:"is_stream"`
	Group            string                 `json:"group"`
	Other            map[string]interface{} `json:"other"`
}

func RecordConsumeLog(c *gin.Context, userId int, params RecordConsumeLogParams) {
	if !common.LogConsumeEnabled {
		return
	}
	logger.LogInfo(c, fmt.Sprintf("record consume log: userId=%d, params=%s", userId, common.GetJsonString(params)))
	username := c.GetString("username")
	requestId := c.GetString(common.RequestIdKey)
	upstreamRequestId := c.GetString(common.UpstreamRequestIdKey)
	otherStr := common.MapToJsonStr(withRequestCompression(c, params.Other))
	// 判断是否需要记录 IP
	needRecordIp := false
	if settingMap, err := GetUserSetting(userId, false); err == nil {
		if settingMap.RecordIpLog {
			needRecordIp = true
		}
	}
	log := &Log{
		UserId:           userId,
		Username:         username,
		CreatedAt:        common.GetTimestamp(),
		Type:             LogTypeConsume,
		Content:          params.Content,
		PromptTokens:     params.PromptTokens,
		CompletionTokens: params.CompletionTokens,
		TokenName:        params.TokenName,
		ModelName:        params.ModelName,
		Quota:            params.Quota,
		ChannelId:        params.ChannelId,
		TokenId:          params.TokenId,
		UseTime:          params.UseTimeSeconds,
		IsStream:         params.IsStream,
		Group:            params.Group,
		Ip: func() string {
			if needRecordIp {
				return c.ClientIP()
			}
			return ""
		}(),
		RequestId:         requestId,
		UpstreamRequestId: upstreamRequestId,
		Other:             otherStr,
	}
	err := LOG_DB.Create(log).Error
	if err != nil {
		logger.LogError(c, "failed to record log: "+err.Error())
	} else {
		upsertTokenStatsCacheForLog(log)
	}
	if common.DataExportEnabled {
		gopool.Go(func() {
			LogQuotaData(userId, username, params.ModelName, params.Quota, common.GetTimestamp(), tokenUsedWithCache(params.PromptTokens, params.CompletionTokens, log.Other))
		})
	}
}

type RecordTaskBillingLogParams struct {
	UserId    int
	LogType   int
	Content   string
	ChannelId int
	ModelName string
	Quota     int
	TokenId   int
	Group     string
	Other     map[string]interface{}
}

func RecordTaskBillingLog(params RecordTaskBillingLogParams) {
	if params.LogType == LogTypeConsume && !common.LogConsumeEnabled {
		return
	}
	username, _ := GetUsernameById(params.UserId, false)
	tokenName := ""
	if params.TokenId > 0 {
		if token, err := GetTokenById(params.TokenId); err == nil {
			tokenName = token.Name
		}
	}
	log := &Log{
		UserId:    params.UserId,
		Username:  username,
		CreatedAt: common.GetTimestamp(),
		Type:      params.LogType,
		Content:   params.Content,
		TokenName: tokenName,
		ModelName: params.ModelName,
		Quota:     params.Quota,
		ChannelId: params.ChannelId,
		TokenId:   params.TokenId,
		Group:     params.Group,
		Other:     common.MapToJsonStr(params.Other),
	}
	err := LOG_DB.Create(log).Error
	if err != nil {
		common.SysLog("failed to record task billing log: " + err.Error())
	} else {
		upsertTokenStatsCacheForLog(log)
	}
}

// RecordPoeConsumeLogParams holds parameters for creating a Log entry from PoeLog sync data.
type RecordPoeConsumeLogParams struct {
	ChannelId        int
	ModelName        string
	Quota            int
	PromptTokens     int
	CompletionTokens int
	CreatedAt        int64
	Other            map[string]interface{}
}

// RecordPoeConsumeLog creates a Log entry for a PoeLog sync record without requiring
// *gin.Context. It also populates quota_data for the dashboard via LogQuotaData.
// The log entry is attributed to the root user since PoeLog billing is a system-level cost.
// Returns the created Log entry's ID for back-reference from PoeLog.LogId.
func RecordPoeConsumeLog(params RecordPoeConsumeLogParams) int {
	if !common.LogConsumeEnabled {
		return 0
	}
	// NOTE: Attribute PoeLog billing to the root user so dashboard per-user views
	// can display Poe costs correctly instead of orphaned entries with userId=0.
	rootUser := GetRootUser()
	userId := 0
	username := ""
	if rootUser != nil {
		userId = rootUser.Id
		username = rootUser.Username
	}
	log := &Log{
		UserId:           userId,
		Username:         username,
		CreatedAt:        params.CreatedAt,
		Type:             LogTypeConsume,
		Content:          "",
		PromptTokens:     params.PromptTokens,
		CompletionTokens: params.CompletionTokens,
		ModelName:        params.ModelName,
		Quota:            params.Quota,
		ChannelId:        params.ChannelId,
		Other:            common.MapToJsonStr(params.Other),
	}
	if err := LOG_DB.Create(log).Error; err != nil {
		common.SysLog("failed to record poe consume log: " + err.Error())
		return 0
	}
	upsertTokenStatsCacheForLog(log)
	if common.DataExportEnabled {
		gopool.Go(func() {
			LogQuotaData(userId, username, params.ModelName, params.Quota, params.CreatedAt, tokenUsedWithCache(params.PromptTokens, params.CompletionTokens, log.Other))
		})
	}
	return log.Id
}

func GetAllLogs(logType int, startTimestamp int64, endTimestamp int64, modelName string, username string, tokenName string, startIdx int, num int, channel int, group string, requestId string, upstreamRequestId string) (logs []*Log, total int64, err error) {
	var tx *gorm.DB
	if logType == LogTypeUnknown {
		tx = LOG_DB
	} else {
		tx = LOG_DB.Where("logs.type = ?", logType)
	}

	if tx, err = applyExplicitLogTextFilter(tx, "logs.model_name", modelName); err != nil {
		return nil, 0, err
	}
	if tx, err = applyExplicitLogTextFilter(tx, "logs.username", username); err != nil {
		return nil, 0, err
	}
	if tokenName != "" {
		tx = tx.Where("logs.token_name = ?", tokenName)
	}
	if requestId != "" {
		tx = tx.Where("logs.request_id = ?", requestId)
	}
	if upstreamRequestId != "" {
		tx = tx.Where("logs.upstream_request_id = ?", upstreamRequestId)
	}
	if startTimestamp != 0 {
		tx = tx.Where("logs.created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("logs.created_at <= ?", endTimestamp)
	}
	if channel != 0 {
		tx = tx.Where("logs.channel_id = ?", channel)
	}
	if group != "" {
		tx = tx.Where("logs."+logGroupCol+" = ?", group)
	}
	err = tx.Model(&Log{}).Count(&total).Error
	if err != nil {
		return nil, 0, err
	}
	err = tx.Order("logs.id desc").Limit(num).Offset(startIdx).Find(&logs).Error
	if err != nil {
		return nil, 0, err
	}

	channelIds := types.NewSet[int]()
	for _, log := range logs {
		if log.ChannelId != 0 {
			channelIds.Add(log.ChannelId)
		}
	}

	if channelIds.Len() > 0 {
		var channels []struct {
			Id   int    `gorm:"column:id"`
			Name string `gorm:"column:name"`
		}
		if common.MemoryCacheEnabled {
			// Cache get channel
			for _, channelId := range channelIds.Items() {
				if cacheChannel, err := CacheGetChannel(channelId); err == nil {
					channels = append(channels, struct {
						Id   int    `gorm:"column:id"`
						Name string `gorm:"column:name"`
					}{
						Id:   channelId,
						Name: cacheChannel.Name,
					})
				}
			}
		} else {
			// Bulk query channels from DB
			if err = DB.Table("channels").Select("id, name").Where("id IN ?", channelIds.Items()).Find(&channels).Error; err != nil {
				return logs, total, err
			}
		}
		channelMap := make(map[int]string, len(channels))
		for _, channel := range channels {
			channelMap[channel.Id] = channel.Name
		}
		for i := range logs {
			logs[i].ChannelName = channelMap[logs[i].ChannelId]
		}
	}

	return logs, total, err
}

const logSearchCountLimit = 10000

func GetUserLogs(userId int, logType int, startTimestamp int64, endTimestamp int64, modelName string, tokenName string, startIdx int, num int, group string, requestId string, upstreamRequestId string) (logs []*Log, total int64, err error) {
	var tx *gorm.DB
	if logType == LogTypeUnknown {
		tx = LOG_DB.Where("logs.user_id = ?", userId)
	} else {
		tx = LOG_DB.Where("logs.user_id = ? and logs.type = ?", userId, logType)
	}

	if tx, err = applyExplicitLogTextFilter(tx, "logs.model_name", modelName); err != nil {
		return nil, 0, err
	}
	if tokenName != "" {
		tx = tx.Where("logs.token_name = ?", tokenName)
	}
	if requestId != "" {
		tx = tx.Where("logs.request_id = ?", requestId)
	}
	if upstreamRequestId != "" {
		tx = tx.Where("logs.upstream_request_id = ?", upstreamRequestId)
	}
	if startTimestamp != 0 {
		tx = tx.Where("logs.created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("logs.created_at <= ?", endTimestamp)
	}
	if group != "" {
		tx = tx.Where("logs."+logGroupCol+" = ?", group)
	}
	err = tx.Model(&Log{}).Limit(logSearchCountLimit).Count(&total).Error
	if err != nil {
		common.SysError("failed to count user logs: " + err.Error())
		return nil, 0, errors.New("查询日志失败")
	}
	err = tx.Order("logs.id desc").Limit(num).Offset(startIdx).Find(&logs).Error
	if err != nil {
		common.SysError("failed to search user logs: " + err.Error())
		return nil, 0, errors.New("查询日志失败")
	}

	formatUserLogs(logs, startIdx)
	return logs, total, err
}

type Stat struct {
	Quota int `json:"quota"`
	Rpm   int `json:"rpm"`
	Tpm   int `json:"tpm"`
}

type TokenDistributionData struct {
	CreatedAt        int64  `json:"created_at"`
	ModelName        string `json:"model_name"`
	InputTokens      int    `json:"input_tokens"`
	OutputTokens     int    `json:"output_tokens"`
	CacheReadTokens  int    `json:"cache_read_tokens"`
	CacheWriteTokens int    `json:"cache_write_tokens"`
	Count            int    `json:"count"`
}

type tokenDistributionLogRecord struct {
	Id               int    `json:"id"`
	CreatedAt        int64  `json:"created_at"`
	ModelName        string `json:"model_name"`
	PromptTokens     int    `json:"prompt_tokens"`
	CompletionTokens int    `json:"completion_tokens"`
	Other            string `json:"other"`
}

func toIntFromAny(value interface{}) int {
	switch v := value.(type) {
	case int:
		return v
	case int8:
		return int(v)
	case int16:
		return int(v)
	case int32:
		return int(v)
	case int64:
		return int(v)
	case uint:
		return int(v)
	case uint8:
		return int(v)
	case uint16:
		return int(v)
	case uint32:
		return int(v)
	case uint64:
		return int(v)
	case float32:
		return int(math.Round(float64(v)))
	case float64:
		return int(math.Round(v))
	default:
		return 0
	}
}

func getCacheWriteTokensFromOther(otherMap map[string]interface{}) int {
	cacheWriteTokens := toIntFromAny(otherMap["cache_write_tokens"])
	if cacheWriteTokens > 0 {
		return cacheWriteTokens
	}
	cacheCreationTokens := toIntFromAny(otherMap["cache_creation_tokens"])
	cacheCreationTokens5m := toIntFromAny(otherMap["cache_creation_tokens_5m"])
	cacheCreationTokens1h := toIntFromAny(otherMap["cache_creation_tokens_1h"])
	if cacheCreationTokens5m > 0 || cacheCreationTokens1h > 0 {
		splitTotal := cacheCreationTokens5m + cacheCreationTokens1h
		if cacheCreationTokens > splitTotal {
			return cacheCreationTokens
		}
		return splitTotal
	}
	if cacheCreationTokens > 0 {
		return cacheCreationTokens
	}
	return 0
}

// isAnthropicUsageSemantic reports whether a log row's other JSON was recorded under
// Claude/Anthropic usage semantics (see service.PostTextConsumeQuota), where
// prompt_tokens is text-only and excludes cache_read/cache_creation tokens — unlike
// OpenAI semantics, where prompt_tokens already includes cache_read as a subset.
func isAnthropicUsageSemantic(otherMap map[string]interface{}) bool {
	if _, ok := otherMap["usage_semantic"]; !ok {
		return false
	}
	semantic, _ := otherMap["usage_semantic"].(string)
	return semantic == "anthropic"
}

// tokenStatsCacheOtherTokens extracts the cache-read/cache-write token counts and the
// Claude/Anthropic semantic flag from a Log row's Other JSON. Both the live per-log
// cache write (upsertTokenStatsCacheForLog) and the historical backfill scan
// (scanLogsForStatsCacheDay) call this — sharing it with
// scanTokenDistribution/scanKeyDistribution's own inline parsing is what guarantees
// TokenStatsCache can never drift from what a raw scan would have computed for the
// same rows.
func tokenStatsCacheOtherTokens(other string) (cacheReadTokens int64, cacheWriteTokens int64, isAnthropic bool) {
	if other == "" {
		return 0, 0, false
	}
	otherMap := make(map[string]interface{})
	if err := common.UnmarshalJsonStr(other, &otherMap); err != nil {
		return 0, 0, false
	}
	cacheReadTokens = int64(toIntFromAny(otherMap["cache_tokens"]))
	cacheWriteTokens = int64(getCacheWriteTokensFromOther(otherMap))
	isAnthropic = isAnthropicUsageSemantic(otherMap)
	return cacheReadTokens, cacheWriteTokens, isAnthropic
}

// NOTE: mirrors TokenStatsCache so quota_data doesn't undercount cached calls.
func tokenUsedWithCache(promptTokens int, completionTokens int, other string) int {
	cacheReadTokens, cacheWriteTokens, isAnthropic := tokenStatsCacheOtherTokens(other)
	total := promptTokens + completionTokens + int(cacheWriteTokens)
	if isAnthropic {
		total += int(cacheReadTokens)
	}
	return total
}

func bucketTimestampToHour(timestamp int64) int64 {
	if timestamp <= 0 {
		return 0
	}
	return timestamp - (timestamp % 3600)
}

func GetTokenDistribution(startTimestamp int64, endTimestamp int64, username string) ([]*TokenDistributionData, error) {
	return getTokenDistributionAggregated(startTimestamp, endTimestamp, distributionFilter{Username: username})
}

// GetSelfTokenDistribution aggregates Token Distribution for a single user, identified
// by the server-side user id from the request context — never a client-supplied
// username/user parameter. Mirrors GetSelfKeyDistribution so both self endpoints
// isolate on the same stable identifier instead of the logs/cache username snapshot,
// which is not reliable for this purpose (see distributionFilter and the Username field
// comment on TokenStatsCache).
func GetSelfTokenDistribution(userId int, startTimestamp int64, endTimestamp int64) ([]*TokenDistributionData, error) {
	return getTokenDistributionAggregated(startTimestamp, endTimestamp, distributionFilter{UserId: userId})
}

// getTokenDistributionAggregated serves Token Distribution by splitting the requested
// range against the TokenStatsCache watermark (see tokenStatsCacheZonesFor): whole
// local-calendar days that are both cache-covered and fully contained in the request
// are answered from TokenStatsCache; everything else (recent/not-yet-backfilled history, today, and
// any partial boundary day) falls back to scanTokenDistribution, the original raw-logs
// scan. This keeps results complete even before the cache is populated (e.g. right
// after upgrade, or on a follower node whose synced watermark lags) — the cache can
// only ever narrow how much gets scanned, never how much data is included.
func getTokenDistributionAggregated(startTimestamp int64, endTimestamp int64, filter distributionFilter) ([]*TokenDistributionData, error) {
	zones := tokenStatsCacheZonesFor(startTimestamp, endTimestamp)

	var segments [][]*TokenDistributionData
	if zones.BeforeOk {
		segment, err := scanTokenDistribution(zones.BeforeStart, zones.BeforeEnd, filter)
		if err != nil {
			return nil, err
		}
		segments = append(segments, segment)
	}
	if zones.CacheOk {
		segment, err := queryTokenStatsCacheForTokenDistribution(zones.CacheFirstDay, zones.CacheLastDay, filter)
		if err != nil {
			return nil, err
		}
		segments = append(segments, segment)
	}
	if zones.AfterOk {
		segment, err := scanTokenDistribution(zones.AfterStart, zones.AfterEnd, filter)
		if err != nil {
			return nil, err
		}
		segments = append(segments, segment)
	}
	return mergeTokenDistributionData(segments...), nil
}

// mergeTokenDistributionData combines the up-to-three segments getTokenDistributionAggregated
// reads (raw-before, cache, raw-after) into one result, summing rows that share a
// (created_at, model_name) key — in practice the segments' time zones do not overlap,
// so this only ever combines distinct rows and re-sorts, but summing is harmless and
// keeps the merge correct even if that assumption is ever relaxed.
func mergeTokenDistributionData(segments ...[]*TokenDistributionData) []*TokenDistributionData {
	type key struct {
		CreatedAt int64
		ModelName string
	}
	merged := make(map[key]*TokenDistributionData)
	for _, segment := range segments {
		for _, item := range segment {
			k := key{CreatedAt: item.CreatedAt, ModelName: item.ModelName}
			existing, ok := merged[k]
			if !ok {
				clone := *item
				merged[k] = &clone
				continue
			}
			existing.InputTokens += item.InputTokens
			existing.OutputTokens += item.OutputTokens
			existing.CacheReadTokens += item.CacheReadTokens
			existing.CacheWriteTokens += item.CacheWriteTokens
			existing.Count += item.Count
		}
	}
	result := make([]*TokenDistributionData, 0, len(merged))
	for _, item := range merged {
		result = append(result, item)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].CreatedAt == result[j].CreatedAt {
			return result[i].ModelName < result[j].ModelName
		}
		return result[i].CreatedAt < result[j].CreatedAt
	})
	return result
}

// NOTE: scanTokenDistribution aggregates token distribution straight from the logs table.
// NOTE: Poe channel records carry billing_source "poe_log" in the other field and have
// NOTE: real token values in the standard prompt_tokens/completion_tokens columns, so
// NOTE: they are included naturally — no special exclusion is needed.
func scanTokenDistribution(startTimestamp int64, endTimestamp int64, filter distributionFilter) ([]*TokenDistributionData, error) {
	base := LOG_DB.Table("logs").Select("id, created_at, model_name, prompt_tokens, completion_tokens, other").Where("type = ?", LogTypeConsume)
	if startTimestamp != 0 {
		base = base.Where("created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		base = base.Where("created_at <= ?", endTimestamp)
	}
	if filter.UserId != 0 {
		base = base.Where("user_id = ?", filter.UserId)
	}
	if filter.Username != "" {
		base = base.Where("username = ?", filter.Username)
	}

	type aggregateKey struct {
		CreatedAt int64
		ModelName string
	}
	aggregates := make(map[aggregateKey]*TokenDistributionData)

	// NOTE: Offset/Limit pagination has no stable row order without ORDER BY, so on an
	// NOTE: actively-written logs table, concurrent inserts can shift the result set and
	// NOTE: cause rows to be skipped or double-counted between pages ("drift"). Seek
	// NOTE: (keyset) pagination on the id primary key avoids this: every row keeps a
	// NOTE: fixed id, so "id > lastId" always resumes exactly where the previous page
	// NOTE: left off regardless of concurrent writes.
	const batchSize = 1000
	lastId := 0
	for {
		var batch []tokenDistributionLogRecord
		if err := base.Where("id > ?", lastId).Order("id ASC").Limit(batchSize).Find(&batch).Error; err != nil {
			return nil, err
		}
		if len(batch) == 0 {
			break
		}
		for _, record := range batch {
			bucket := bucketTimestampToHour(record.CreatedAt)
			if bucket == 0 {
				continue
			}
			modelName := record.ModelName
			if modelName == "" {
				modelName = "Unknown"
			}
			key := aggregateKey{CreatedAt: bucket, ModelName: modelName}
			item, ok := aggregates[key]
			if !ok {
				item = &TokenDistributionData{CreatedAt: bucket, ModelName: modelName}
				aggregates[key] = item
			}
			item.InputTokens += record.PromptTokens
			item.OutputTokens += record.CompletionTokens
			item.Count += 1

			if record.Other != "" {
				otherMap := make(map[string]interface{})
				if err := common.UnmarshalJsonStr(record.Other, &otherMap); err == nil {
					cacheReadTokens := toIntFromAny(otherMap["cache_tokens"])
					// NOTE: Claude/Anthropic semantic reports prompt_tokens as text-only,
					// NOTE: excluding cache_read — unlike OpenAI, where prompt_tokens already
					// NOTE: includes it. Add it back here so InputTokens uniformly means
					// NOTE: "total input including cache read" regardless of provider.
					if isAnthropicUsageSemantic(otherMap) {
						item.InputTokens += cacheReadTokens
					}
					item.CacheReadTokens += cacheReadTokens
					item.CacheWriteTokens += getCacheWriteTokensFromOther(otherMap)
				}
			}
		}
		lastId = batch[len(batch)-1].Id
		if len(batch) < batchSize {
			break
		}
	}

	result := make([]*TokenDistributionData, 0, len(aggregates))
	for _, item := range aggregates {
		result = append(result, item)
	}

	sort.Slice(result, func(i, j int) bool {
		if result[i].CreatedAt == result[j].CreatedAt {
			return result[i].ModelName < result[j].ModelName
		}
		return result[i].CreatedAt < result[j].CreatedAt
	})
	return result, nil
}

// KeyDistributionData is the per-key consumption aggregate rendered on the Key
// statistics dashboard: one row per token_id + token_name + model_name group.
type KeyDistributionData struct {
	TokenId          int    `json:"token_id"`
	TokenName        string `json:"token_name"`
	ModelName        string `json:"model_name"`
	InputTokens      int    `json:"input_tokens"`
	OutputTokens     int    `json:"output_tokens"`
	CacheReadTokens  int    `json:"cache_read_tokens"`
	CacheWriteTokens int    `json:"cache_write_tokens"`
	TotalTokens      int    `json:"total_tokens"`
	Count            int    `json:"count"`
	Quota            int    `json:"quota"`
}

// keyDistributionLogRecord is the raw per-log row read from the logs table before
// Go-side aggregation, mirroring tokenDistributionLogRecord.
type keyDistributionLogRecord struct {
	Id               int    `json:"id"`
	TokenId          int    `json:"token_id"`
	TokenName        string `json:"token_name"`
	ModelName        string `json:"model_name"`
	PromptTokens     int    `json:"prompt_tokens"`
	CompletionTokens int    `json:"completion_tokens"`
	Quota            int    `json:"quota"`
	Other            string `json:"other"`
}

// distributionFilter narrows getKeyDistributionAggregated/getTokenDistributionAggregated
// to either a specific user (self view, enforced by server-side user_id) or an optional
// username (admin view). Shared by both Key Distribution and Token Distribution so self
// views on both endpoints isolate on the same stable identifier.
type distributionFilter struct {
	UserId   int
	Username string
}

// GetKeyDistribution aggregates consume logs by token_id + token_name + model_name for
// the admin dashboard. username is optional and, when set, narrows the result to a
// single user (mirrors GetTokenDistribution's admin username filter).
func GetKeyDistribution(startTimestamp int64, endTimestamp int64, username string) ([]*KeyDistributionData, error) {
	return getKeyDistributionAggregated(startTimestamp, endTimestamp, distributionFilter{Username: username})
}

// GetSelfKeyDistribution aggregates consume logs for a single user, identified by the
// server-side user id from the request context — never a client-supplied
// username/user parameter.
func GetSelfKeyDistribution(userId int, startTimestamp int64, endTimestamp int64) ([]*KeyDistributionData, error) {
	return getKeyDistributionAggregated(startTimestamp, endTimestamp, distributionFilter{UserId: userId})
}

// NOTE: getKeyDistributionAggregated reads token_id/token_name straight from the logs
// NOTE: snapshot (no JOIN against tokens), so deleted keys still show up in historical
// NOTE: stats. Cache hit/write tokens live only in the logs.other JSON column, so —
// NOTE: like scanTokenDistribution — rows are read in batches and aggregated in Go
// NOTE: rather than with a single SQL GROUP BY/SUM.
//
// Like getTokenDistributionAggregated, it splits the requested range against the
// TokenStatsCache watermark (see tokenStatsCacheZonesFor): whole local-calendar days
// that are both cache-covered and fully contained in the request are answered from
// TokenStatsCache; everything else falls back to scanKeyDistribution, the original raw
// scan. Key Distribution has no time dimension in its output (unlike Token
// Distribution's hour buckets), so — unlike there — day-granularity cache storage
// loses no precision here at all.
func getKeyDistributionAggregated(startTimestamp int64, endTimestamp int64, filter distributionFilter) ([]*KeyDistributionData, error) {
	zones := tokenStatsCacheZonesFor(startTimestamp, endTimestamp)

	var segments [][]*KeyDistributionData
	if zones.BeforeOk {
		segment, err := scanKeyDistribution(zones.BeforeStart, zones.BeforeEnd, filter)
		if err != nil {
			return nil, err
		}
		segments = append(segments, segment)
	}
	if zones.CacheOk {
		segment, err := queryTokenStatsCacheForKeyDistribution(zones.CacheFirstDay, zones.CacheLastDay, filter)
		if err != nil {
			return nil, err
		}
		segments = append(segments, segment)
	}
	if zones.AfterOk {
		segment, err := scanKeyDistribution(zones.AfterStart, zones.AfterEnd, filter)
		if err != nil {
			return nil, err
		}
		segments = append(segments, segment)
	}
	result := mergeKeyDistributionData(segments...)
	sortKeyDistributionData(result)
	return result, nil
}

// mergeKeyDistributionData combines the up-to-three segments getKeyDistributionAggregated
// reads (raw-before, cache, raw-after) into one result, summing rows that share a
// (token_id, token_name, model_name) key — unlike Token Distribution's merge, these
// segments commonly DO share keys (the same key can be used across the whole queried
// range), so this summation is load-bearing, not just a safety net.
func mergeKeyDistributionData(segments ...[]*KeyDistributionData) []*KeyDistributionData {
	type key struct {
		TokenId   int
		TokenName string
		ModelName string
	}
	merged := make(map[key]*KeyDistributionData)
	for _, segment := range segments {
		for _, item := range segment {
			k := key{TokenId: item.TokenId, TokenName: item.TokenName, ModelName: item.ModelName}
			existing, ok := merged[k]
			if !ok {
				clone := *item
				merged[k] = &clone
				continue
			}
			existing.InputTokens += item.InputTokens
			existing.OutputTokens += item.OutputTokens
			existing.CacheReadTokens += item.CacheReadTokens
			existing.CacheWriteTokens += item.CacheWriteTokens
			existing.Count += item.Count
			existing.Quota += item.Quota
			existing.TotalTokens += item.TotalTokens
		}
	}
	result := make([]*KeyDistributionData, 0, len(merged))
	for _, item := range merged {
		result = append(result, item)
	}
	return result
}

// scanKeyDistribution is the original full raw-logs scan behind getKeyDistributionAggregated,
// and also the oracle scanLogsForStatsCacheDay's backfill must agree with.
func scanKeyDistribution(startTimestamp int64, endTimestamp int64, filter distributionFilter) ([]*KeyDistributionData, error) {
	base := LOG_DB.Table("logs").Select("id, token_id, token_name, model_name, prompt_tokens, completion_tokens, quota, other").Where("type = ?", LogTypeConsume)
	if startTimestamp != 0 {
		base = base.Where("created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		base = base.Where("created_at <= ?", endTimestamp)
	}
	if filter.UserId != 0 {
		base = base.Where("user_id = ?", filter.UserId)
	}
	if filter.Username != "" {
		base = base.Where("username = ?", filter.Username)
	}

	type aggregateKey struct {
		TokenId   int
		TokenName string
		ModelName string
	}
	aggregates := make(map[aggregateKey]*KeyDistributionData)

	// NOTE: see scanTokenDistribution — seek (keyset) pagination on id avoids the row
	// NOTE: skipping/double-counting ("drift") that Offset/Limit without ORDER BY can
	// NOTE: produce on an actively-written logs table.
	const batchSize = 1000
	lastId := 0
	for {
		var batch []keyDistributionLogRecord
		if err := base.Where("id > ?", lastId).Order("id ASC").Limit(batchSize).Find(&batch).Error; err != nil {
			return nil, err
		}
		if len(batch) == 0 {
			break
		}
		for _, record := range batch {
			key := aggregateKey{TokenId: record.TokenId, TokenName: record.TokenName, ModelName: record.ModelName}
			item, ok := aggregates[key]
			if !ok {
				item = &KeyDistributionData{TokenId: record.TokenId, TokenName: record.TokenName, ModelName: record.ModelName}
				aggregates[key] = item
			}
			item.InputTokens += record.PromptTokens
			item.OutputTokens += record.CompletionTokens
			item.Count += 1
			item.Quota += record.Quota

			if record.Other != "" {
				otherMap := make(map[string]interface{})
				if err := common.UnmarshalJsonStr(record.Other, &otherMap); err == nil {
					cacheReadTokens := toIntFromAny(otherMap["cache_tokens"])
					// NOTE: Claude/Anthropic semantic reports prompt_tokens as text-only,
					// NOTE: excluding cache_read — unlike OpenAI, where prompt_tokens already
					// NOTE: includes it. Add it back here so InputTokens uniformly means
					// NOTE: "total input including cache read" regardless of provider.
					if isAnthropicUsageSemantic(otherMap) {
						item.InputTokens += cacheReadTokens
					}
					item.CacheReadTokens += cacheReadTokens
					item.CacheWriteTokens += getCacheWriteTokensFromOther(otherMap)
				}
			}
		}
		lastId = batch[len(batch)-1].Id
		if len(batch) < batchSize {
			break
		}
	}

	result := make([]*KeyDistributionData, 0, len(aggregates))
	for _, item := range aggregates {
		// NOTE: InputTokens is normalized above to always include cache_read (see the
		// NOTE: isAnthropicUsageSemantic branch), so this sum is the true total for both
		// NOTE: OpenAI and Claude semantics without double-counting cache_read.
		item.TotalTokens = item.InputTokens + item.OutputTokens + item.CacheWriteTokens
		result = append(result, item)
	}

	sortKeyDistributionData(result)
	return result, nil
}

// tokenStatsCacheLogRecord is the raw per-log row scanLogsForStatsCacheDay reads before
// Go-side aggregation, wide enough to cover both Token and Key Distribution's grouping
// dimensions since it feeds one unified TokenStatsCache row per (user, token, model).
type tokenStatsCacheLogRecord struct {
	Id               int    `json:"id"`
	UserId           int    `json:"user_id"`
	Username         string `json:"username"`
	TokenId          int    `json:"token_id"`
	TokenName        string `json:"token_name"`
	ModelName        string `json:"model_name"`
	PromptTokens     int    `json:"prompt_tokens"`
	CompletionTokens int    `json:"completion_tokens"`
	Quota            int    `json:"quota"`
	Other            string `json:"other"`
}

// scanLogsForStatsCacheDay scans every LogTypeConsume row for one local calendar day
// (day must already be day-truncated — see BucketTimestampToDay) and aggregates them into the
// (day, user, token, model) grain TokenStatsCache stores, using the same keyset
// pagination and cache-token/Anthropic normalization (tokenStatsCacheOtherTokens) as
// scanTokenDistribution/scanKeyDistribution so a backfilled day and a raw scan of that
// same day can never disagree. It is the sole data source for
// BackfillTokenStatsCacheDay; the returned deltas fully replace that day's cache rows.
func scanLogsForStatsCacheDay(day int64) ([]tokenStatsCacheDelta, int64, error) {
	base := LOG_DB.Table("logs").
		Select("id, user_id, username, token_id, token_name, model_name, prompt_tokens, completion_tokens, quota, other").
		Where("type = ?", LogTypeConsume).
		Where("created_at >= ? AND created_at < ?", day, day+86400)

	type aggregateKey struct {
		UserId    int
		TokenId   int
		TokenName string
		ModelName string
	}
	aggregates := make(map[aggregateKey]*tokenStatsCacheDelta)

	const batchSize = 1000
	lastId := 0
	var scanned int64
	for {
		var batch []tokenStatsCacheLogRecord
		if err := base.Where("id > ?", lastId).Order("id ASC").Limit(batchSize).Find(&batch).Error; err != nil {
			return nil, 0, err
		}
		if len(batch) == 0 {
			break
		}
		for _, record := range batch {
			key := aggregateKey{UserId: record.UserId, TokenId: record.TokenId, TokenName: record.TokenName, ModelName: record.ModelName}
			item, ok := aggregates[key]
			if !ok {
				item = &tokenStatsCacheDelta{
					Day: day, UserId: record.UserId, TokenId: record.TokenId,
					TokenName: record.TokenName, ModelName: record.ModelName,
				}
				aggregates[key] = item
			}
			// Last-write-wins: batches arrive in id (chronological) order, so the final
			// value seen for this key is that day's most recent snapshot of the username.
			item.Username = record.Username
			item.InputTokens += int64(record.PromptTokens)
			item.OutputTokens += int64(record.CompletionTokens)
			item.Count++
			item.Quota += int64(record.Quota)

			cacheReadTokens, cacheWriteTokens, isAnthropic := tokenStatsCacheOtherTokens(record.Other)
			if isAnthropic {
				item.InputTokens += cacheReadTokens
			}
			item.CacheReadTokens += cacheReadTokens
			item.CacheWriteTokens += cacheWriteTokens
		}
		scanned += int64(len(batch))
		lastId = batch[len(batch)-1].Id
		if len(batch) < batchSize {
			break
		}
	}

	deltas := make([]tokenStatsCacheDelta, 0, len(aggregates))
	for _, item := range aggregates {
		deltas = append(deltas, *item)
	}
	return deltas, scanned, nil
}

// sortKeyDistributionData orders rows by total_tokens desc, with a fully deterministic
// secondary sort (token_id, model_name, token_name) so ties render consistently.
func sortKeyDistributionData(data []*KeyDistributionData) {
	sort.SliceStable(data, func(i, j int) bool {
		if data[i].TotalTokens != data[j].TotalTokens {
			return data[i].TotalTokens > data[j].TotalTokens
		}
		if data[i].TokenId != data[j].TokenId {
			return data[i].TokenId < data[j].TokenId
		}
		if data[i].ModelName != data[j].ModelName {
			return data[i].ModelName < data[j].ModelName
		}
		return data[i].TokenName < data[j].TokenName
	})
}

func SumUsedQuota(logType int, startTimestamp int64, endTimestamp int64, modelName string, username string, tokenName string, channel int, group string) (stat Stat, err error) {
	tx := LOG_DB.Table("logs").Select("sum(quota) quota")

	// 为rpm和tpm创建单独的查询
	rpmTpmQuery := LOG_DB.Table("logs").Select("count(*) rpm, sum(prompt_tokens) + sum(completion_tokens) tpm")

	if tx, err = applyExplicitLogTextFilter(tx, "username", username); err != nil {
		return stat, err
	}
	if rpmTpmQuery, err = applyExplicitLogTextFilter(rpmTpmQuery, "username", username); err != nil {
		return stat, err
	}
	if tokenName != "" {
		tx = tx.Where("token_name = ?", tokenName)
		rpmTpmQuery = rpmTpmQuery.Where("token_name = ?", tokenName)
	}
	if startTimestamp != 0 {
		tx = tx.Where("created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("created_at <= ?", endTimestamp)
	}
	if tx, err = applyExplicitLogTextFilter(tx, "model_name", modelName); err != nil {
		return stat, err
	}
	if rpmTpmQuery, err = applyExplicitLogTextFilter(rpmTpmQuery, "model_name", modelName); err != nil {
		return stat, err
	}
	if channel != 0 {
		tx = tx.Where("channel_id = ?", channel)
		rpmTpmQuery = rpmTpmQuery.Where("channel_id = ?", channel)
	}
	if group != "" {
		tx = tx.Where(logGroupCol+" = ?", group)
		rpmTpmQuery = rpmTpmQuery.Where(logGroupCol+" = ?", group)
	}

	tx = tx.Where("type = ?", LogTypeConsume)
	rpmTpmQuery = rpmTpmQuery.Where("type = ?", LogTypeConsume)

	// 只统计最近60秒的rpm和tpm
	rpmTpmQuery = rpmTpmQuery.Where("created_at >= ?", time.Now().Add(-60*time.Second).Unix())

	// 执行查询
	if err := tx.Scan(&stat).Error; err != nil {
		common.SysError("failed to query log stat: " + err.Error())
		return stat, errors.New("查询统计数据失败")
	}
	var rateStat struct {
		Rpm int
		Tpm int
	}
	if err := rpmTpmQuery.Scan(&rateStat).Error; err != nil {
		common.SysError("failed to query rpm/tpm stat: " + err.Error())
		return stat, errors.New("查询统计数据失败")
	}
	stat.Rpm = rateStat.Rpm
	stat.Tpm = rateStat.Tpm

	return stat, nil
}

func SumUsedToken(logType int, startTimestamp int64, endTimestamp int64, modelName string, username string, tokenName string) (token int) {
	tx := LOG_DB.Table("logs").Select("ifnull(sum(prompt_tokens),0) + ifnull(sum(completion_tokens),0)")
	if username != "" {
		tx = tx.Where("username = ?", username)
	}
	if tokenName != "" {
		tx = tx.Where("token_name = ?", tokenName)
	}
	if startTimestamp != 0 {
		tx = tx.Where("created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("created_at <= ?", endTimestamp)
	}
	if modelName != "" {
		tx = tx.Where("model_name = ?", modelName)
	}
	tx.Where("type = ?", LogTypeConsume).Scan(&token)
	return token
}

func DeleteExpiredConsumeLogs(ctx context.Context, cutoff, historyStart, watermark int64) (int64, error) {
	// NOTE: The stats backfill still needs raw rows in [historyStart, watermark).
	query := LOG_DB.WithContext(ctx).Model(&Log{}).
		Where("type = ? AND created_at < ?", LogTypeConsume, cutoff).
		Where("(created_at < ? OR created_at >= ?)", historyStart, watermark)
	return deleteLogRowsInBatches(query)
}

func deleteLogRowsInBatches(query *gorm.DB) (int64, error) {
	const batchSize = 500
	// NOTE: Clone the same scope for each query; DELETE LIMIT is not portable.
	query = query.Session(&gorm.Session{})
	var deleted, lastID int64
	for {
		var ids []int64
		err := query.Where("id > ?", lastID).Order("id ASC").Limit(batchSize).Pluck("id", &ids).Error
		if err != nil || len(ids) == 0 {
			return deleted, err
		}
		result := query.Where("id IN ?", ids).Delete(query.Statement.Model)
		if result.Error != nil {
			return deleted, result.Error
		}
		deleted += result.RowsAffected
		if len(ids) < batchSize {
			return deleted, nil
		}
		lastID = ids[len(ids)-1]
	}
}

func DeleteOldLog(ctx context.Context, targetTimestamp int64, limit int) (int64, error) {
	var total int64 = 0

	for {
		if nil != ctx.Err() {
			return total, ctx.Err()
		}

		result := LOG_DB.Where("created_at < ?", targetTimestamp).Limit(limit).Delete(&Log{})
		if nil != result.Error {
			return total, result.Error
		}

		total += result.RowsAffected

		if result.RowsAffected < int64(limit) {
			break
		}
	}

	return total, nil
}
