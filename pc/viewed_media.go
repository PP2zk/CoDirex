package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"path/filepath"
	"strings"
)

type viewedFile struct {
	name, path, data string
	video            bool
}

// Only native imageView can identify a local file. Tool output may contain
// embedded bytes but never authorizes opening a URL or a path from its text.
func (i item) viewedMedia() []viewedFile {
	var parts []struct {
		Type, ImageURL, Data, MimeType string
		URL                            string `json:"image_url"`
	}
	switch i.Type {
	case "imageView":
		if i.Path == "" {
			return nil
		}
		return []viewedFile{{name: filepath.Base(i.Path), path: i.Path, video: strings.HasPrefix(linkedMIME(i.Path), "video/")}}
	case "functionCallOutput":
		if len(i.Output) == 0 || i.Output[0] != '[' || json.Unmarshal(i.Output, &parts) != nil {
			return nil
		}
	case "dynamicToolCall":
		if json.Unmarshal(i.ContentItems, &parts) != nil {
			return nil
		}
	case "mcpToolCall":
		var r struct{ Content json.RawMessage }
		if json.Unmarshal(i.Result, &r) != nil || json.Unmarshal(r.Content, &parts) != nil {
			return nil
		}
	default:
		return nil
	}
	var result []viewedFile
	for _, part := range parts {
		var data string
		switch part.Type {
		case "input_image", "inputImage":
			uri := part.URL
			if uri == "" {
				uri = part.ImageURL
			}
			prefix, body, ok := strings.Cut(uri, ",")
			if !ok || !strings.HasPrefix(prefix, "data:image/") || !strings.HasSuffix(prefix, ";base64") {
				continue
			}
			data = body
		case "image":
			if !strings.HasPrefix(part.MimeType, "image/") {
				continue
			}
			data = part.Data
		}
		if data != "" && len(data) <= base64.StdEncoding.EncodedLen(32<<20) {
			result = append(result, viewedFile{name: "Image", data: data})
		}
	}
	return result
}

func (v viewedFile) preview(ctx context.Context, thread string, limit int) (object, error) {
	if v.path != "" {
		if privateUpload(v.path) {
			client := strings.TrimPrefix(filepath.Base(filepath.Dir(v.path)), "message-")
			data, err := uploadedPhoto(thread, client, v.path)
			if err != nil {
				return nil, unavailable
			}
			if v.video {
				if len(v.name) < 3 || v.name[1] != '-' {
					return nil, unavailable
				}
				data, err = uploadedPhoto(thread, client, framePath(thread, client, int(v.name[0])-'1'))
				if err != nil {
					return nil, unavailable
				}
			}
			return previewJPEG(data, limit)
		}
		return desktopFrame(ctx, v.path, limit, v.video)
	}
	data, err := base64.StdEncoding.DecodeString(v.data)
	if err != nil {
		return nil, unavailable
	}
	return previewJPEG(data, limit)
}
