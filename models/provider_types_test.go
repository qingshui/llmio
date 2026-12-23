package models

import (
	"slices"
	"testing"

	"llmio/consts"
)

func TestSplitProviderTypes(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want []string
	}{
		{"empty", "", nil},
		{"single", "openai", []string{"openai"}},
		{"multi with spaces and duplicates", " openai , anthropic,openai, openai-res , ", []string{"openai", "anthropic", "openai-res"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := SplitProviderTypes(tt.raw)
			if !slices.Equal(got, tt.want) {
				t.Fatalf("SplitProviderTypes(%q) = %v, want %v", tt.raw, got, tt.want)
			}
		})
	}
}

func TestNormalizeProviderTypes(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		want    string
		wantErr bool
	}{
		{"empty", "", "", true},
		{"only commas", " , , ", "", true},
		{"single openai", "openai", "openai", false},
		{"single gemini", "gemini", "gemini", false},
		{"multi non-gemini", " openai , anthropic, openai-res, openai ", "openai,anthropic,openai-res", false},
		{"gemini with openai rejected", "gemini,openai", "", true},
		{"openai with gemini rejected", "openai,gemini", "", true},
		{"gemini duplicated only", "gemini, gemini", "gemini", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := NormalizeProviderTypes(tt.raw)
			if (err != nil) != tt.wantErr {
				t.Fatalf("NormalizeProviderTypes(%q) err = %v, wantErr %v", tt.raw, err, tt.wantErr)
			}
			if got != tt.want {
				t.Fatalf("NormalizeProviderTypes(%q) = %q, want %q", tt.raw, got, tt.want)
			}
		})
	}
}

func TestProviderSupportsType(t *testing.T) {
	p := Provider{Type: "openai,anthropic"}
	if !p.SupportsType(consts.StyleOpenAI) {
		t.Fatal("expected openai support")
	}
	if !p.SupportsType(consts.StyleAnthropic) {
		t.Fatal("expected anthropic support")
	}
	if p.SupportsType(consts.StyleOpenAIRes) {
		t.Fatal("did not expect openai-res support")
	}
	if p.SupportsType(consts.StyleGemini) {
		t.Fatal("did not expect gemini support")
	}
}
