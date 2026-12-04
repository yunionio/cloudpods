package handlers

import (
	"testing"
	"time"

	"yunion.io/x/jsonutils"

	"yunion.io/x/onecloud/pkg/aiproxy/chatlog"
	"yunion.io/x/onecloud/pkg/aiproxy/models"
)

func TestBuildUsageEventsNewestPageIncludesEmbeddingAndRerank(t *testing.T) {
	now := time.Now()
	records := make([]chatlog.Record, 0, 52)
	for i := 0; i < 50; i++ {
		records = append(records, chatlog.Record{
			RequestID: "chat",
			Path:      "/ai/openai/v1/chat/completions",
			Timestamp: now.Add(-time.Duration(52-i) * time.Minute),
			Success:   true,
		})
	}
	records = append(records,
		chatlog.Record{
			RequestID: "embedding",
			Path:      "/ai/openai/v1/embeddings",
			Timestamp: now.Add(-time.Minute),
			Success:   true,
		},
		chatlog.Record{
			RequestID: "rerank",
			Path:      "/ai/openai/v1/rerank",
			Timestamp: now,
			Success:   true,
		},
	)

	page := buildUsageEvents(records, usageFilter{Limit: 50}, usageNames{})
	if page.Total != 52 {
		t.Fatalf("total=%d want 52", page.Total)
	}
	if len(page.Data) != 50 {
		t.Fatalf("page=%d want 50", len(page.Data))
	}
	if got := usageEventField(t, page.Data[0], "request_id"); got != "rerank" {
		t.Fatalf("first=%s want rerank", got)
	}
	if got := usageEventField(t, page.Data[0], "endpoint"); got != "/ai/openai/v1/rerank" {
		t.Fatalf("first endpoint=%s", got)
	}
	if got := usageEventField(t, page.Data[1], "request_id"); got != "embedding" {
		t.Fatalf("second=%s want embedding", got)
	}
	if got := usageEventField(t, page.Data[1], "endpoint"); got != "/ai/openai/v1/embeddings" {
		t.Fatalf("second endpoint=%s", got)
	}

	next := buildUsageEvents(records, usageFilter{Limit: 50, Offset: 50}, usageNames{})
	if next.Total != 52 {
		t.Fatalf("next total=%d want 52", next.Total)
	}
	if len(next.Data) != 2 {
		t.Fatalf("next page=%d want 2", len(next.Data))
	}
	if got := usageEventField(t, next.Data[0], "request_id"); got != "chat" {
		t.Fatalf("older page starts with %s", got)
	}
}

func TestFillAPILogFromUnresolvedUpstreamKeepsVirtualKey(t *testing.T) {
	rec := &chatlog.Record{}
	fillAPILogFromUpstream(rec, &models.ChatUpstream{
		VirtualKeyId: "vk-1",
		ProjectId:    "proj",
		DomainId:     "dom",
	})
	if rec.VirtualKey != "vk-1" || rec.ProjectID != "proj" || rec.DomainID != "dom" {
		t.Fatalf("record = %+v", rec)
	}
	if rec.AiKey != "" || rec.AiProviderId != "" || rec.Provider != "" {
		t.Fatalf("unresolved upstream should not invent provider identity: %+v", rec)
	}
}

func usageEventField(t *testing.T, obj jsonutils.JSONObject, key string) string {
	t.Helper()
	value, err := obj.GetString(key)
	if err != nil {
		t.Fatalf("get %s: %v", key, err)
	}
	return value
}
