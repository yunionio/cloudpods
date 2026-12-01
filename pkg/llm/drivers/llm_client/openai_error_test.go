package llm_client

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestFormatLLMHTTPErrorUnsupportedModel(t *testing.T) {
	body := []byte(`{
    "error": {
        "code": "400",
        "message": "Unsupported model MiMo-V2.5"
    }
}`)
	err := formatLLMHTTPError(http.StatusBadRequest, "MiMo-V2.5", body)
	if err == nil {
		t.Fatal("expected error")
	}
	msg := err.Error()
	if !strings.Contains(msg, "模型不支持") {
		t.Fatalf("want 模型不支持, got %q", msg)
	}
	if !strings.Contains(msg, "MiMo-V2.5") {
		t.Fatalf("want model name in message, got %q", msg)
	}
	if strings.Contains(msg, "\n") {
		t.Fatalf("error should be single line, got %q", msg)
	}
}

func TestDisableThinkingMarshalsVendorToggles(t *testing.T) {
	off := false
	req := OpenAIChatRequest{
		Model:           "deepseek-chat",
		Messages:        []OpenAIChatMessage{{Role: "user", Content: "hi"}},
		MaxTokens:       4096,
		EnableThinking:  &off,
		Thinking:        &OpenAIThinkingToggle{Type: "disabled"},
		ReasoningEffort: "none",
		ChatTemplateKwargs: map[string]interface{}{
			"enable_thinking": false,
		},
	}
	b, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{
		`"enable_thinking":false`,
		`"thinking":{"type":"disabled"}`,
		`"reasoning_effort":"none"`,
		`"chat_template_kwargs"`,
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("expected %s in body, got %s", want, s)
		}
	}
}
