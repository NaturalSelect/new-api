package controller

import (
	"errors"
	"fmt"
	"net/http"
	"sort"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
)

type PlaygroundModelMeta struct {
	ModelName              string                  `json:"model_name"`
	Description            string                  `json:"description,omitempty"`
	Icon                   string                  `json:"icon,omitempty"`
	VendorID               int                     `json:"vendor_id,omitempty"`
	VendorName             string                  `json:"vendor_name,omitempty"`
	VendorIcon             string                  `json:"vendor_icon,omitempty"`
	Tags                   string                  `json:"tags,omitempty"`
	EnableGroups           []string                `json:"enable_groups,omitempty"`
	SupportedEndpointTypes []constant.EndpointType `json:"supported_endpoint_types,omitempty"`
	ContextLength          int                     `json:"context_length,omitempty"`
	MaxOutputTokens        int                     `json:"max_output_tokens,omitempty"`
	InputModalities        []string                `json:"input_modalities,omitempty"`
	OutputModalities       []string                `json:"output_modalities,omitempty"`
	Capabilities           []string                `json:"capabilities,omitempty"`
	SupportsNativeImage    bool                    `json:"supports_native_image,omitempty"`
}

func Playground(c *gin.Context) {
	playgroundRelay(c, types.RelayFormatOpenAI)
}

func PlaygroundImage(c *gin.Context) {
	playgroundRelay(c, types.RelayFormatOpenAIImage)
}

func playgroundRelay(c *gin.Context, format types.RelayFormat) {
	var newAPIError *types.NewAPIError

	defer func() {
		if newAPIError != nil {
			c.JSON(newAPIError.StatusCode, gin.H{
				"error": newAPIError.ToOpenAIError(),
			})
		}
	}()

	useAccessToken := c.GetBool("use_access_token")
	if useAccessToken {
		newAPIError = types.NewError(errors.New("暂不支持使用 access token"), types.ErrorCodeAccessDenied, types.ErrOptionWithSkipRetry())
		return
	}

	relayInfo, err := relaycommon.GenRelayInfo(c, format, nil, nil)
	if err != nil {
		newAPIError = types.NewError(err, types.ErrorCodeInvalidRequest, types.ErrOptionWithSkipRetry())
		return
	}

	userId := c.GetInt("id")

	// Write user context to ensure acceptUnsetRatio is available
	userCache, err := model.GetUserCache(userId)
	if err != nil {
		newAPIError = types.NewError(err, types.ErrorCodeQueryDataError, types.ErrOptionWithSkipRetry())
		return
	}
	userCache.WriteContext(c)

	tempToken := &model.Token{
		UserId: userId,
		Name:   fmt.Sprintf("playground-%s", relayInfo.UsingGroup),
		Group:  relayInfo.UsingGroup,
	}
	_ = middleware.SetupContextForToken(c, tempToken)
	common.SetContextKey(c, constant.ContextKeyPlaygroundToken, true)

	Relay(c, format)
}

func GetPlaygroundModels(c *gin.Context) {
	userId := c.GetInt("id")
	user, err := model.GetUserCache(userId)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	usableGroups := service.GetUserUsableGroups(user.Group)
	vendors := model.GetVendors()
	vendorMap := make(map[int]model.PricingVendor, len(vendors))
	for _, v := range vendors {
		vendorMap[v.ID] = v
	}

	filteredPricing := filterPricingByUsableGroups(model.GetPricing(), usableGroups)
	metaByName := make(map[string]PlaygroundModelMeta, len(filteredPricing))
	order := make([]string, 0, len(filteredPricing))

	for _, item := range filteredPricing {
		if _, exists := metaByName[item.ModelName]; exists {
			continue
		}
		allowedGroups := make([]string, 0, len(item.EnableGroup))
		for _, g := range item.EnableGroup {
			if g == "all" {
				allowedGroups = append(allowedGroups, g)
				continue
			}
			if _, ok := usableGroups[g]; ok {
				allowedGroups = append(allowedGroups, g)
			}
		}

		meta := PlaygroundModelMeta{
			ModelName:              item.ModelName,
			Description:            item.Description,
			Icon:                   item.Icon,
			VendorID:               item.VendorID,
			Tags:                   item.Tags,
			EnableGroups:           allowedGroups,
			SupportedEndpointTypes: item.SupportedEndpointTypes,
			ContextLength:          item.ContextLength,
			MaxOutputTokens:        item.MaxOutputTokens,
			InputModalities:        item.InputModalities,
			OutputModalities:       item.OutputModalities,
			Capabilities:           item.Capabilities,
			SupportsNativeImage:    model_setting.IsGeminiModelSupportImagine(item.ModelName),
		}
		if vendor, ok := vendorMap[item.VendorID]; ok {
			meta.VendorName = vendor.Name
			meta.VendorIcon = vendor.Icon
		}
		metaByName[item.ModelName] = meta
		order = append(order, item.ModelName)
	}

	groupNames := make([]string, 0, len(usableGroups))
	for g := range usableGroups {
		groupNames = append(groupNames, g)
	}
	sort.Strings(groupNames)

	extraModels := make(map[string][]string)
	for _, group := range groupNames {
		for _, modelName := range model.GetGroupEnabledModels(group) {
			if _, exists := metaByName[modelName]; exists {
				continue
			}
			extraModels[modelName] = append(extraModels[modelName], group)
		}
	}
	if len(extraModels) > 0 {
		extraNames := make([]string, 0, len(extraModels))
		for name := range extraModels {
			extraNames = append(extraNames, name)
		}
		sort.Strings(extraNames)
		for _, name := range extraNames {
			metaByName[name] = PlaygroundModelMeta{
				ModelName:           name,
				EnableGroups:        extraModels[name],
				SupportsNativeImage: model_setting.IsGeminiModelSupportImagine(name),
			}
			order = append(order, name)
		}
	}

	result := make([]PlaygroundModelMeta, 0, len(order))
	for _, name := range order {
		result = append(result, metaByName[name])
	}

	c.JSON(http.StatusOK, gin.H{
		"success":              true,
		"message":              "",
		"data":                 result,
		"image_model_keywords": operation_setting.GetPlaygroundImageModelKeywords(),
	})
}
