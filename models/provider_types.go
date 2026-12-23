package models

import (
	"errors"
	"slices"
	"strings"

	"llmio/consts"
)

// SplitProviderTypes parses a comma-separated provider type string into
// trimmed, deduplicated tokens while preserving order.
func SplitProviderTypes(raw string) []string {
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	result := make([]string, 0, len(parts))
	for _, part := range parts {
		t := strings.TrimSpace(part)
		if t == "" || slices.Contains(result, t) {
			continue
		}
		result = append(result, t)
	}
	return result
}

// NormalizeProviderTypes validates and normalizes a comma-separated provider
// type string. Gemini cannot be combined with any other provider type.
func NormalizeProviderTypes(raw string) (string, error) {
	types := SplitProviderTypes(raw)
	if len(types) == 0 {
		return "", errors.New("provider type cannot be empty")
	}
	if len(types) > 1 && slices.Contains(types, consts.StyleGemini) {
		return "", errors.New("gemini provider type cannot be combined with other types")
	}
	return strings.Join(types, ","), nil
}

// ProviderSupportsType reports whether raw (single or comma-separated types)
// includes style as an exact token.
func ProviderSupportsType(raw, style string) bool {
	s := strings.TrimSpace(style)
	if s == "" {
		return false
	}
	return slices.Contains(SplitProviderTypes(raw), s)
}

// ProviderTypeWhere returns a SQLite/MySQL-portable WHERE clause and arguments
// matching providers whose comma-separated type column contains style.
func ProviderTypeWhere(style string) (string, []any) {
	s := strings.TrimSpace(style)
	return "(type = ? OR type LIKE ? OR type LIKE ? OR type LIKE ?)",
		[]any{s, s + ",%", "%," + s, "%," + s + ",%"}
}

// Types returns the provider's supported API types.
func (p Provider) Types() []string {
	return SplitProviderTypes(p.Type)
}

// SupportsType reports whether the provider supports the given API style.
func (p Provider) SupportsType(style string) bool {
	return ProviderSupportsType(p.Type, style)
}
