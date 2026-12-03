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
	"io"
	"mime"
	"mime/multipart"
	"strings"
	"testing"

	"yunion.io/x/onecloud/pkg/aiproxy/providerapi"
)

func TestImagesEditsURL(t *testing.T) {
	cases := []struct {
		base string
		want string
	}{
		{"https://api.example.com", "https://api.example.com/v1/images/edits"},
		{"https://api.example.com/v1", "https://api.example.com/v1/images/edits"},
		{"https://api.example.com/v1/images/edits", "https://api.example.com/v1/images/edits"},
		{"https://api.example.com/compatible-mode/v1", "https://api.example.com/compatible-mode/v1/images/edits"},
	}
	for _, c := range cases {
		if got := ImagesEditsURL(c.base); got != c.want {
			t.Fatalf("ImagesEditsURL(%q)=%q want %q", c.base, got, c.want)
		}
	}
}

func TestValidateImagesEditsForm(t *testing.T) {
	if err := ValidateImagesEditsForm(nil); err == nil {
		t.Fatal("expected error for nil form")
	}
	empty := &multipart.Form{Value: map[string][]string{}, File: map[string][]*multipart.FileHeader{}}
	if err := ValidateImagesEditsForm(empty); err == nil {
		t.Fatal("expected missing model")
	}

	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	_ = w.WriteField("model", "edit-model")
	part, err := w.CreateFormFile("image", "source.png")
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	_, _ = part.Write([]byte("PNG"))
	_ = w.Close()

	r := multipart.NewReader(&buf, w.Boundary())
	form, err := r.ReadForm(1 << 20)
	if err != nil {
		t.Fatalf("ReadForm: %v", err)
	}
	defer form.RemoveAll()
	if err := ValidateImagesEditsForm(form); err != nil {
		t.Fatalf("unexpected: %v", err)
	}
}

func TestRebuildImagesEditsMultipartRewritesModel(t *testing.T) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	_ = w.WriteField("model", "client-model")
	_ = w.WriteField("prompt", "make it sunny")
	_ = w.WriteField("size", "1024x1024")
	imgPart, err := w.CreateFormFile("image", "photo.png")
	if err != nil {
		t.Fatalf("CreateFormFile image: %v", err)
	}
	_, _ = io.WriteString(imgPart, "image-bytes")
	maskPart, err := w.CreateFormFile("mask", "mask.png")
	if err != nil {
		t.Fatalf("CreateFormFile mask: %v", err)
	}
	_, _ = io.WriteString(maskPart, "mask-bytes")
	_ = w.Close()

	r := multipart.NewReader(&buf, w.Boundary())
	form, err := r.ReadForm(1 << 20)
	if err != nil {
		t.Fatalf("ReadForm: %v", err)
	}
	defer form.RemoveAll()

	body, ct, err := RebuildImagesEditsMultipart(form, "upstream-edit")
	if err != nil {
		t.Fatalf("Rebuild: %v", err)
	}
	_, params, err := mime.ParseMediaType(ct)
	if err != nil {
		t.Fatalf("ParseMediaType: %v", err)
	}
	mr := multipart.NewReader(bytes.NewReader(body), params["boundary"])
	parsed, err := mr.ReadForm(1 << 20)
	if err != nil {
		t.Fatalf("re-read form: %v", err)
	}
	defer parsed.RemoveAll()
	if got := parsed.Value["model"][0]; got != "upstream-edit" {
		t.Fatalf("model=%q want upstream-edit", got)
	}
	if got := parsed.Value["prompt"][0]; got != "make it sunny" {
		t.Fatalf("prompt=%q", got)
	}
	if len(parsed.File["image"]) == 0 || parsed.File["image"][0].Filename != "photo.png" {
		t.Fatalf("image part missing: %#v", parsed.File["image"])
	}
	if len(parsed.File["mask"]) == 0 || parsed.File["mask"][0].Filename != "mask.png" {
		t.Fatalf("mask part missing: %#v", parsed.File["mask"])
	}
}

func TestImagesCompatBuildEditsRequest(t *testing.T) {
	p := NewImagesCompat()
	body := []byte("--bound\r\nContent-Disposition: form-data; name=\"model\"\r\n\r\nedit\r\n--bound--")
	req, err := p.BuildImagesEditsRequest(&providerapi.ChatContext{
		BaseURL:       "https://worker.example/v1",
		APIKey:        "sk-test",
		UpstreamModel: "upstream-edit",
	}, body, "multipart/form-data; boundary=bound")
	if err != nil {
		t.Fatalf("BuildImagesEditsRequest: %v", err)
	}
	if req.URL != "https://worker.example/v1/images/edits" {
		t.Fatalf("URL=%q", req.URL)
	}
	if !strings.Contains(req.Headers["Content-Type"], "multipart/form-data") {
		t.Fatalf("Content-Type=%q", req.Headers["Content-Type"])
	}
	if req.Headers["Authorization"] != "Bearer sk-test" {
		t.Fatalf("Authorization=%q", req.Headers["Authorization"])
	}
}
