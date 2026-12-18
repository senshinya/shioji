package antigravity

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"shioji/internal/domain"
	"shioji/internal/harness"
)

func TestGoalAdvertisementWithoutMCP(t *testing.T) {
	a, log := fixtureAdapter(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	dir := t.TempDir()
	probe := func(refresh, want bool) {
		t.Helper()
		r, err := a.Start(ctx, harness.StartOptions{CatalogOnly: true, CatalogDirectory: dir, RefreshCatalog: refresh})
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close(ctx)
		if caps := r.Readiness().Capabilities; caps.Goals != want || caps.WorkerGoals != want || !caps.Compact {
			t.Fatalf("goal=%v compact=%v, want goal=%v and compact", caps.Goals, caps.Compact, want)
		}
	}
	probe(true, false)
	if err := os.WriteFile(log+".goal", nil, 0600); err != nil {
		t.Fatal(err)
	}
	probe(true, true)
	probe(false, true)
}

func TestGoalUsesOnePromptAndWaitsForItsResult(t *testing.T) {
	for _, objective := range []string{"核对全部测试", "hold", "fail", "legacy"} {
		t.Run(objective, func(t *testing.T) {
			a, log := fixtureAdapter(t)
			native := objective != "legacy"
			wantPrompt := "/goal " + objective
			if native {
				if err := os.WriteFile(log+".goal", nil, 0600); err != nil {
					t.Fatal(err)
				}
			} else {
				wantPrompt = "legacy report prompt"
			}
			if objective == "hold" || !native {
				if err := os.WriteFile(log+".mcp", nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			events := make(chan domain.Event, 16)
			r, err := a.Start(ctx, harness.StartOptions{OnEvent: func(e domain.Event) error { events <- e; return nil }})
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close(ctx)
			s := domain.Session{ID: "s", Context: domain.LaunchContext{CWD: t.TempDir()}, Config: domain.RunConfig{Model: "gemini-fixture", Permission: "default"}}
			if objective == "hold" {
				s.ThreadID = "native-session"
				err = r.Resume(ctx, s)
			} else {
				s.ThreadID, err = r.Create(ctx, s)
			}
			if err != nil {
				t.Fatal(err)
			}
			if !r.Readiness().Capabilities.Goals {
				t.Fatal("bound session lost /goal")
			}
			if _, err := r.Submit(ctx, s, "raw", harness.TurnInput{Text: "/goal " + objective}); err == nil {
				t.Fatal("untyped goal accepted")
			}
			input := harness.TurnInput{Goal: &domain.GoalProgress{GoalID: "goal", RunID: "run"}, Objective: objective}
			turn, err := r.Submit(ctx, s, "run", input)
			if err != nil || !hasMethod(log, wantPrompt) {
				t.Fatalf("goal not dispatched: %v", err)
			}
			want := domain.ExecutionCompleted
			switch objective {
			case "hold":
				want = domain.ExecutionInterrupted
				if err := r.Steer(ctx, s, turn, "steer", input); err == nil {
					t.Fatal("goal accepted as steering input")
				}
				if err := r.(*runtime).recordGoalReport("", "continue"); err == nil {
					t.Fatal("native goal accepted a worker continuation report")
				}
				if err := r.Interrupt(ctx, s, turn); err != nil {
					t.Fatal(err)
				}
			case "fail":
				want = domain.ExecutionFailed
			}
			for {
				select {
				case <-ctx.Done():
					t.Fatal("goal did not settle")
				case e := <-events:
					if e.Turn == nil || e.Turn.Status.Active() {
						continue
					}
					if e.Turn.ID != turn || e.Turn.Status != want || e.GoalProgress == nil || e.GoalProgress.RunID != "run" || e.GoalProgress.Outcome != "" || e.GoalProgress.Ended != (native && want == domain.ExecutionCompleted) {
						t.Fatalf("unexpected goal result %+v %+v", e.Turn, e.GoalProgress)
					}
					data, err := os.ReadFile(log)
					if err != nil || strings.Count(string(data), "session/prompt\n") != 1 {
						t.Fatalf("expected exactly one prompt: %s, %v", data, err)
					}
					return
				}
			}
		})
	}
}

func TestGoalCommandRecheckedAtHandoff(t *testing.T) {
	a, log := fixtureAdapter(t)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	client, err := a.Start(ctx, harness.StartOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close(ctx)
	r := client.(*runtime)
	s := domain.Session{ID: "s", Context: domain.LaunchContext{CWD: t.TempDir()}, Config: domain.RunConfig{Model: "gemini-fixture", Permission: "default"}}
	s.ThreadID, err = r.Create(ctx, s)
	if err != nil {
		t.Fatal(err)
	}
	offer := func(id, name string) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.observeCommands(id, []struct{ Name string }{{name}})
	}
	offer("foreign", "goal")
	input := harness.TurnInput{Goal: &domain.GoalProgress{GoalID: "goal", RunID: "run"}, Objective: "verify"}
	if _, err := r.Submit(ctx, s, "run", input); err == nil {
		t.Fatal("foreign command enabled goal")
	}
	offer(s.ThreadID, "/goal")
	claimed := false
	_, _, err = r.SubmitDeferred(ctx, s, "run", input, func() error {
		claimed = true
		offer(s.ThreadID, "compact")
		return nil
	})
	if !claimed || err == nil || r.Readiness().Capabilities.Goals || hasMethod(log, "session/prompt") {
		t.Fatalf("goal sent after withdrawal: claimed=%v err=%v", claimed, err)
	}
}
