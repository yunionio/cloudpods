package handlers

import (
	"testing"
	"time"

	"yunion.io/x/jsonutils"

	"yunion.io/x/onecloud/pkg/aiproxy/chatlog"
	api "yunion.io/x/onecloud/pkg/apis/aiproxy"
)

func TestCacheHitRate(t *testing.T) {
	if got := cacheHitRate(0, 100); got != 0 {
		t.Fatalf("got %v", got)
	}
	if got := cacheHitRate(80, 100); got != 0.8 {
		t.Fatalf("got %v", got)
	}
	if got := cacheHitRate(120, 100); got != 1 {
		t.Fatalf("got %v", got)
	}
}

func TestBuildUsageOverviewCacheRate(t *testing.T) {
	now := time.Now()
	filter := usageFilter{Start: now.Add(-time.Hour), End: now, Timezone: "UTC"}
	records := []chatlog.Record{
		{PromptTokens: 100, CompletionTokens: 10, CachedTokens: 80, Success: true, Timestamp: now},
		{PromptTokens: 50, CompletionTokens: 5, CachedTokens: 0, Success: true, Timestamp: now},
	}
	overview := buildUsageOverview(records, filter, usageNames{})
	if overview.Summary.CachedTokens != 80 {
		t.Fatalf("cached=%d", overview.Summary.CachedTokens)
	}
	want := cacheHitRate(80, 150)
	if overview.Summary.CacheRate != want {
		t.Fatalf("cache_rate=%v want %v", overview.Summary.CacheRate, want)
	}
	analysis := buildUsageAnalysis(records, filter, usageNames{})
	if analysis.Summary.CacheRate != want {
		t.Fatalf("analysis cache_rate=%v", analysis.Summary.CacheRate)
	}
}

func TestBuildUsageProviderNameAndAPIKeyComposition(t *testing.T) {
	now := time.Now()
	filter := usageFilter{Start: now.Add(-time.Hour), End: now, Timezone: "UTC"}
	records := []chatlog.Record{
		{AiProviderId: "p1", Provider: "openai", VirtualKey: "vk1", ModelFinal: "gpt-4", PromptTokens: 10, CompletionTokens: 20, Success: true, Timestamp: now},
		{AiProviderId: "p2", Provider: "openai", VirtualKey: "vk1", ModelFinal: "gpt-4", PromptTokens: 5, CompletionTokens: 5, Success: true, Timestamp: now},
		{Provider: "openai", VirtualKey: "vk2", ModelFinal: "gpt-4", PromptTokens: 1, CompletionTokens: 1, Success: true, Timestamp: now},
	}
	names := usageNames{
		Providers:   map[string]string{"p1": "Prod OpenAI", "p2": "Test OpenAI"},
		VirtualKeys: map[string]string{"vk1": "key-one", "vk2": "key-two"},
	}

	overview := buildUsageOverview(records, filter, names)
	if len(overview.ServiceHealth) != 3 {
		t.Fatalf("service health got %d want 3", len(overview.ServiceHealth))
	}
	healthNames := map[string]int{}
	for _, row := range overview.ServiceHealth {
		healthNames[row.ProviderName] += row.RequestCount
		if row.Provider != "openai" {
			t.Fatalf("provider key should stay openai, got %q", row.Provider)
		}
	}
	if healthNames["Prod OpenAI"] != 1 || healthNames["Test OpenAI"] != 1 || healthNames["openai"] != 1 {
		t.Fatalf("service health names: %+v", healthNames)
	}

	if len(overview.APIKeyComposition) != 2 {
		t.Fatalf("api key composition got %d want 2", len(overview.APIKeyComposition))
	}
	byKey := map[string]int{}
	byToken := map[string]int{}
	byName := map[string]string{}
	for _, item := range overview.APIKeyComposition {
		byKey[item.ID] = item.RequestCount
		byToken[item.ID] = item.TokenCount
		byName[item.ID] = item.Name
	}
	if byName["vk1"] != "key-one" || byKey["vk1"] != 2 || byToken["vk1"] != 40 {
		t.Fatalf("vk1 composition name=%s req=%d tokens=%d", byName["vk1"], byKey["vk1"], byToken["vk1"])
	}
	if byName["vk2"] != "key-two" || byKey["vk2"] != 1 || byToken["vk2"] != 2 {
		t.Fatalf("vk2 composition name=%s req=%d tokens=%d", byName["vk2"], byKey["vk2"], byToken["vk2"])
	}

	analysis := buildUsageAnalysis(records, filter, names)
	if len(analysis.AIProviderComposition) != 3 {
		t.Fatalf("provider composition got %d want 3", len(analysis.AIProviderComposition))
	}
	byProv := map[string]string{}
	for _, item := range analysis.AIProviderComposition {
		byProv[item.ID] = item.Name
	}
	if byProv["p1"] != "Prod OpenAI" || byProv["p2"] != "Test OpenAI" || byProv["openai"] != "openai" {
		t.Fatalf("provider composition: %+v", byProv)
	}
}

func TestBuildUsageModelCompositionSeparatesProviders(t *testing.T) {
	now := time.Now()
	filter := usageFilter{Start: now.Add(-time.Hour), End: now, Timezone: "UTC"}
	records := []chatlog.Record{
		{Timestamp: now, AiProviderId: "p1", Provider: "provider-a", ModelFinal: "deepseek-v4", PromptTokens: 60, CompletionTokens: 10, Success: true},
		{Timestamp: now, AiProviderId: "p2", Provider: "provider-b", ModelFinal: "deepseek-v4", PromptTokens: 20, CompletionTokens: 5, Success: true},
	}
	names := usageNames{Providers: map[string]string{"p1": "Provider A", "p2": "Provider B"}}
	analysis := buildUsageAnalysis(records, filter, names)
	if len(analysis.ModelComposition) != 2 {
		t.Fatalf("model composition=%+v", analysis.ModelComposition)
	}
	labels := map[string]int{}
	for _, item := range analysis.ModelComposition {
		labels[item.Label] = item.TokenCount
	}
	if labels["Provider A / deepseek-v4"] != 70 || labels["Provider B / deepseek-v4"] != 25 {
		t.Fatalf("model labels=%+v", labels)
	}
	if len(analysis.AIProviderComposition) != 2 {
		t.Fatalf("providers=%+v", analysis.AIProviderComposition)
	}
	for _, provider := range analysis.AIProviderComposition {
		if len(provider.Children) != 1 || provider.Children[0].Model != "deepseek-v4" || provider.Children[0].TokenCount != provider.TokenCount {
			t.Fatalf("provider %s children=%+v", provider.ID, provider.Children)
		}
	}
}

func TestRecordProviderIDAndName(t *testing.T) {
	names := usageNames{Providers: map[string]string{"p1": "Named"}}
	withID := chatlog.Record{AiProviderId: "p1", Provider: "openai"}
	if recordProviderID(withID) != "p1" {
		t.Fatal("expected provider id")
	}
	if recordProviderName(withID, names) != "Named" {
		t.Fatal("expected resolved provider name")
	}
	legacy := chatlog.Record{Provider: "openai"}
	if recordProviderID(legacy) != "openai" {
		t.Fatal("legacy should fall back to provider key")
	}
	if recordProviderName(legacy, names) != "openai" {
		t.Fatal("legacy name should be provider key")
	}
}

func TestRecordSourceUsesPath(t *testing.T) {
	path := "/v1/chat/completions"
	rec := chatlog.Record{Path: path, Provider: "deepseek", AiKey: "ak-1"}
	if got := recordSource(rec); got != path {
		t.Fatalf("source=%q want path %q", got, path)
	}
	empty := chatlog.Record{Provider: "deepseek", AiKey: "ak-1"}
	if got := recordSource(empty); got != "" {
		t.Fatalf("empty path should not fall back to provider, got %q", got)
	}
}

func TestBuildUsageAIKeyComposition(t *testing.T) {
	now := time.Now()
	filter := usageFilter{Start: now.Add(-time.Hour), End: now, Timezone: "UTC"}
	records := []chatlog.Record{
		{AiKey: "ak-1", VirtualKey: "vk1", ModelFinal: "gpt-4", PromptTokens: 10, CompletionTokens: 20, Success: true, Timestamp: now},
		{AiKey: "ak-1", VirtualKey: "vk2", ModelFinal: "gpt-4", PromptTokens: 5, CompletionTokens: 5, Success: true, Timestamp: now},
		{AiKey: "ak-2", VirtualKey: "vk2", ModelFinal: "gpt-4", PromptTokens: 1, CompletionTokens: 1, Success: true, Timestamp: now},
	}
	names := usageNames{
		AiKeys: map[string]string{"ak-1": "deepseek-yunion-key", "ak-2": "user1-deepseek-key"},
	}
	overview := buildUsageOverview(records, filter, names)
	if len(overview.AIKeyComposition) != 2 {
		t.Fatalf("ai key composition got %d want 2", len(overview.AIKeyComposition))
	}
	byReq := map[string]int{}
	byToken := map[string]int{}
	byName := map[string]string{}
	for _, item := range overview.AIKeyComposition {
		byReq[item.ID] = item.RequestCount
		byToken[item.ID] = item.TokenCount
		byName[item.ID] = item.Name
	}
	if byName["ak-1"] != "deepseek-yunion-key" || byReq["ak-1"] != 2 || byToken["ak-1"] != 40 {
		t.Fatalf("ak-1 composition name=%s req=%d tokens=%d", byName["ak-1"], byReq["ak-1"], byToken["ak-1"])
	}
	if byName["ak-2"] != "user1-deepseek-key" || byReq["ak-2"] != 1 || byToken["ak-2"] != 2 {
		t.Fatalf("ak-2 composition name=%s req=%d tokens=%d", byName["ak-2"], byReq["ak-2"], byToken["ak-2"])
	}
}

func TestBuildUsageOverviewAnthropicCacheRateUsesTotalInput(t *testing.T) {
	now := time.Now()
	filter := usageFilter{Start: now.Add(-time.Hour), End: now, Timezone: "UTC"}
	records := []chatlog.Record{{
		Path:             "/ai/anthropic/v1/messages",
		PromptTokens:     10,
		CompletionTokens: 5,
		TotalTokens:      15,
		CacheReadTokens:  90,
		CachedTokens:     90,
		Success:          true,
		Timestamp:        now,
		ModelFinal:       "claude-haiku-5-5",
		VirtualKey:       "vk1",
		Provider:         "opencode-go",
	}}

	overview := buildUsageOverview(records, filter, usageNames{})
	if overview.Summary.InputTokens != 100 {
		t.Fatalf("input_tokens=%d want 100 (uncached + cache read)", overview.Summary.InputTokens)
	}
	if overview.Summary.CachedTokens != 90 {
		t.Fatalf("cached_tokens=%d want 90", overview.Summary.CachedTokens)
	}
	if overview.Summary.CacheRate != 0.9 {
		t.Fatalf("cache_rate=%v want 0.9", overview.Summary.CacheRate)
	}
	if overview.Summary.TokenCount != 105 {
		t.Fatalf("token_count=%d want 105", overview.Summary.TokenCount)
	}
	if overview.Usage.InputTokens != 100 || overview.Usage.TokenCount != 105 {
		t.Fatalf("overview usage=%+v", overview.Usage)
	}
	if len(overview.Series) != 1 || overview.Series[0].InputTokens != 100 || overview.Series[0].TokenCount != 105 {
		t.Fatalf("series=%+v", overview.Series)
	}
	if len(overview.APIKeyComposition) != 1 || overview.APIKeyComposition[0].InputTokens != 100 || overview.APIKeyComposition[0].TokenCount != 105 {
		t.Fatalf("api key composition=%+v", overview.APIKeyComposition)
	}

	analysis := buildUsageAnalysis(records, filter, usageNames{})
	if analysis.Summary.CacheRate != 0.9 || analysis.Summary.InputTokens != 100 {
		t.Fatalf("analysis summary=%+v", analysis.Summary)
	}
	if len(analysis.ModelComposition) != 1 || analysis.ModelComposition[0].TokenCount != 105 || analysis.ModelComposition[0].InputTokens != 100 {
		t.Fatalf("analysis model composition=%+v", analysis.ModelComposition)
	}
	if len(analysis.ModelEfficiency) != 1 || analysis.ModelEfficiency[0].TokensPerRequest != 105 {
		t.Fatalf("model efficiency=%+v", analysis.ModelEfficiency)
	}

	breakdown := buildUsageTokenBreakdown(records, filter, usageNames{}, "model")
	if len(breakdown.Buckets) != 1 || breakdown.Buckets[0].TokenCount != 105 || len(breakdown.Buckets[0].Items) != 1 || breakdown.Buckets[0].Items[0].InputTokens != 100 {
		t.Fatalf("token breakdown=%+v", breakdown)
	}
}

func TestBuildUsageOverviewCacheCreationIsNotCacheHit(t *testing.T) {
	now := time.Now()
	filter := usageFilter{Start: now.Add(-time.Hour), End: now, Timezone: "UTC"}
	records := []chatlog.Record{{
		Path:                "/ai/anthropic/v1/messages",
		PromptTokens:        10,
		CompletionTokens:    5,
		TotalTokens:         15,
		CacheCreationTokens: 90,
		CachedTokens:        90,
		Success:             true,
		Timestamp:           now,
		ModelFinal:          "claude-haiku-5-5",
	}}

	overview := buildUsageOverview(records, filter, usageNames{})
	if overview.Summary.InputTokens != 100 {
		t.Fatalf("input_tokens=%d want 100", overview.Summary.InputTokens)
	}
	if overview.Summary.CachedTokens != 0 {
		t.Fatalf("cache creation must not count as cache hit: cached_tokens=%d", overview.Summary.CachedTokens)
	}
	if overview.Summary.CacheRate != 0 {
		t.Fatalf("cache_rate=%v want 0", overview.Summary.CacheRate)
	}
	if overview.Summary.TokenCount != 105 {
		t.Fatalf("token_count=%d want 105", overview.Summary.TokenCount)
	}

	analysis := buildUsageAnalysis(records, filter, usageNames{})
	if analysis.Summary.CacheRate != 0 || analysis.Summary.CachedTokens != 0 {
		t.Fatalf("analysis summary=%+v", analysis.Summary)
	}
}

func TestRecordTotalTokensAnthropicIncludesCacheTokens(t *testing.T) {
	rec := chatlog.Record{
		Path:                "/ai/anthropic/v1/messages",
		PromptTokens:        10,
		CompletionTokens:    5,
		TotalTokens:         15,
		CacheReadTokens:     80,
		CacheCreationTokens: 10,
	}
	if got := recordTotalTokens(rec); got != 105 {
		t.Fatalf("recordTotalTokens=%d want 105", got)
	}
	openaiRec := chatlog.Record{
		Path:             "/ai/openai/v1/chat/completions",
		PromptTokens:     100,
		CompletionTokens: 5,
		TotalTokens:      105,
		CacheReadTokens:  80,
	}
	if got := recordTotalTokens(openaiRec); got != 105 {
		t.Fatalf("openai recordTotalTokens=%d want 105", got)
	}
}

func TestBuildUsageAttributionFromAttemptsAndDeletedProvider(t *testing.T) {
	now := time.Now()
	filter := usageFilter{Start: now.Add(-time.Hour), End: now, Timezone: "UTC"}
	records := []chatlog.Record{
		{
			Timestamp:      now,
			ModelRequested: "deepseek-v4.1-flash",
			Success:        false,
			Attempts: []chatlog.AttemptRecord{{
				Seq:         1,
				Stage:       "resolve",
				Outcome:     "skipped",
				ProviderId:  "p-deleted",
				ProviderKey: "opencode-go",
				ModelId:     "m1",
				ModelKey:    "deepseek-v4.1-flash",
				ErrorCode:   "provider_config_invalid",
			}},
		},
		{
			Timestamp:      now,
			ModelRequested: "opencode-test",
			Success:        false,
			Attempts: []chatlog.AttemptRecord{{
				Seq:       1,
				Stage:     "business",
				Outcome:   "failure",
				ErrorCode: "resolve_upstream",
			}},
		},
	}
	names := usageNames{
		Providers:        map[string]string{"p-deleted": "OpenCode-Go"},
		DeletedProviders: map[string]bool{"p-deleted": true},
	}
	analysis := buildUsageAnalysis(records, filter, names)
	if len(analysis.AIProviderComposition) != 2 {
		t.Fatalf("providers=%+v", analysis.AIProviderComposition)
	}
	byName := map[string]api.UsageComposition{}
	for _, item := range analysis.AIProviderComposition {
		byName[item.Name] = item
	}
	deletedRow, ok := byName["OpenCode-Go"]
	if !ok || deletedRow.Provider != "opencode-go" || !deletedRow.ProviderDeleted {
		t.Fatalf("deleted provider row=%+v", analysis.AIProviderComposition)
	}
	if len(deletedRow.Children) != 1 || deletedRow.Children[0].Label != "OpenCode-Go / deepseek-v4.1-flash" || !deletedRow.Children[0].ProviderDeleted {
		t.Fatalf("deleted provider children=%+v", deletedRow.Children)
	}
	unattributed, ok := byName[usageUnattributedProviderName]
	if !ok || unattributed.ID != usageUnattributedProviderID || unattributed.ProviderDeleted {
		t.Fatalf("unattributed row=%+v", analysis.AIProviderComposition)
	}

	if !recordMatchesFilter(records[0], usageFilter{Provider: "opencode-go"}) {
		t.Fatal("provider filter should match provider recovered from attempt")
	}
	if !recordMatchesFilter(records[1], usageFilter{Provider: usageUnattributedProviderID}) {
		t.Fatal("unattributed filter should match request without provider info")
	}

	overview := buildUsageOverview(records, filter, names)
	if len(overview.ServiceHealth) != 2 {
		t.Fatalf("service health=%+v", overview.ServiceHealth)
	}
	seenDeleted := false
	for _, row := range overview.ServiceHealth {
		if row.ProviderName == "OpenCode-Go" && row.Provider == "opencode-go" && row.ProviderDeleted {
			seenDeleted = true
		}
	}
	if !seenDeleted {
		t.Fatalf("service health missing deleted provider attribution: %+v", overview.ServiceHealth)
	}

	events := buildUsageEvents(records, filter, names)
	if events.Total != 2 {
		t.Fatalf("events=%+v", events)
	}
	fields := map[string]string{}
	for _, item := range events.Data {
		obj := item.(*jsonutils.JSONDict)
		pid, _ := obj.GetString("provider")
		pname, _ := obj.GetString("provider_name")
		fields[pid+"|"+pname] = pname
	}
	if _, ok := fields["opencode-go|OpenCode-Go"]; !ok {
		t.Fatalf("events missing attempt provider: %+v", fields)
	}
}

func TestBuildUsageAPIKeyCompositionNestedProviderModel(t *testing.T) {
	now := time.Now()
	filter := usageFilter{Start: now.Add(-time.Hour), End: now, Timezone: "UTC"}
	records := []chatlog.Record{
		{Timestamp: now, VirtualKey: "vk1", AiProviderId: "p1", Provider: "deepseek", ModelFinal: "deepseek-v4", PromptTokens: 60, CompletionTokens: 10, Success: true},
		{Timestamp: now, VirtualKey: "vk1", AiProviderId: "p2", Provider: "opencode", ModelFinal: "deepseek-v4", PromptTokens: 20, CompletionTokens: 5, Success: true},
		{Timestamp: now, VirtualKey: "vk2", AiProviderId: "p1", Provider: "deepseek", ModelFinal: "deepseek-chat", PromptTokens: 10, CompletionTokens: 5, Success: false},
	}
	names := usageNames{
		VirtualKeys: map[string]string{"vk1": "key-one", "vk2": "key-two"},
		Providers:   map[string]string{"p1": "Provider A", "p2": "Provider B"},
	}
	analysis := buildUsageAnalysis(records, filter, names)
	if len(analysis.APIKeyComposition) != 2 {
		t.Fatalf("api keys=%+v", analysis.APIKeyComposition)
	}
	byKey := map[string]api.UsageComposition{}
	for _, item := range analysis.APIKeyComposition {
		byKey[item.ID] = item
	}
	keyOne := byKey["vk1"]
	if keyOne.Name != "key-one" || keyOne.TokenCount != 95 || len(keyOne.Children) != 2 {
		t.Fatalf("vk1=%+v", keyOne)
	}
	providers := map[string]api.UsageComposition{}
	for _, child := range keyOne.Children {
		providers[child.Provider] = child
	}
	ds := providers["deepseek"]
	if ds.TokenCount != 70 || len(ds.Children) != 1 || ds.Children[0].Model != "deepseek-v4" || ds.Children[0].TokenCount != 70 {
		t.Fatalf("deepseek node=%+v", ds)
	}
	oc := providers["opencode"]
	if oc.TokenCount != 25 || len(oc.Children) != 1 || oc.Children[0].Model != "deepseek-v4" || oc.Children[0].TokenCount != 25 {
		t.Fatalf("opencode node=%+v", oc)
	}
	keyTwo := byKey["vk2"]
	if keyTwo.TokenCount != 15 || len(keyTwo.Children) != 1 || keyTwo.Children[0].Children[0].Model != "deepseek-chat" {
		t.Fatalf("vk2=%+v", keyTwo)
	}
}
