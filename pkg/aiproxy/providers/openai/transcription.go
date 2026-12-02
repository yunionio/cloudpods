// Copyright 2019 Yunion
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package openai

import (
	"bytes"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"path/filepath"
	"strings"

	"yunion.io/x/onecloud/pkg/aiproxy/providerapi"
)

// TranscriptionCompat forwards OpenAI audio/transcriptions multipart requests
// unchanged aside from rewriting the model field to the upstream catalog key.
type TranscriptionCompat struct{}

// NewTranscriptionCompat returns an OpenAI-compatible transcription adapter.
func NewTranscriptionCompat() *TranscriptionCompat {
	return &TranscriptionCompat{}
}

func (p *TranscriptionCompat) BuildTranscriptionRequest(ctx *providerapi.ChatContext, multipartBody []byte, contentType string) (*providerapi.HTTPRequest, error) {
	if ctx == nil {
		return nil, fmt.Errorf("nil chat context")
	}
	ct := strings.TrimSpace(contentType)
	if ct == "" {
		return nil, fmt.Errorf("missing multipart content type")
	}
	if len(multipartBody) == 0 {
		return nil, fmt.Errorf("empty multipart body")
	}
	headers := map[string]string{
		"Authorization": "Bearer " + strings.TrimSpace(ctx.APIKey),
		"Content-Type":  ct,
	}
	return &providerapi.HTTPRequest{
		Method:  http.MethodPost,
		URL:     TranscriptionURL(ctx.BaseURL),
		Headers: headers,
		Body:    multipartBody,
	}, nil
}

// TranscriptionURL builds an OpenAI-compatible audio/transcriptions endpoint.
func TranscriptionURL(baseURL string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if strings.HasSuffix(base, "/audio/transcriptions") {
		return base
	}
	if hasAPIVersionPathSuffix(base) {
		return base + "/audio/transcriptions"
	}
	return base + "/v1/audio/transcriptions"
}

// ValidateTranscriptionForm checks that multipart form has model and file.
func ValidateTranscriptionForm(form *multipart.Form) error {
	if form == nil {
		return fmt.Errorf("missing multipart form")
	}
	model := ""
	if vals := form.Value["model"]; len(vals) > 0 {
		model = strings.TrimSpace(vals[0])
	}
	if model == "" {
		return fmt.Errorf("missing model")
	}
	files := form.File["file"]
	if len(files) == 0 || files[0] == nil {
		return fmt.Errorf("missing file")
	}
	return nil
}

// RebuildTranscriptionMultipart rewrites form fields into a new multipart body,
// replacing model with upstreamModel when non-empty. File parts keep filename
// and content-type. Other text fields (language, prompt, …) are preserved.
func RebuildTranscriptionMultipart(form *multipart.Form, upstreamModel string) ([]byte, string, error) {
	if form == nil {
		return nil, "", fmt.Errorf("missing multipart form")
	}
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)

	modelWritten := false
	writeModel := func(value string) error {
		if modelWritten {
			return nil
		}
		modelWritten = true
		return w.WriteField("model", value)
	}

	for key, values := range form.Value {
		if key == "model" {
			continue
		}
		for _, v := range values {
			if err := w.WriteField(key, v); err != nil {
				_ = w.Close()
				return nil, "", err
			}
		}
	}
	model := strings.TrimSpace(upstreamModel)
	if model == "" {
		if vals := form.Value["model"]; len(vals) > 0 {
			model = strings.TrimSpace(vals[0])
		}
	}
	if model == "" {
		_ = w.Close()
		return nil, "", fmt.Errorf("missing model")
	}
	if err := writeModel(model); err != nil {
		_ = w.Close()
		return nil, "", err
	}

	for key, headers := range form.File {
		for _, fh := range headers {
			if fh == nil {
				continue
			}
			src, err := fh.Open()
			if err != nil {
				_ = w.Close()
				return nil, "", fmt.Errorf("open form file %q: %w", key, err)
			}
			partHeader := make(textproto.MIMEHeader)
			filename := fh.Filename
			if filename == "" {
				filename = "audio" + filepath.Ext(filename)
				if filename == "audio" {
					filename = "audio.bin"
				}
			}
			partHeader.Set("Content-Disposition",
				fmt.Sprintf(`form-data; name="%s"; filename="%s"`, escapeQuotes(key), escapeQuotes(filename)))
			ct := fh.Header.Get("Content-Type")
			if ct == "" {
				ct = "application/octet-stream"
			}
			partHeader.Set("Content-Type", ct)
			part, err := w.CreatePart(partHeader)
			if err != nil {
				src.Close()
				_ = w.Close()
				return nil, "", err
			}
			if _, err := io.Copy(part, src); err != nil {
				src.Close()
				_ = w.Close()
				return nil, "", err
			}
			src.Close()
		}
	}

	if err := w.Close(); err != nil {
		return nil, "", err
	}
	return buf.Bytes(), w.FormDataContentType(), nil
}

var quoteEscaper = strings.NewReplacer("\\", "\\\\", `"`, "\\\"")

func escapeQuotes(s string) string {
	return quoteEscaper.Replace(s)
}
