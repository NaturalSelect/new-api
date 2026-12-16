package model

import "errors"

type MigrateChannelConfigParams struct {
	SourceChannelId int
	TargetChannelId int
	OverwriteName   bool
	OverwriteStatus bool
}

func MigrateChannelConfig(params MigrateChannelConfigParams) (*Channel, error) {
	if params.SourceChannelId <= 0 || params.TargetChannelId <= 0 {
		return nil, errors.New("source and target channel IDs are required")
	}
	if params.SourceChannelId == params.TargetChannelId {
		return nil, errors.New("source and target channels cannot be the same")
	}

	tx := DB.Begin()
	if tx.Error != nil {
		return nil, tx.Error
	}
	committed := false
	defer func() {
		if !committed {
			tx.Rollback()
		}
	}()

	var source Channel
	if err := tx.First(&source, "id = ?", params.SourceChannelId).Error; err != nil {
		return nil, err
	}
	var target Channel
	if err := tx.First(&target, "id = ?", params.TargetChannelId).Error; err != nil {
		return nil, err
	}

	// NOTE: Keep target's id, key, channel_info, created_time, and runtime/balance stats intact.
	updates := map[string]any{
		"type":                  source.Type,
		"open_ai_organization":  source.OpenAIOrganization,
		"test_model":            source.TestModel,
		"weight":                source.Weight,
		"base_url":              source.BaseURL,
		"other":                 source.Other,
		"models":                source.Models,
		"group":                 source.Group,
		"model_mapping":         source.ModelMapping,
		"status_code_mapping":   source.StatusCodeMapping,
		"priority":              source.Priority,
		"auto_ban":              source.AutoBan,
		"auto_ban_optimistic":   source.AutoBanOptimistic,
		"auto_unban_by_balance": source.AutoUnbanByBalance,
		"tag":                   source.Tag,
		"setting":               source.Setting,
		"param_override":        source.ParamOverride,
		"header_override":       source.HeaderOverride,
		"remark":                source.Remark,
		"settings":              source.OtherSettings,
	}
	if params.OverwriteName {
		updates["name"] = source.Name
	}
	if params.OverwriteStatus {
		updates["status"] = source.Status
	}

	if err := tx.Model(&Channel{}).Where("id = ?", target.Id).Updates(updates).Error; err != nil {
		return nil, err
	}

	var updated Channel
	if err := tx.First(&updated, "id = ?", target.Id).Error; err != nil {
		return nil, err
	}
	if err := updated.UpdateAbilities(tx); err != nil {
		return nil, err
	}

	if err := tx.Commit().Error; err != nil {
		return nil, err
	}
	committed = true
	return &updated, nil
}
