package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func insertModelStatusTestChannel(t *testing.T, name string, models string, tag string) *Channel {
	t.Helper()
	priority := int64(1)
	ch := &Channel{
		Name:     name,
		Key:      "sk-" + name,
		Status:   1,
		Models:   models,
		Group:    "default",
		Tag:      &tag,
		Priority: &priority,
	}
	require.NoError(t, DB.Create(ch).Error)
	return ch
}

func TestNormalizeChannelModelStatusFilter(t *testing.T) {
	assert.Equal(t, "empty", NormalizeChannelModelStatusFilter("empty"))
	assert.Equal(t, "empty", NormalizeChannelModelStatusFilter("  EMPTY "))
	assert.Equal(t, "configured", NormalizeChannelModelStatusFilter("configured"))
	assert.Equal(t, "configured", NormalizeChannelModelStatusFilter(" Configured "))
	assert.Equal(t, "", NormalizeChannelModelStatusFilter(""))
	assert.Equal(t, "", NormalizeChannelModelStatusFilter("all"))
	assert.Equal(t, "", NormalizeChannelModelStatusFilter("ALL"))
	assert.Equal(t, "", NormalizeChannelModelStatusFilter("unknown"))
}

func TestApplyChannelModelStatusFilter_AndSearch(t *testing.T) {
	truncateTables(t)

	cEmpty := insertModelStatusTestChannel(t, "empty-str", "", "tag-empty")
	cNull := insertModelStatusTestChannel(t, "null-val", "temp", "tag-empty")
	require.NoError(t, DB.Exec("UPDATE channels SET models = NULL WHERE id = ?", cNull.Id).Error)
	cSpaces := insertModelStatusTestChannel(t, "spaces", "   ", "tag-empty")
	cComma := insertModelStatusTestChannel(t, "comma", ",", "tag-empty")
	cCommaSpaces := insertModelStatusTestChannel(t, "comma-spaces", " , , ", "tag-mixed")
	cOne := insertModelStatusTestChannel(t, "one-model", "gpt-4o", "tag-mixed")
	cTwo := insertModelStatusTestChannel(t, "two-models", "gpt-4o,claude-3-5-sonnet", "tag-configured")

	t.Run("empty filter", func(t *testing.T) {
		var got []*Channel
		require.NoError(t, ApplyChannelModelStatusFilter(DB.Model(&Channel{}), "empty").Order("id asc").Find(&got).Error)
		var ids []int
		for _, ch := range got {
			ids = append(ids, ch.Id)
		}
		assert.Equal(t, []int{cEmpty.Id, cNull.Id, cSpaces.Id, cComma.Id, cCommaSpaces.Id}, ids)
	})

	t.Run("configured filter", func(t *testing.T) {
		var got []*Channel
		require.NoError(t, ApplyChannelModelStatusFilter(DB.Model(&Channel{}), "configured").Order("id asc").Find(&got).Error)
		var ids []int
		for _, ch := range got {
			ids = append(ids, ch.Id)
		}
		assert.Equal(t, []int{cOne.Id, cTwo.Id}, ids)
	})

	t.Run("all or blank filter", func(t *testing.T) {
		var gotAll []*Channel
		require.NoError(t, ApplyChannelModelStatusFilter(DB.Model(&Channel{}), "all").Find(&gotAll).Error)
		assert.Len(t, gotAll, 7)

		var gotBlank []*Channel
		require.NoError(t, ApplyChannelModelStatusFilter(DB.Model(&Channel{}), "").Find(&gotBlank).Error)
		assert.Len(t, gotBlank, 7)
	})

	t.Run("SearchChannels with modelStatus", func(t *testing.T) {
		got, err := SearchChannels("", "", "", "empty", true)
		require.NoError(t, err)
		assert.Len(t, got, 5)

		gotConfigured, err := SearchChannels("", "", "gpt-4o", "configured", true)
		require.NoError(t, err)
		assert.Len(t, gotConfigured, 2)

		gotConflict, err := SearchChannels("", "", "gpt-4o", "empty", true)
		require.NoError(t, err)
		assert.Empty(t, gotConflict)
	})

	t.Run("SearchTags with modelStatus", func(t *testing.T) {
		tagsEmpty, err := SearchTags("", "", "", "empty", true)
		require.NoError(t, err)
		var tagNames []string
		for _, tag := range tagsEmpty {
			if tag != nil {
				tagNames = append(tagNames, *tag)
			}
		}
		assert.ElementsMatch(t, []string{"tag-empty", "tag-mixed"}, tagNames)

		tagsConfigured, err := SearchTags("", "", "", "configured", true)
		require.NoError(t, err)
		var configuredNames []string
		for _, tag := range tagsConfigured {
			if tag != nil {
				configuredNames = append(configuredNames, *tag)
			}
		}
		assert.ElementsMatch(t, []string{"tag-mixed", "tag-configured"}, configuredNames)
	})
}
