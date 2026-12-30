package openaicompat

import (
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/types"
)

func ValidateChatTextOutput(req *dto.GeneralOpenAIRequest, destination string) (bool, error) {
	if !isEmptyRawJSON(req.Audio) {
		return false, fmt.Errorf("audio: %w: audio output is not supported when converting to %s", types.ErrUnsupportedMedia, destination)
	}
	if isEmptyRawJSON(req.Modalities) {
		return false, nil
	}
	var modalities []string
	if err := common.Unmarshal(req.Modalities, &modalities); err != nil || len(modalities) != 1 || modalities[0] != "text" {
		return false, fmt.Errorf("modalities: %w: only text output can be requested when converting to %s", types.ErrUnsupportedMedia, destination)
	}
	return true, nil
}

func ValidateChatAudioReference(msg dto.Message, destination string) error {
	if !isEmptyRawJSON(msg.Audio) {
		return fmt.Errorf("audio: %w: assistant audio references cannot be converted to %s", types.ErrUnsupportedMedia, destination)
	}
	return nil
}

func isChatMediaPart(partType string) bool {
	switch partType {
	case dto.ContentTypeImageURL, dto.ContentTypeInputAudio, dto.ContentTypeFile, dto.ContentTypeVideoUrl:
		return true
	}
	return false
}

func chatMediaToResponses(part dto.MediaContent, allowFileIDs bool) (map[string]any, error) {
	switch part.Type {
	case dto.ContentTypeImageURL:
		image := part.GetImageMedia()
		if image != nil && image.Url != "" {
			out := map[string]any{"type": "input_image", "image_url": image.Url}
			if image.Detail != "" {
				out["detail"] = image.Detail
			}
			return out, nil
		}
	case dto.ContentTypeInputAudio:
		audio := part.GetInputAudio()
		if audio != nil && audio.Data != "" && !strings.ContainsAny(audio.Data, ":,") {
			switch audio.Format {
			case "wav":
				return map[string]any{"type": "input_audio", "audio_url": "data:audio/wav;base64," + audio.Data}, nil
			case "mp3":
				return map[string]any{"type": "input_audio", "audio_url": "data:audio/mpeg;base64," + audio.Data}, nil
			}
		}
	case dto.ContentTypeFile:
		file := part.GetFile()
		if file != nil && (file.FileId == "") != (file.FileData == "") {
			out := map[string]any{"type": "input_file"}
			if file.FileId != "" {
				if !allowFileIDs {
					return nil, fmt.Errorf("%w: file_id requires a compatible file store", types.ErrUnsupportedMedia)
				}
				out["file_id"] = file.FileId
			} else {
				data, ok := PDFBase64Data(file.FileData, file.FileName)
				if !ok {
					return nil, fmt.Errorf("%w: file_data must contain an inline PDF", types.ErrUnsupportedMedia)
				}
				out["file_data"] = "data:application/pdf;base64," + data
			}
			if file.FileName != "" {
				out["filename"] = file.FileName
			}
			return out, nil
		}
	case dto.ContentTypeVideoUrl:
		return nil, fmt.Errorf("%w: video_url cannot be converted to an OpenAI video reference", types.ErrUnsupportedMedia)
	}
	return nil, fmt.Errorf("%w: invalid image, audio, or file source", types.ErrUnsupportedMedia)
}

func responsesMediaToChat(media dto.MediaInput) (dto.MediaContent, error) {
	if media.FileId != "" {
		return dto.MediaContent{}, fmt.Errorf("file_id: %w: this conversion cannot resolve a provider file reference", types.ErrUnsupportedMedia)
	}
	switch media.Type {
	case "input_image":
		if media.ImageUrl != "" {
			return dto.MediaContent{
				Type:     dto.ContentTypeImageURL,
				ImageUrl: &dto.MessageImageUrl{Url: media.ImageUrl, Detail: media.Detail},
			}, nil
		}
	case "input_file":
		if media.FileUrl != "" || media.Detail != "" {
			return dto.MediaContent{}, fmt.Errorf("input_file: %w: Chat Completions does not accept file_url or file detail", types.ErrUnsupportedMedia)
		}
		if data, ok := PDFBase64Data(media.FileData, media.FileName); ok {
			return dto.MediaContent{
				Type: dto.ContentTypeFile,
				File: &dto.MessageFile{FileName: media.FileName, FileData: data},
			}, nil
		}
	case "input_audio":
		if !isEmptyRawJSON(media.AudioFormat) {
			return dto.MediaContent{}, fmt.Errorf("format: %w: Chat Completions cannot use structured audio format settings", types.ErrUnsupportedMedia)
		}
		if meta := media.ToFileMeta(); meta != nil {
			if source, ok := meta.Source.(*types.Base64Source); ok {
				mimeType, data := source.MimeType, source.Base64Data
				if strings.HasPrefix(data, "data:") {
					mimeType, data, _ = splitBase64DataURL(data)
				}
				format := ""
				switch mimeType {
				case "audio/wav":
					format = "wav"
				case "audio/mpeg", "audio/mp3":
					format = "mp3"
				}
				if format != "" && data != "" {
					return dto.MediaContent{
						Type:       dto.ContentTypeInputAudio,
						InputAudio: &dto.MessageInputAudio{Data: data, Format: format},
					}, nil
				}
			}
		}
	case "input_video_reference":
		return dto.MediaContent{}, fmt.Errorf("input_video_reference: %w: Chat Completions cannot replay Responses video", types.ErrUnsupportedMedia)
	}
	return dto.MediaContent{}, fmt.Errorf("%w: Chat Completions requires an image URL, inline PDF, or inline WAV or MP3", types.ErrUnsupportedMedia)
}

func PDFBase64Data(source, filename string) (string, bool) {
	if strings.HasPrefix(source, "data:") {
		mimeType, data, ok := splitBase64DataURL(source)
		if ok && mimeType == "application/pdf" {
			return data, true
		}
		return "", false
	}
	if source == "" || strings.ContainsAny(source, ":,") {
		return "", false
	}
	if strings.HasSuffix(strings.ToLower(filename), ".pdf") {
		return source, true
	}
	if len(source) >= 8 {
		var prefix [6]byte
		n, err := base64.StdEncoding.Decode(prefix[:], []byte(source[:8]))
		if err == nil && strings.HasPrefix(string(prefix[:n]), "%PDF-") {
			return source, true
		}
	}
	return "", false
}

func splitBase64DataURL(source string) (string, string, bool) {
	header, data, ok := strings.Cut(source, ",")
	if !ok || data == "" || !strings.HasPrefix(header, "data:") || !strings.HasSuffix(header, ";base64") {
		return "", "", false
	}
	return strings.ToLower(strings.TrimSuffix(strings.TrimPrefix(header, "data:"), ";base64")), data, true
}
