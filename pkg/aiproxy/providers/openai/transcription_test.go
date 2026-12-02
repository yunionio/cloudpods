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

func TestTranscriptionURL(t *testing.T) {
	cases := []struct {
		base string
		want string
	}{
		{"https://api.example.com", "https://api.example.com/v1/audio/transcriptions"},
		{"https://api.example.com/v1", "https://api.example.com/v1/audio/transcriptions"},
		{"https://api.example.com/v1/audio/transcriptions", "https://api.example.com/v1/audio/transcriptions"},
		{"https://api.example.com/compatible-mode/v1", "https://api.example.com/compatible-mode/v1/audio/transcriptions"},
	}
	for _, c := range cases {
		if got := TranscriptionURL(c.base); got != c.want {
			t.Fatalf("TranscriptionURL(%q)=%q want %q", c.base, got, c.want)
		}
	}
}

func TestValidateTranscriptionForm(t *testing.T) {
	if err := ValidateTranscriptionForm(nil); err == nil {
		t.Fatal("expected error for nil form")
	}
	empty := &multipart.Form{Value: map[string][]string{}, File: map[string][]*multipart.FileHeader{}}
	if err := ValidateTranscriptionForm(empty); err == nil {
		t.Fatal("expected missing model")
	}

	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	_ = w.WriteField("model", "whisper-1")
	part, err := w.CreateFormFile("file", "sample.wav")
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	_, _ = part.Write([]byte("RIFF"))
	_ = w.Close()

	r := multipart.NewReader(&buf, w.Boundary())
	form, err := r.ReadForm(1 << 20)
	if err != nil {
		t.Fatalf("ReadForm: %v", err)
	}
	defer form.RemoveAll()
	if err := ValidateTranscriptionForm(form); err != nil {
		t.Fatalf("unexpected: %v", err)
	}
}

func TestRebuildTranscriptionMultipartRewritesModel(t *testing.T) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	_ = w.WriteField("model", "client-model")
	_ = w.WriteField("language", "zh")
	part, err := w.CreateFormFile("file", "hello.wav")
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	_, _ = io.WriteString(part, "audio-bytes")
	_ = w.Close()

	r := multipart.NewReader(&buf, w.Boundary())
	form, err := r.ReadForm(1 << 20)
	if err != nil {
		t.Fatalf("ReadForm: %v", err)
	}
	defer form.RemoveAll()

	body, ct, err := RebuildTranscriptionMultipart(form, "upstream-whisper")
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
	if got := parsed.Value["model"][0]; got != "upstream-whisper" {
		t.Fatalf("model=%q want upstream-whisper", got)
	}
	if got := parsed.Value["language"][0]; got != "zh" {
		t.Fatalf("language=%q", got)
	}
	if len(parsed.File["file"]) == 0 {
		t.Fatal("missing file part")
	}
	if parsed.File["file"][0].Filename != "hello.wav" {
		t.Fatalf("filename=%q", parsed.File["file"][0].Filename)
	}
}

func TestTranscriptionCompatBuildRequest(t *testing.T) {
	p := NewTranscriptionCompat()
	body := []byte("--bound\r\nContent-Disposition: form-data; name=\"model\"\r\n\r\nwhisper\r\n--bound--")
	req, err := p.BuildTranscriptionRequest(&providerapi.ChatContext{
		BaseURL:       "https://worker.example/v1",
		APIKey:        "sk-test",
		UpstreamModel: "upstream-stt",
	}, body, "multipart/form-data; boundary=bound")
	if err != nil {
		t.Fatalf("BuildTranscriptionRequest: %v", err)
	}
	if req.URL != "https://worker.example/v1/audio/transcriptions" {
		t.Fatalf("URL=%q", req.URL)
	}
	if !strings.Contains(req.Headers["Content-Type"], "multipart/form-data") {
		t.Fatalf("Content-Type=%q", req.Headers["Content-Type"])
	}
	if req.Headers["Authorization"] != "Bearer sk-test" {
		t.Fatalf("Authorization=%q", req.Headers["Authorization"])
	}
}
