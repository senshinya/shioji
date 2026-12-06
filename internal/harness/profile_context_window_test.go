package harness

import (
	"os"
	"path/filepath"
	"testing"

	"shioji/internal/domain"
)

func TestProfileContextWindowsApplyAndRestore(t *testing.T) {
	home := t.TempDir()
	base := domain.Readiness{
		Models: []domain.Model{
			{ID: "gemini-4-neon", ContextWindow: 1_048_576},
			{ID: "deepseek-r1", ContextWindow: 0},
		},
	}

	// No file on disk leaves discovered values intact.
	got := ApplyProfileContextWindows(home, base)
	if got.Models[0].ContextWindow != 1_048_576 || got.Models[1].ContextWindow != 0 {
		t.Fatalf("unexpected change without override file: %+v", got.Models)
	}

	// Valid overrides replace discovered values; out-of-range values are ignored.
	path := filepath.Join(home, ProfileContextWindowsFile)
	if err := os.WriteFile(path, []byte(`{"gemini-4-neon":200000,"deepseek-r1":128000,"bad":4096}`), 0600); err != nil {
		t.Fatal(err)
	}
	got = ApplyProfileContextWindows(home, base)
	if got.Models[0].ContextWindow != 200_000 || got.Models[1].ContextWindow != 128_000 {
		t.Fatalf("overrides not applied: %+v", got.Models)
	}
	// Original readiness slice must remain untouched so removing override restores discovery.
	if base.Models[0].ContextWindow != 1_048_576 {
		t.Fatalf("base readiness was mutated: %+v", base.Models)
	}

	// Removing override restores automatic discovery.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	got = ApplyProfileContextWindows(home, base)
	if got.Models[0].ContextWindow != 1_048_576 || got.Models[1].ContextWindow != 0 {
		t.Fatalf("automatic discovery not restored: %+v", got.Models)
	}

	// Group-readable file is rejected for safety.
	if err := os.WriteFile(path, []byte(`{"deepseek-r1":128000}`), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadProfileContextWindows(home); err == nil {
		t.Fatal("expected group-readable context window file to be rejected")
	}
}
