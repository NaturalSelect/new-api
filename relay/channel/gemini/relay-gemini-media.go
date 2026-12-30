package gemini

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/openaicompat"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
)

var geminiGenerationMimeTypes = map[string]bool{
	"audio/aac":       true,
	"audio/aiff":      true,
	"audio/alaw":      true,
	"audio/flac":      true,
	"audio/l16":       true,
	"audio/m4a":       true,
	"audio/mp4":       true,
	"audio/mulaw":     true,
	"audio/ogg":       true,
	"audio/opus":      true,
	"audio/webm":      true,
	"video/3gpp":      true,
	"video/quicktime": true,
	"video/webm":      true,
	"video/x-flv":     true,
}

var geminiOfficeMimeTypes = map[string]string{
	"doc":  "application/msword",
	"xls":  "application/vnd.ms-excel",
	"ppt":  "application/vnd.ms-powerpoint",
	"odp":  "application/vnd.oasis.opendocument.presentation",
	"ods":  "application/vnd.oasis.opendocument.spreadsheet",
	"odt":  "application/vnd.oasis.opendocument.text",
	"pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
	"xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	"docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
}

func responsesMediaToGemini(media dto.MediaInput) (dto.MediaContent, error) {
	if media.FileId != "" || media.Type == "input_video_reference" {
		return dto.MediaContent{}, fmt.Errorf("%w: OpenAI storage references cannot be resolved by Gemini", types.ErrUnsupportedMedia)
	}
	if media.Detail != "" && media.Detail != "auto" {
		return dto.MediaContent{}, fmt.Errorf("detail: %w: OpenAI media detail has no equivalent Gemini setting", types.ErrUnsupportedMedia)
	}
	if len(media.AudioFormat) != 0 {
		return dto.MediaContent{}, fmt.Errorf("format: %w: OpenAI audio format settings have no equivalent Gemini setting", types.ErrUnsupportedMedia)
	}
	meta := media.ToFileMeta()
	if meta == nil {
		return dto.MediaContent{}, fmt.Errorf("%w: a portable media source is required", types.ErrUnsupportedMedia)
	}
	switch media.Type {
	case "input_image":
		return dto.MediaContent{Type: dto.ContentTypeImageURL, FileSource: meta.Source}, nil
	case "input_audio":
		return dto.MediaContent{Type: dto.ContentTypeInputAudio, FileSource: meta.Source}, nil
	case "input_file":
		source := meta.Source
		if media.FileData != "" && !strings.HasPrefix(media.FileData, "data:") {
			if data, ok := openaicompat.PDFBase64Data(media.FileData, media.FileName); ok {
				source = types.NewBase64FileSource(data, "application/pdf")
			} else {
				source = types.NewBase64FileSource(media.FileData, geminiDocumentMimeType(media.FileName))
			}
		}
		return dto.MediaContent{
			Type:       dto.ContentTypeFile,
			File:       &dto.MessageFile{FileName: media.FileName},
			FileSource: source,
		}, nil
	}
	return dto.MediaContent{}, fmt.Errorf("%w: this media part has no Gemini representation", types.ErrUnsupportedMedia)
}

func geminiPartFromChatMedia(c *gin.Context, part dto.MediaContent, channelType int) (dto.GeminiPart, error) {
	var source types.FileSource
	var mimePrefix, displayName string
	switch part.Type {
	case dto.ContentTypeImageURL:
		mimePrefix = "image/"
		if image := part.GetImageMedia(); image != nil && image.Detail != "" && image.Detail != "auto" {
			return dto.GeminiPart{}, fmt.Errorf("detail: %w: OpenAI image detail has no equivalent Gemini setting", types.ErrUnsupportedMedia)
		}
	case dto.ContentTypeInputAudio:
		mimePrefix = "audio/"
		if part.FileSource == nil {
			audio := part.GetInputAudio()
			if audio == nil || audio.Data == "" || strings.ContainsAny(audio.Data, ":,") {
				return dto.GeminiPart{}, fmt.Errorf("input_audio: %w: expected inline base64 audio", types.ErrUnsupportedMedia)
			}
			switch audio.Format {
			case "mp3":
				source = types.NewBase64FileSource(audio.Data, "audio/mpeg")
			case "wav":
				source = types.NewBase64FileSource(audio.Data, "audio/wav")
			default:
				return dto.GeminiPart{}, fmt.Errorf("input_audio.format: %w: expected wav or mp3", types.ErrUnsupportedMedia)
			}
		}
	case dto.ContentTypeVideoUrl:
		mimePrefix = "video/"
	case dto.ContentTypeFile:
		if file := part.GetFile(); file != nil {
			displayName = file.FileName
			if part.FileSource == nil {
				if file.FileId != "" {
					return dto.GeminiPart{}, fmt.Errorf("file_id: %w: OpenAI storage references cannot be resolved by Gemini", types.ErrUnsupportedMedia)
				}
				source = part.ToFileSource()
				if source == nil || !source.IsURL() {
					data, ok := openaicompat.PDFBase64Data(file.FileData, file.FileName)
					if !ok {
						return dto.GeminiPart{}, fmt.Errorf("file_data: %w: expected an inline PDF or a document URL", types.ErrUnsupportedMedia)
					}
					source = types.NewBase64FileSource(data, "application/pdf")
				}
			}
		}
	default:
		return dto.GeminiPart{}, fmt.Errorf("%w: content part cannot be converted", types.ErrUnsupportedMedia)
	}
	if source == nil {
		source = part.ToFileSource()
	}
	if source == nil {
		return dto.GeminiPart{}, fmt.Errorf("%w: a media source is required", types.ErrUnsupportedMedia)
	}
	inlinePart, err := geminiGenerationInlinePart(c, source, mimePrefix, channelType)
	if err != nil {
		return dto.GeminiPart{}, err
	}
	if channelType != constant.ChannelTypeVertexAi {
		inlinePart.InlineData.DisplayName = displayName
	}
	return inlinePart, nil
}

func geminiGenerationInlinePart(c *gin.Context, source types.FileSource, mimePrefix string, channelType int) (dto.GeminiPart, error) {
	data, mimeType, err := service.GetBase64Data(c, source, "formatting media for Gemini")
	if err != nil {
		var corruptInput base64.CorruptInputError
		if !source.IsURL() && errors.As(err, &corruptInput) {
			return dto.GeminiPart{}, fmt.Errorf("%w: invalid base64 data", types.ErrUnsupportedMedia)
		}
		return dto.GeminiPart{}, fmt.Errorf("load Gemini media: %w", err)
	}
	mimeType = strings.ToLower(mimeType)
	supported := geminiSupportedMimeTypes[mimeType]
	if !supported && channelType != constant.ChannelTypeVertexAi {
		supported = geminiGenerationMimeTypes[mimeType] || isGeminiOfficeMimeType(mimeType)
	}
	if !supported || !strings.HasPrefix(mimeType, mimePrefix) {
		return dto.GeminiPart{}, fmt.Errorf("%w: media type is not supported for this Gemini input part", types.ErrUnsupportedMedia)
	}
	if mimePrefix == "" && !strings.HasPrefix(mimeType, "application/") && !strings.HasPrefix(mimeType, "text/") {
		return dto.GeminiPart{}, fmt.Errorf("%w: file input requires a supported document type", types.ErrUnsupportedMedia)
	}
	return dto.GeminiPart{InlineData: &dto.GeminiInlineData{MimeType: mimeType, Data: data}}, nil
}

func geminiPartsFromMarkdownImages(c *gin.Context, text string, attachSignature bool, channelType int) ([]dto.GeminiPart, error) {
	var parts []dto.GeminiPart
	remaining := text
	for searchFrom := 0; searchFrom < len(remaining); {
		start := strings.Index(remaining[searchFrom:], "![")
		if start < 0 {
			break
		}
		start += searchFrom
		bracket := strings.Index(remaining[start+2:], "](")
		if bracket < 0 {
			break
		}
		urlStart := start + 2 + bracket + 2
		searchFrom = urlStart
		if !strings.HasPrefix(remaining[urlStart:], "data:image/") {
			continue
		}
		end := strings.IndexByte(remaining[urlStart:], ')')
		if end < 0 {
			break
		}
		end += urlStart
		if start > 0 {
			parts = append(parts, dto.GeminiPart{Text: remaining[:start]})
		}
		source := types.NewBase64FileSource(remaining[urlStart:end], "")
		image, err := geminiGenerationInlinePart(c, source, "image/", channelType)
		if err != nil {
			return nil, err
		}
		if attachSignature {
			image.ThoughtSignature = json.RawMessage(strconv.Quote(thoughtSignatureBypassValue))
		}
		parts = append(parts, image)
		remaining = remaining[end+1:]
		searchFrom = 0
	}
	if remaining != "" {
		parts = append(parts, dto.GeminiPart{Text: remaining})
	}
	return parts, nil
}

func geminiDocumentMimeType(filename string) string {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(filename), "."))
	if mimeType := geminiOfficeMimeTypes[ext]; mimeType != "" {
		return mimeType
	}
	return service.GetMimeTypeByExtension(ext)
}

func isGeminiOfficeMimeType(mimeType string) bool {
	for _, officeMimeType := range geminiOfficeMimeTypes {
		if mimeType == officeMimeType {
			return true
		}
	}
	return false
}
