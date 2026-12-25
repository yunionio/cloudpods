package handlers

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"yunion.io/x/onecloud/pkg/aiproxy/chatlog"
	"yunion.io/x/onecloud/pkg/aiproxy/models"
)

func TestParseGeminiModelAction(t *testing.T) {
	model, action, err := parseGeminiModelAction("models/gemini-2.0-flash:streamGenerateContent")
	if err != nil {
		t.Fatal(err)
	}
	if model != "gemini-2.0-flash" || action != "streamGenerateContent" {
		t.Fatalf("model=%q action=%q", model, action)
	}
	if _, _, err := parseGeminiModelAction("gemini-2.0-flash"); err == nil {
		t.Fatal("expected error for missing action")
	}
	if _, _, err := parseGeminiModelAction(":generateContent"); err == nil {
		t.Fatal("expected error for missing model")
	}
}

func TestGeminiActionKind(t *testing.T) {
	cases := map[string]string{
		"generateContent":       models.UpstreamKindChat,
		"streamGenerateContent": models.UpstreamKindChat,
		"embedContent":          models.UpstreamKindEmbeddings,
		"batchEmbedContents":    models.UpstreamKindEmbeddings,
		"predict":               models.UpstreamKindImages,
	}
	for action, want := range cases {
		got, ok := geminiActionKind(action)
		if !ok || got != want {
			t.Fatalf("action %s kind = %q ok=%v, want %q", action, got, ok, want)
		}
	}
	if _, ok := geminiActionKind("unknownAction"); ok {
		t.Fatal("unknown action should be rejected")
	}
}

func TestBuildGeminiNativeUpstream(t *testing.T) {
	up := &models.ChatUpstream{
		BaseURL:       "https://llm.example.com/v1beta/",
		APIKey:        "provider-secret",
		UpstreamModel: "gemini-2.0-flash",
	}
	query := url.Values{}
	query.Set("alt", "sse")
	query.Set("key", "virtual-key-should-not-leak")
	req, err := buildGeminiNativeUpstream(up, "streamGenerateContent", []byte(`{"contents":[]}`), query)
	if err != nil {
		t.Fatal(err)
	}
	if req.URL != "https://llm.example.com/v1beta/models/gemini-2.0-flash:streamGenerateContent?alt=sse" {
		t.Fatalf("url = %q", req.URL)
	}
	if strings.Contains(req.URL, "virtual-key") {
		t.Fatalf("client key leaked to upstream url: %q", req.URL)
	}
	if req.Headers["x-goog-api-key"] != "provider-secret" {
		t.Fatalf("headers = %#v", req.Headers)
	}
	if string(req.Body) != `{"contents":[]}` {
		t.Fatalf("body = %s", req.Body)
	}
}

func TestGeminiStreamLogCollector(t *testing.T) {
	rec := &chatlog.Record{}
	collector := &geminiStreamLogCollector{}
	collector.Write([]byte("data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"hi\"}]}}]}\n\n"))
	collector.Write([]byte("data: {\"usageMetadata\":{\"promptTokenCount\":10,\"candidatesTokenCount\":4,\"totalTokenCount\":14,\"cachedContentTokenCount\":2}}\n\n"))
	if !collector.Finish(rec, true) {
		t.Fatal("expected sse usage to be parsed")
	}
	if rec.PromptTokens != 10 || rec.CompletionTokens != 4 || rec.TotalTokens != 14 || rec.CacheReadTokens != 2 {
		t.Fatalf("usage = %+v", rec)
	}

	rec2 := &chatlog.Record{}
	collector2 := &geminiStreamLogCollector{}
	collector2.Write([]byte(`[{"candidates":[]},{"usageMetadata":{"promptTokenCount":5,"candidatesTokenCount":3,"totalTokenCount":8}}]`))
	if !collector2.Finish(rec2, false) {
		t.Fatal("expected json array usage to be parsed")
	}
	if rec2.PromptTokens != 5 || rec2.CompletionTokens != 3 || rec2.TotalTokens != 8 {
		t.Fatalf("usage = %+v", rec2)
	}
}

func TestGeminiStreamLogCollectorMarksFirstTokenOnOutput(t *testing.T) {
	sseRec := &chatlog.Record{Stream: true, Timestamp: time.Now().Add(-30 * time.Millisecond)}
	sse := &geminiStreamLogCollector{}
	sse.Write([]byte("data: {\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"\"}]}}]}\n\n"))
	sse.MarkFirstToken(sseRec, true)
	if sseRec.TTFTMs != 0 {
		t.Fatalf("empty sse chunk should not mark ttft: %d", sseRec.TTFTMs)
	}
	// Split the content event across writes to verify incremental parsing.
	sse.Write([]byte("data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"he"))
	sse.MarkFirstToken(sseRec, true)
	if sseRec.TTFTMs != 0 {
		t.Fatalf("partial sse chunk should not mark ttft: %d", sseRec.TTFTMs)
	}
	sse.Write([]byte("llo\"}]}}]}\n\n"))
	sse.MarkFirstToken(sseRec, true)
	if sseRec.TTFTMs <= 0 {
		t.Fatal("content sse chunk should mark ttft")
	}

	jsonRec := &chatlog.Record{Stream: true, Timestamp: time.Now().Add(-30 * time.Millisecond)}
	jsonStream := &geminiStreamLogCollector{}
	jsonStream.Write([]byte(`[{"candidates":[{"content":{"parts":[{"text":""}]}}]},`))
	jsonStream.MarkFirstToken(jsonRec, false)
	if jsonRec.TTFTMs != 0 {
		t.Fatalf("empty json chunk should not mark ttft: %d", jsonRec.TTFTMs)
	}
	jsonStream.Write([]byte(`{"candidates":[{"content":{"parts":[{"text":"`))
	jsonStream.MarkFirstToken(jsonRec, false)
	if jsonRec.TTFTMs != 0 {
		t.Fatalf("partial json object should not mark ttft: %d", jsonRec.TTFTMs)
	}
	jsonStream.Write([]byte(`world"}]}}]}]`))
	jsonStream.MarkFirstToken(jsonRec, false)
	if jsonRec.TTFTMs <= 0 {
		t.Fatal("content json object should mark ttft")
	}
}
