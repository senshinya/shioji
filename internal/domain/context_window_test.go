package domain

import "testing"

func TestValidContextWindowBounds(t *testing.T) {
	cases := []struct {
		tokens int64
		want   bool
	}{
		{-1, false},
		{0, false},
		{8192, false},
		{31_999, false},
		{32_000, true},
		{128_000, true},
		{200_000, true},
		{1_000_000, true},
		{1_048_576, true},
		{2_000_000, true},
		{2_000_001, false},
	}
	for _, tc := range cases {
		if got := ValidContextWindow(tc.tokens); got != tc.want {
			t.Errorf("ValidContextWindow(%d) = %v, want %v", tc.tokens, got, tc.want)
		}
	}
}

func TestParseAndFormatContextWindow(t *testing.T) {
	valid := []struct {
		raw  string
		want int64
	}{
		{"", 0},
		{"   ", 0},
		{"32000", 32_000},
		{"200,000", 200_000},
		{"1_048_576", 1_048_576},
		{"128K", 128_000},
		{"256k", 256_000},
		{"1M", 1_000_000},
		{"1.5m", 1_500_000},
		{"2M", 2_000_000},
	}
	for _, tc := range valid {
		got, err := ParseContextWindow(tc.raw)
		if err != nil || got != tc.want {
			t.Errorf("ParseContextWindow(%q) = (%d, %v), want (%d, nil)", tc.raw, got, err, tc.want)
		}
	}

	invalid := []string{"8192", "31999", "2000001", "5M", "-100000", "abc", "M", "K"}
	for _, raw := range invalid {
		if got, err := ParseContextWindow(raw); err == nil {
			t.Errorf("ParseContextWindow(%q) unexpectedly succeeded with %d", raw, got)
		}
	}

	formats := []struct {
		tokens int64
		want   string
	}{
		{0, ""},
		{8192, ""},
		{128_000, "128K"},
		{200_000, "200K"},
		{1_000_000, "1M"},
		{1_048_576, "1.05M"},
		{2_000_000, "2M"},
	}
	for _, tc := range formats {
		if got := FormatContextWindow(tc.tokens); got != tc.want {
			t.Errorf("FormatContextWindow(%d) = %q, want %q", tc.tokens, got, tc.want)
		}
	}
}

func TestEffectiveContextWindow(t *testing.T) {
	models := []Model{
		{ID: "a", ContextWindow: 128_000},
		{ID: "b", Default: true, ContextWindow: 1_048_576},
		{ID: "dirty", ContextWindow: 4096},
	}
	if got := EffectiveContextWindow(models, "a"); got != 128_000 {
		t.Fatalf("model a = %d, want 128000", got)
	}
	if got := EffectiveContextWindow(models, ""); got != 1_048_576 {
		t.Fatalf("default model = %d, want 1048576", got)
	}
	if got := EffectiveContextWindow(models, "dirty"); got != 0 {
		t.Fatalf("dirty model = %d, want 0", got)
	}
	if got := EffectiveContextWindow(models, "missing"); got != 0 {
		t.Fatalf("missing model = %d, want 0", got)
	}
}
