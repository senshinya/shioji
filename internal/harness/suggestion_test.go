package harness

import (
	"testing"

	"shioji/internal/domain"
)

func TestPromptSuggestionRequiresInteractiveRequest(t *testing.T) {
	s := domain.Session{}
	ask := TurnInput{RequestPromptSuggestion: true}
	if !ask.AllowsPromptSuggestion(s) {
		t.Fatal("ordinary turn should predict")
	}
	for _, in := range []TurnInput{
		{}, {RequestPromptSuggestion: true, Origin: domain.InputContinuation},
		{RequestPromptSuggestion: true, Origin: domain.InputAutomation},
		{RequestPromptSuggestion: true, Origin: domain.InputAgent},
		{RequestPromptSuggestion: true, Goal: &domain.GoalProgress{}},
		{RequestPromptSuggestion: true, QuestionReply: &domain.QuestionReply{}},
	} {
		if in.AllowsPromptSuggestion(s) {
			t.Fatalf("sampled ineligible input %+v", in)
		}
	}
	s.Config.Plan = true
	if ask.AllowsPromptSuggestion(s) {
		t.Fatal("sampled plan")
	}
	s.Config.Plan = false
	s.Lineage = &domain.SessionLineage{ParentSessionID: "root"}
	if ask.AllowsPromptSuggestion(s) {
		t.Fatal("sampled delegated session")
	}
}
