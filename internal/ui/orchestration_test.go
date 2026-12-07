package ui

import (
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
)

func TestOrchestrationTranscriptCardsAndInspectorRender(t *testing.T) {
	m := app.NewModel()
	m.Connected = true
	m.ActiveConnection = "local"
	m.Snapshot.DeviceID = "mac-studio"
	m.Snapshot.Workspaces = []domain.Workspace{{
		ID:       "ws-1",
		DeviceID: "mac-studio",
		Name:     "shioji-server",
		Folders:  []string{"/tmp/shioji-server"},
	}}
	sess := domain.Session{
		ID:          "ses-parent",
		WorkspaceID: "ws-1",
		Title:       "重构认证链路",
		HarnessID:   "claude",
		Status:      domain.ExecutionCompleted,
	}
	m.Snapshot.Sessions = []domain.Session{sess}
	m.WorkspaceID = "ws-1"
	m.SessionID = "ses-parent"
	m.Inspectors["ses-parent"] = true
	m.InspectorLayout = app.InspectorLayout{
		Groups: []app.InspectorGroup{{Views: []string{"changes", "agents"}, Selected: "agents"}},
	}

	children := []domain.DelegatedChild{
		{
			ID:              "ch-1",
			ParentSessionID: "ses-parent",
			DeviceID:        "mac-studio",
			WorkspaceID:     "ws-1",
			SessionID:       "ses-c1",
			Title:           "实现 JWT 刷新",
			HarnessID:       "codex",
			Branch:          "shioji/wt-auth-c1",
			Isolation:       domain.IsolationWorktree,
			State:           domain.DelegatedStateCompleted,
		},
		{
			ID:              "ch-2",
			ParentSessionID: "ses-parent",
			DeviceID:        "mac-mini",
			DeviceName:      "Mac mini",
			Remote:          true,
			WorkspaceID:     "shioji-web",
			SessionID:       "ses-c2",
			Title:           "前端 E2E 快照",
			HarnessID:       "antigravity",
			State:           domain.DelegatedStateApproval,
		},
		{
			ID:              "ch-3",
			ParentSessionID: "ses-parent",
			DeviceID:        "mac-studio",
			WorkspaceID:     "ws-1",
			SessionID:       "ses-c3",
			Title:           "并发压测",
			HarnessID:       "codex",
			CircuitBroken:   true,
			State:           domain.DelegatedStateCircuitBroken,
		},
	}
	m.Details["ses-parent"] = domain.SessionDetail{
		Session:           sess,
		HistoryLoaded:     true,
		DelegatedChildren: children,
		Items: []domain.Item{
			{
				ID:              "it-del-1",
				Kind:            "delegation_group",
				Order:           1,
				Final:           true,
				DelegationGroup: &domain.DelegationGroup{Children: children},
			},
			{
				ID:    "it-rep-1",
				Kind:  "delegation_batch_report",
				Order: 2,
				Final: true,
				DelegationReport: &domain.DelegationBatchReport{
					CoalesceWindowMS: 2000,
					Events: []domain.DelegationReportEntry{{
						ChildSessionID: "ses-c1",
						Title:          "实现 JWT 刷新",
						State:          "completed",
						Summary:        "24 项单测通过",
					}},
				},
			},
		},
	}

	c := app.NewController("")
	tester := n.NewTester(New(m, c, "").View, 1280, 900)
	tester.Advance(time.Second)

	for _, want := range []string{
		"已委派 3 个受管子会话",
		"已合批接收 1 个子会话汇报",
		"24 项单测通过",
		"受管编排子会话（3）",
		"清理已完成 (1)",
		"实现 JWT 刷新",
		"前端 E2E 快照",
		"未连接目标设备 · 仅展示只读摘要（零越权代理）",
		"重试",
		"合并",
		"提升独立",
	} {
		if !tester.HasText(want) {
			t.Fatalf("expected orchestration UI to render %q", want)
		}
	}

	// Switch to a delegated child session and verify the back-to-parent bar renders.
	childSess := domain.Session{
		ID:          "ses-c1",
		WorkspaceID: "ws-1",
		Title:       "实现 JWT 刷新",
		HarnessID:   "codex",
		Status:      domain.ExecutionRunning,
		Lineage:     &domain.SessionLineage{ParentSessionID: "ses-parent", RootSessionID: "ses-parent", Depth: 1},
	}
	m.Snapshot.Sessions = append(m.Snapshot.Sessions, childSess)
	m.Details["ses-c1"] = domain.SessionDetail{
		Session:       childSess,
		HistoryLoaded: true,
		Items: []domain.Item{{
			ID:    "it-c1",
			Kind:  "assistant",
			Text:  "正在实现 RefreshToken 轮换。",
			Order: 1,
			Final: true,
		}},
	}
	m.SessionID = "ses-c1"
	childTester := n.NewTester(New(m, c, "").View, 1280, 900)
	childTester.Advance(time.Second)
	if !childTester.HasText("返回父会话") {
		t.Fatal("expected delegated child view to render 返回父会话 bar")
	}
}

func TestOrderDelegatedChildrenFreezesOnHover(t *testing.T) {
	items := []domain.DelegatedChild{
		{ID: "done", State: domain.DelegatedStateCompleted},
		{ID: "run", State: domain.DelegatedStateRunning},
		{ID: "ap", State: domain.DelegatedStateApproval},
	}
	sorted, ids := orderDelegatedChildren(items, nil, false)
	if sorted[0].ID != "ap" || sorted[1].ID != "run" || sorted[2].ID != "done" {
		t.Fatalf("expected priority order ap > run > done, got %v", ids)
	}
	// Now "done" transitions to approval while pointer is hovering -> order MUST stay frozen!
	items[0].State = domain.DelegatedStateApproval
	frozen, _ := orderDelegatedChildren(items, ids, true)
	if frozen[0].ID != "ap" || frozen[1].ID != "run" || frozen[2].ID != "done" {
		t.Fatalf("expected order frozen during hover, got %v, %v, %v", frozen[0].ID, frozen[1].ID, frozen[2].ID)
	}
}
