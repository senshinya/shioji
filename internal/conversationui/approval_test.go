package conversationui

import (
	"slices"
	"testing"

	"shioji/internal/domain"
)

func TestApprovalChoicesUseOnlyAdvertisedStop(t *testing.T) {
	r := domain.PendingRequest{ID: "req", Kind: "approval", AllowOnce: "yes", Choices: []domain.RequestChoice{{ID: "no", Label: "拒绝"}, {ID: "yes", Label: "允许"}}}
	check := func(want ...string) {
		t.Helper()
		before := slices.Clone(r.Choices)
		var labels []string
		for _, c := range ApprovalChoices(r) {
			labels = append(labels, c.Label)
		}
		if !slices.Equal(labels, want) || !slices.Equal(before, r.Choices) {
			t.Fatalf("choices %v, expected %v without modifying request", labels, want)
		}
	}
	check("允许", "本会话允许", "拒绝")
	r.DenyAndStop = "cancel"
	check("允许", "本会话允许", "拒绝", "拒绝并停止")
	r.Choices = append([]domain.RequestChoice{{ID: "cancel", Label: "取消"}}, r.Choices...)
	check("允许", "本会话允许", "拒绝", "拒绝并停止")
	r.Choices = append(r.Choices, domain.RequestChoice{ID: "scope", Label: "本会话允许此操作"})
	check("允许", "本会话允许", "拒绝", "本会话允许此操作", "拒绝并停止")
	r.Kind = "form"
	check("取消", "拒绝", "允许", "本会话允许此操作")
}
