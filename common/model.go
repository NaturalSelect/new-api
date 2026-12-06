package common

import (
	"strings"
	"sync"
)

var (
	// OpenAIResponseOnlyModels is a list of models that are only available for OpenAI responses.
	OpenAIResponseOnlyModels = []string{
		"o3-pro",
		"o3-deep-research",
		"o4-mini-deep-research",
	}
	DefaultImageGenerationModels = []string{
		"dall-e",
		"gpt-image",
		"imagen",
		"flux",
		"stable-diffusion",
		"sdxl",
		"sd3",
		"ideogram",
		"recraft",
		"cogview",
		"wanx",
		"wan2.6-t2i",
		"wan2.6-image",
		"wan2.7-image",
		"seedream",
		"kolors",
		"midjourney",
		"mj_",
		"playground-v",
		"grok-2-image",
		"grok-imagine",
		"nai-diffusion",
		"qwen-image",
		"z-image",
		"jimeng",
		"kling-image",
		"hunyuan-image",
		"doubao-image",
		"hidream",
		"step-1x",
		"nano-banana",
		"sora-image",
		"sora_image",
		"ernie-irag",
		"luma-photon",
		"bria-",
	}
	ImageGenerationModels   = append([]string(nil), DefaultImageGenerationModels...)
	imageGenerationModelsMu sync.RWMutex
	OpenAITextModels        = []string{
		"gpt-",
		"o1",
		"o3",
		"o4",
		"chatgpt",
	}
)

func NormalizeImageModelKeywords(keywords []string) []string {
	seen := make(map[string]struct{}, len(keywords))
	normalized := make([]string, 0, len(keywords))
	for _, raw := range keywords {
		item := strings.ToLower(strings.TrimSpace(raw))
		if item == "" {
			continue
		}
		if _, exists := seen[item]; exists {
			continue
		}
		seen[item] = struct{}{}
		normalized = append(normalized, item)
	}
	return normalized
}

func SetImageGenerationModels(keywords []string) {
	normalized := NormalizeImageModelKeywords(keywords)
	imageGenerationModelsMu.Lock()
	ImageGenerationModels = normalized
	imageGenerationModelsMu.Unlock()
}

func GetImageGenerationModels() []string {
	imageGenerationModelsMu.RLock()
	defer imageGenerationModelsMu.RUnlock()
	return append([]string(nil), ImageGenerationModels...)
}

func IsOpenAIResponseOnlyModel(modelName string) bool {
	for _, m := range OpenAIResponseOnlyModels {
		if strings.Contains(modelName, m) {
			return true
		}
	}
	return false
}

func IsImageGenerationModel(modelName string) bool {
	modelName = strings.ToLower(strings.TrimSpace(modelName))
	if modelName == "" {
		return false
	}
	imageGenerationModelsMu.RLock()
	patterns := ImageGenerationModels
	imageGenerationModelsMu.RUnlock()
	for _, raw := range patterns {
		m := strings.ToLower(strings.TrimSpace(raw))
		if m == "" {
			continue
		}
		if strings.HasPrefix(m, "prefix:") {
			prefix := strings.TrimSpace(strings.TrimPrefix(m, "prefix:"))
			if prefix != "" && strings.HasPrefix(modelName, prefix) {
				return true
			}
			continue
		}
		if strings.Contains(modelName, m) {
			return true
		}
	}
	return false
}

func IsOpenAITextModel(modelName string) bool {
	modelName = strings.ToLower(modelName)
	for _, m := range OpenAITextModels {
		if strings.Contains(modelName, m) {
			return true
		}
	}
	return false
}
