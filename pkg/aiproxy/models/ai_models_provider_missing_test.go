package models

import "testing"

func TestAiProviderMissing(t *testing.T) {
	if !aiProviderMissing("70ea855c-12bc-4b60-8a9c-7f09ebfe8a84", "") {
		t.Fatal("missing provider row should be marked missing")
	}
	if aiProviderMissing("provider-1", "deepseek-prod") {
		t.Fatal("existing provider should not be marked missing")
	}
	if aiProviderMissing("", "") {
		t.Fatal("empty provider id should not be marked missing")
	}
}
