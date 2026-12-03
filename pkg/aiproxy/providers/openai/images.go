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

	"yunion.io/x/jsonutils"

	"yunion.io/x/onecloud/pkg/aiproxy/providerapi"
)

// ImagesCompat forwards OpenAI images/generations and images/edits requests.
type ImagesCompat struct{}

// NewImagesCompat returns a new OpenAI-compatible images adapter.
func NewImagesCompat() *ImagesCompat {
	return &ImagesCompat{}
}

func (p *ImagesCompat) BuildImagesGenerationsRequest(ctx *providerapi.ChatContext, body *jsonutils.JSONDict) (*providerapi.HTTPRequest, error) {
	if ctx == nil {
		return nil, fmt.Errorf("nil chat context")
	}
	dup := CloneBodyWithModel(body, ctx.UpstreamModel)
	return &providerapi.HTTPRequest{
		Method:  http.MethodPost,
		URL:     ImagesGenerationsURL(ctx.BaseURL),
		Headers: BearerAuthHeaders(ctx.APIKey),
		Body:    []byte(dup.String()),
	}, nil
}

func (p *ImagesCompat) NormalizeImagesGenerationsResponse(body []byte) ([]byte, error) {
	return body, nil
}

func (p *ImagesCompat) BuildImagesEditsRequest(ctx *providerapi.ChatContext, multipartBody []byte, contentType string) (*providerapi.HTTPRequest, error) {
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
		URL:     ImagesEditsURL(ctx.BaseURL),
		Headers: headers,
		Body:    multipartBody,
	}, nil
}

// ValidateImagesEditsForm checks that multipart form has model and image.
func ValidateImagesEditsForm(form *multipart.Form) error {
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
	files := form.File["image"]
	if len(files) == 0 || files[0] == nil {
		return fmt.Errorf("missing image")
	}
	return nil
}

// RebuildImagesEditsMultipart rewrites form fields into a new multipart body,
// replacing model with upstreamModel when non-empty. File parts (image, mask, …)
// keep filename and content-type. Other text fields are preserved.
func RebuildImagesEditsMultipart(form *multipart.Form, upstreamModel string) ([]byte, string, error) {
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
				ext := filepath.Ext(filename)
				filename = key + ext
				if filename == key {
					filename = key + ".bin"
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
