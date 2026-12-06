package codex

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"shioji/internal/domain"
	"shioji/internal/harness"
)

func TestCodexAPIModelsParseContextWindowAndIgnoreDirtyValues(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{
			"data": [
				{"id": "gemini-4-neon", "max_input_tokens": 1048576, "max_tokens": 262144},
				{"id": "qwen-dirty", "context_length": 8192, "max_tokens": 8192},
				{"id": "output-only", "max_output_tokens": 65536}
			],
			"models": [
				{"slug": "custom-slug", "display_name": "Custom", "context_window": 256000}
			]
		}`)
	}))
	defer server.Close()

	models, err := fetchAPIModels(context.Background(), server.URL, http.Header{"Authorization": {"Bearer fixture"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]domain.Model{}
	for _, m := range models {
		byID[m.ID] = m
	}
	if byID["gemini-4-neon"].ContextWindow != 1_048_576 {
		t.Fatalf("gemini-4-neon ContextWindow = %d, want 1048576", byID["gemini-4-neon"].ContextWindow)
	}
	if byID["qwen-dirty"].ContextWindow != 0 {
		t.Fatalf("qwen-dirty ContextWindow = %d, want 0", byID["qwen-dirty"].ContextWindow)
	}
	if byID["output-only"].ContextWindow != 0 {
		t.Fatalf("output-only ContextWindow = %d, want 0", byID["output-only"].ContextWindow)
	}
	if byID["custom-slug"].ContextWindow != 256_000 {
		t.Fatalf("custom-slug ContextWindow = %d, want 256000", byID["custom-slug"].ContextWindow)
	}
}

func TestCodexExecutionConfigInjectsModelContextWindowPerModel(t *testing.T) {
	home := t.TempDir()
	r := &Runtime{
		effortHome: home,
		done:       make(chan struct{}),
		ready: domain.Readiness{
			State: domain.RuntimeReady,
			Models: []domain.Model{
				{ID: "gemini-4-neon", Default: true, ContextWindow: 1_048_576},
				{ID: "deepseek-r1", ContextWindow: 0},
			},
		},
	}

	// Gateway-detected 1M for gemini-4-neon.
	cfg, ctxWin, err := r.executionConfig(context.Background(), domain.Session{
		Config: domain.RunConfig{Model: "gemini-4-neon"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if ctxWin != 1_048_576 || cfg["model_context_window"] != int64(1_048_576) {
		t.Fatalf("gemini-4-neon executionConfig = (%v, %d), want 1048576", cfg, ctxWin)
	}

	// Undeclared deepseek-r1 leaves model_context_window omitted.
	cfg, ctxWin, err = r.executionConfig(context.Background(), domain.Session{
		Config: domain.RunConfig{Model: "deepseek-r1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if ctxWin != 0 || cfg != nil {
		t.Fatalf("undeclared model executionConfig = (%v, %d), want (nil, 0)", cfg, ctxWin)
	}

	// Manual override for deepseek-r1 isolates it to 128K without touching gemini-4-neon.
	if err := os.WriteFile(filepath.Join(home, harness.ProfileContextWindowsFile), []byte(`{"deepseek-r1":128000}`), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, ctxWin, err = r.executionConfig(context.Background(), domain.Session{
		Config: domain.RunConfig{Model: "deepseek-r1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if ctxWin != 128_000 || cfg["model_context_window"] != int64(128_000) {
		t.Fatalf("overridden deepseek-r1 executionConfig = (%v, %d), want 128000", cfg, ctxWin)
	}

	// Reload check detects drift when effective window changes for a launched runtime.
	r.recordLaunchedContextWindow(1_048_576)
	if r.needsConfigReload(domain.RunConfig{Model: "gemini-4-neon"}) {
		t.Fatal("unchanged model should not trigger reload")
	}
	if !r.needsConfigReload(domain.RunConfig{Model: "deepseek-r1"}) {
		t.Fatal("switching to model with different context window should trigger idle reload")
	}
}
