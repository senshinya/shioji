package worker_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func TestWorkerOrchestrationOverProtocolRPC(t *testing.T) {
	_, client, _ := startServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	// 1. Default policy and peer pairing save
	pol, err := client.OrchestrationPolicy(ctx)
	if err != nil || pol.MaxDepth != 2 || pol.MaxFanout != 6 || pol.CircuitBreakerLimit != 3 {
		t.Fatalf("unexpected default policy: %+v err=%v", pol, err)
	}
	pol.CoalesceQuietMS = 200
	pol.CoalesceMaxMS = 600
	pol.Peers = []domain.OrchestrationPeerGrant{{
		DeviceID:          "mac-mini",
		Name:              "Mac mini",
		Address:           "mac-mini.ts.net",
		Transport:         "tailnet",
		AllowedWorkspaces: []string{"shioji-web"},
		Enabled:           true,
	}}
	savedPol, err := client.SaveOrchestrationPolicy(ctx, pol)
	if err != nil || savedPol.Revision != 1 || len(savedPol.Peers) != 1 {
		t.Fatalf("save policy failed: %+v err=%v", savedPol, err)
	}

	// 2. orch_devices lists local + paired Mac mini
	devs, err := client.OrchestrationDevices(ctx, "")
	if err != nil || len(devs) != 2 || !devs[0].Local || devs[1].DeviceID != "mac-mini" {
		t.Fatalf("unexpected devices: %+v err=%v", devs, err)
	}

	// 3. orch_runtimes lists local ready harness
	rts, err := client.OrchestrationRuntimes(ctx, "", "")
	if err != nil || len(rts) == 0 {
		t.Fatalf("expected local runtimes, got %+v err=%v", rts, err)
	}

	// 4. Create workspace + parent session
	repo := t.TempDir()
	var ws domain.Workspace
	if err := client.Call(ctx, "workspace.create", protocol.WorkspaceInput{Name: "shioji-server", Folders: []string{repo}}, &ws); err != nil {
		t.Fatalf("create workspace: %v", err)
	}
	var op domain.Operation
	if err := client.Call(ctx, "session.submit", protocol.SubmissionInput{
		Submission: domain.Submission{
			OperationID: "op-orch-parent",
			WorkspaceID: ws.ID,
			HarnessID:   "codex",
			Text:        "coordinate work",
			Config:      domain.RunConfig{Model: rts[0].DefaultModel, Permission: "default"},
		},
	}, &op); err != nil {
		t.Fatalf("submit parent: %v", err)
	}
	parentID := op.SessionID

	// 5. Permission escalation rejected (default -> yolo)
	if _, err := client.OrchestrationDelegate(ctx, domain.OrchestrationDelegateInput{
		ClientOperationID: "op-bad-perm",
		ParentSessionID:   parentID,
		Title:             "Unsafe",
		HarnessID:         "codex",
		Permission:        "yolo",
		Prompt:            "nope",
	}); err == nil || !strings.Contains(err.Error(), "permission_escalation_denied") {
		t.Fatalf("expected permission_escalation_denied, got %v", err)
	}

	// A configured peer alone cannot accept work.
	remIn := domain.OrchestrationDelegateInput{
		ClientOperationID: "op-rem-1",
		ParentSessionID:   parentID,
		DeviceID:          "mac-mini",
		WorkspaceID:       "shioji-web",
		Title:             "前端 E2E 快照",
		HarnessID:         "antigravity",
		Isolation:         domain.IsolationWorktree,
		Permission:        "default",
		Prompt:            "update snapshots",
	}
	if _, err := client.OrchestrationDelegate(ctx, remIn); err == nil || !strings.Contains(err.Error(), "remote_delegation_unavailable") || devs[1].Reachable {
		t.Fatalf("unavailable peer accepted work: %v, %+v", err, devs[1])
	}
	// 8. Local shared read-only child delegation + inspect + report -> 200ms coalesced batch report
	locRes, err := client.OrchestrationDelegate(ctx, domain.OrchestrationDelegateInput{
		ClientOperationID: "op-loc-1",
		ParentSessionID:   parentID,
		Title:             "路由白名单排查",
		HarnessID:         "codex",
		Isolation:         domain.IsolationShared,
		Permission:        "read-only",
		Prompt:            "audit routes",
	})
	if err != nil || locRes.Child.Remote || locRes.Child.Depth != 1 {
		t.Fatalf("local delegate failed: %+v err=%v", locRes, err)
	}

	insp, err := client.OrchestrationInspect(ctx, domain.OrchestrationInspectQuery{
		ParentSessionID: parentID,
	})
	if err != nil || len(insp.Children) != 1 {
		t.Fatalf("expected 1 delegated child, got %+v err=%v", insp, err)
	}

	if err := client.OrchestrationReport(ctx, domain.OrchestrationReportInput{
		SessionID: locRes.Child.SessionID,
		Kind:      "completed",
		Summary:   "发现 2 条白名单路径",
	}); err != nil {
		t.Fatalf("report failed: %v", err)
	}

	// The report can precede the execution receipt. Allow the test provider
	// to finish starting before timing the coalescer.
	if _, err := client.OrchestrationInspect(ctx, domain.OrchestrationInspectQuery{ParentSessionID: parentID, ChildSessionID: locRes.Child.SessionID, WaitMS: 12000}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	foundReport := false
	for time.Now().Before(deadline) {
		var detail domain.SessionDetail
		err := client.Call(ctx, "session", protocol.SessionQuery{ID: parentID, After: 0, Limit: 50}, &detail)
		if err == nil {
			for _, it := range detail.Items {
				if it.Kind == "delegation_batch_report" && it.DelegationReport != nil && len(it.DelegationReport.Events) == 1 {
					foundReport = true
					break
				}
			}
		}
		if foundReport {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !foundReport {
		t.Fatal("expected coalesced delegation_batch_report item on parent session")
	}

	// 9. Human Detach promotes local child to independent top-level session
	detached, err := client.OrchestrationDetach(ctx, domain.OrchestrationDetachInput{
		SessionID: locRes.Child.SessionID,
	})
	if err != nil || detached.Lineage.IsDelegated() || detached.Lineage.DetachedFrom != parentID {
		t.Fatalf("detach failed: %+v err=%v", detached, err)
	}

	// 10. Built-in team skills + repo-local custom team skill discovery & auto-enable
	customDir := filepath.Join(repo, ".shioji", "team-skills", "my-release")
	if err := os.MkdirAll(customDir, 0700); err != nil {
		t.Fatalf("mkdir custom team skill: %v", err)
	}
	if err := os.WriteFile(filepath.Join(customDir, "SKILL.md"), []byte("---\nname: my-release\ndescription: 自定义发版团队\n---\n\n1. 先跑单测再出发布说明。\n"), 0600); err != nil {
		t.Fatalf("write custom team skill: %v", err)
	}
	var cat domain.SkillCatalog
	if err := client.Call(ctx, "skills.list", protocol.SkillQuery{GitQuery: protocol.GitQuery{WorkspaceID: ws.ID}, HarnessID: "codex"}, &cat); err != nil {
		t.Fatalf("skills.list failed: %v", err)
	}
	wantNames := map[string]bool{"feature-team": false, "committee": false, "advisor": false, "my-release": false}
	for _, sk := range cat.Skills {
		if _, ok := wantNames[sk.Name]; ok {
			wantNames[sk.Name] = true
		}
	}
	for name, seen := range wantNames {
		if !seen {
			t.Fatalf("expected team skill %q in skills.list, got %+v", name, cat.Skills)
		}
	}
	var teamOp domain.Operation
	if err := client.Call(ctx, "session.submit", protocol.SubmissionInput{
		Submission: domain.Submission{
			OperationID: "op-team-skill-turn",
			WorkspaceID: ws.ID,
			HarnessID:   "codex",
			Text:        "准备 v0.18 发版",
			Skills:      []domain.SkillReference{{ID: "shioji:team:my-release", Name: "my-release"}},
			Config:      domain.RunConfig{Model: rts[0].DefaultModel, Permission: "default"},
		},
	}, &teamOp); err != nil {
		t.Fatalf("submit with team skill failed: %v", err)
	}
	var teamDetail domain.SessionDetail
	if err := client.Call(ctx, "session", protocol.SessionQuery{ID: teamOp.SessionID, After: 0, Limit: 20}, &teamDetail); err != nil {
		t.Fatalf("load team session failed: %v", err)
	}
	if !teamDetail.Session.OrchestrationEnabled {
		t.Fatal("expected team skill submission to auto-enable OrchestrationEnabled on session")
	}

	// 11. In-app team skill Save, Read, ResetDefault, and Delete RPCs
	savedCustom, err := client.SaveTeamSkill(ctx, domain.TeamSkillSaveInput{
		Name:        "in-app-squad",
		Scope:       domain.SkillProject,
		WorkspaceID: ws.ID,
		Content:     "---\nname: in-app-squad\ndescription: 应用内创建的专属团队\n---\n\n1. 先规划后实现。\n",
	})
	if err != nil || !savedCustom.Team || !savedCustom.Editable || savedCustom.BuiltIn {
		t.Fatalf("save custom team skill failed: %+v err=%v", savedCustom, err)
	}
	var doc domain.SkillDocument
	if err := client.Call(ctx, "runtime.skills.read", protocol.SkillManagementInput{
		WorkspaceID: ws.ID,
		HarnessID:   "codex",
		ID:          savedCustom.ID,
	}, &doc); err != nil || !strings.Contains(doc.Text, "先规划后实现") {
		t.Fatalf("read saved team skill failed: %+v err=%v", doc, err)
	}
	if err := client.DeleteTeamSkill(ctx, domain.TeamSkillDeleteInput{
		Name:        "in-app-squad",
		Scope:       domain.SkillProject,
		WorkspaceID: ws.ID,
	}); err != nil {
		t.Fatalf("delete custom team skill failed: %v", err)
	}
	// Built-in team skill cannot be deleted, but can be reset to default
	if err := client.DeleteTeamSkill(ctx, domain.TeamSkillDeleteInput{Name: "committee", Scope: domain.SkillUser}); err == nil {
		t.Fatal("expected built-in committee skill delete to be rejected")
	}
	resetBuiltIn, err := client.SaveTeamSkill(ctx, domain.TeamSkillSaveInput{
		Name:         "committee",
		Scope:        domain.SkillUser,
		ResetDefault: true,
	})
	if err != nil || !resetBuiltIn.BuiltIn || !resetBuiltIn.Team {
		t.Fatalf("reset built-in team skill failed: %+v err=%v", resetBuiltIn, err)
	}

	// 12. Batch clear finished un-detached child sessions
	locDone, err := client.OrchestrationDelegate(ctx, domain.OrchestrationDelegateInput{
		ClientOperationID: "op-loc-clear",
		ParentSessionID:   parentID,
		Title:             "待清理子任务",
		HarnessID:         "codex",
		Isolation:         domain.IsolationShared,
		Permission:        "read-only",
		Prompt:            "quick check",
	})
	if err != nil {
		t.Fatalf("delegate clearable child: %v", err)
	}
	if err := client.OrchestrationReport(ctx, domain.OrchestrationReportInput{
		SessionID: locDone.Child.SessionID,
		Kind:      "completed",
		Summary:   "done",
	}); err != nil {
		t.Fatalf("report clearable child: %v", err)
	}
	// An advisory report is not proof the child has stopped executing.
	for {
		result, err := client.OrchestrationInspect(ctx, domain.OrchestrationInspectQuery{ParentSessionID: parentID, ChildSessionID: locDone.Child.SessionID})
		if err != nil || len(result.Children) != 1 {
			t.Fatal(result, err)
		}
		if !result.Children[0].Active() {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
	// A client detail read cannot acknowledge an agent's pending delivery.
	// Explicitly release the report before clearing the finished link.
	if _, err := client.OrchestrationStop(ctx, domain.OrchestrationStopInput{ParentSessionID: parentID, ChildSessionID: locDone.Child.SessionID, TaskID: locDone.Child.TaskID}); err != nil {
		t.Fatal(err)
	}
	clearRes, err := client.OrchestrationClearFinished(ctx, parentID)
	if err != nil || len(clearRes.Cleared) != 1 || clearRes.Cleared[0] != locDone.Child.SessionID {
		t.Fatalf("expected 1 cleared finished child, got %+v err=%v", clearRes, err)
	}
	_ = protocol.OrchestrationMinor
}

func TestReadOnlyCodexChildReceivesFollowupWithoutMCPApproval(t *testing.T) {
	_, client, provider := startServer(t)
	var ready domain.Readiness
	call(t, client, "readiness", nil, &ready)
	if len(ready.Models) == 0 {
		t.Fatalf("no models: %+v", ready)
	}
	var ws domain.Workspace
	call(t, client, "workspace.create", protocol.WorkspaceInput{Name: "review", Folders: []string{t.TempDir()}}, &ws)
	var parent domain.Operation
	call(t, client, "session.submit", domain.Submission{
		OperationID: "review-parent", WorkspaceID: ws.ID, Text: "coordinate review",
		Config: domain.RunConfig{Model: ready.Models[0].ID, Permission: "default"},
	}, &parent)
	result, err := client.OrchestrationDelegate(t.Context(), domain.OrchestrationDelegateInput{
		ParentSessionID: parent.SessionID, Title: "reviewer", HarnessID: "codex",
		Isolation: domain.IsolationShared, Permission: "read-only", Prompt: "review the design",
	})
	if err != nil {
		t.Fatal(err)
	}
	child := result.Child.SessionID
	waitTurns := func(n int) {
		t.Helper()
		wait(t, func() bool {
			var d domain.SessionDetail
			call(t, client, "session", protocol.SessionQuery{ID: child}, &d)
			return len(d.Turns) >= n && d.Session.Status == domain.ExecutionCompleted
		})
	}
	waitTurns(1)
	// Match the observed review question (394 bytes) and document (47,017 bytes).
	for i, body := range []string{
		strings.Repeat("复核", 58) + strings.Repeat("a", 46),
		strings.Repeat("正文", 3459) + strings.Repeat("b", 26263),
	} {
		before := len(provider.Inputs())
		if err := client.OrchestrationSend(t.Context(), domain.OrchestrationSendInput{
			ParentSessionID: parent.SessionID, ChildSessionID: child, Mode: "queue", Text: body,
		}); err != nil {
			t.Fatal(err)
		}
		waitTurns(i + 2)
		// The worker transcript contains the original even when the model only gets a reference.
		requests := strings.Join(provider.Inputs()[before:], "\n")
		if !strings.Contains(requests, body) {
			t.Errorf("Codex did not receive the %d-byte follow-up", len(body))
		}
	}
}

func TestWorkerOrchestrationAutoWakesParentOnceAllSiblingsSettle(t *testing.T) {
	_, client, _ := startServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// Shorten coalescer window for deterministic test speed.
	pol, err := client.OrchestrationPolicy(ctx)
	if err != nil {
		t.Fatalf("policy: %v", err)
	}
	pol.CoalesceQuietMS = 200
	pol.CoalesceMaxMS = 600
	if _, err := client.SaveOrchestrationPolicy(ctx, pol); err != nil {
		t.Fatalf("save policy: %v", err)
	}

	rts, err := client.OrchestrationRuntimes(ctx, "", "")
	if err != nil || len(rts) == 0 {
		t.Fatalf("runtimes: %v", err)
	}
	repo := t.TempDir()
	var ws domain.Workspace
	if err := client.Call(ctx, "workspace.create", protocol.WorkspaceInput{Name: "wake-ws", Folders: []string{repo}}, &ws); err != nil {
		t.Fatalf("create workspace: %v", err)
	}

	// Start parent session and wait for its first turn to complete so parent is idle.
	var op domain.Operation
	if err := client.Call(ctx, "session.submit", protocol.SubmissionInput{
		Submission: domain.Submission{
			OperationID: "op-wake-parent",
			WorkspaceID: ws.ID,
			HarnessID:   "codex",
			Text:        "run two reviewers",
			Config:      domain.RunConfig{Model: rts[0].DefaultModel, Permission: "default"},
		},
	}, &op); err != nil {
		t.Fatalf("submit parent: %v", err)
	}
	parentID := op.SessionID
	waitParentIdle := func(minTurns int) domain.SessionDetail {
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			var d domain.SessionDetail
			if err := client.Call(ctx, "session", protocol.SessionQuery{ID: parentID, Limit: 100}, &d); err == nil {
				if len(d.Turns) >= minTurns && d.Session.Status == domain.ExecutionCompleted {
					return d
				}
			}
			time.Sleep(40 * time.Millisecond)
		}
		var d domain.SessionDetail
		_ = client.Call(ctx, "session", protocol.SessionQuery{ID: parentID, Limit: 100}, &d)
		t.Fatalf("parent did not settle with >=%d turns (status=%s turns=%d items=%d)", minTurns, d.Session.Status, len(d.Turns), len(d.Items))
		return d
	}
	before := waitParentIdle(1)
	turnsBefore := len(before.Turns)

	// Delegate two sibling children.
	c1, err := client.OrchestrationDelegate(ctx, domain.OrchestrationDelegateInput{
		ClientOperationID: "op-wake-c1",
		ParentSessionID:   parentID,
		Title:             "Reviewer-A",
		HarnessID:         "codex",
		Isolation:         domain.IsolationShared,
		Permission:        "read-only",
		Prompt:            "review part A",
	})
	if err != nil {
		t.Fatalf("delegate c1: %v", err)
	}
	c2, err := client.OrchestrationDelegate(ctx, domain.OrchestrationDelegateInput{
		ClientOperationID: "op-wake-c2",
		ParentSessionID:   parentID,
		Title:             "Reviewer-B",
		HarnessID:         "codex",
		Isolation:         domain.IsolationShared,
		Permission:        "read-only",
		Prompt:            "review part B",
	})
	if err != nil {
		t.Fatalf("delegate c2: %v", err)
	}

	// Both stub children complete automatically,
	// settling both watches, flushing the batch report, and waking up the idle parent
	// for a continuation synthesis turn containing both children's summaries.
	after := waitParentIdle(turnsBefore + 1)
	var sawWakeupInput bool
	for _, it := range after.Items {
		if it.Kind == "activity" && it.Presentation == domain.WorkContinuationPresentation &&
			strings.Contains(it.Text, "[子会话完成汇总]") &&
			strings.Contains(it.Text, c1.Child.SessionID) && strings.Contains(it.Text, c2.Child.SessionID) {
			sawWakeupInput = true
			break
		}
	}
	if !sawWakeupInput {
		t.Fatalf("expected quiet WorkContinuationPresentation parent wake-up referencing both children (%s, %s); items=%+v", c1.Child.SessionID, c2.Child.SessionID, after.Items)
	}

	// Verify orch_inspect(childSessionId) returns ONLY the matching child plus its latest
	// assistant output (not all sibling metadata and not truncated by a first-20 query),
	// and orch_send(mode="queue") on an idle completed child resumes it and triggers a Round-2 wake-up!
	insp, err := client.OrchestrationInspect(ctx, domain.OrchestrationInspectQuery{
		ParentSessionID: parentID,
		ChildSessionID:  c1.Child.SessionID,
		MaxBytes:        16384,
	})
	if err != nil || strings.TrimSpace(insp.Detail) == "" || len(insp.Children) != 1 || insp.Children[0].SessionID != c1.Child.SessionID {
		t.Fatalf("expected single-child orch_inspect detail for %s, got %+v err=%v", c1.Child.SessionID, insp, err)
	}
	turnsBeforeRound2 := len(after.Turns)
	if err := client.OrchestrationSend(ctx, domain.OrchestrationSendInput{
		ClientOperationID: "op-wake-c1-r2",
		ParentSessionID:   parentID,
		ChildSessionID:    c1.Child.SessionID,
		Mode:              "queue",
		Text:              "round 2 follow-up on existing child",
	}); err != nil {
		t.Fatalf("orch_send round 2 on idle child failed: %v", err)
	}
	afterR2 := waitParentIdle(turnsBeforeRound2 + 1)
	if len(afterR2.Turns) <= turnsBeforeRound2 {
		t.Fatalf("expected parent to auto-wake after child round 2 settled; turns=%d", len(afterR2.Turns))
	}
}

func TestCodexDelegationResultSteersRunningParent(t *testing.T) {
	_, c, p := startServer(t)
	var w domain.Workspace
	call(t, c, "workspace.create", protocol.WorkspaceInput{Name: "review", Folders: []string{t.TempDir()}}, &w)
	var ready domain.Readiness
	call(t, c, "readiness", nil, &ready)
	var parent domain.Operation
	call(t, c, "session.submit", domain.Submission{OperationID: "parent", WorkspaceID: w.ID, Text: "SHIOJI_SLOW", Config: domain.RunConfig{Model: ready.Models[0].ID, Permission: "default"}}, &parent)
	select {
	case <-p.Started:
	case <-time.After(10 * time.Second):
		t.Fatal("parent not running")
	}
	release := sync.OnceFunc(func() { close(p.Release) })
	defer release()
	child, err := c.OrchestrationDelegate(t.Context(), domain.OrchestrationDelegateInput{
		ParentSessionID: parent.SessionID, Title: "reviewer", HarnessID: "codex", Permission: "read-only", Isolation: domain.IsolationShared, Prompt: "review",
	})
	if err != nil {
		t.Fatal(err)
	}
	var d domain.SessionDetail
	wait(t, func() bool {
		call(t, c, "session", protocol.SessionQuery{ID: parent.SessionID}, &d)
		for _, item := range d.Items {
			if domain.ContinuationMarker(item) && item.Status == "sent" && strings.Contains(item.Text, child.Child.SessionID) {
				if len(d.Turns) != 1 || d.Turns[0].ID != item.TurnID || d.Turns[0].Status != domain.ExecutionRunning {
					t.Fatal("not delivered in the active turn", d.Turns)
				}
				return true
			}
		}
		return false
	})
	release()
	wait(t, func() bool {
		call(t, c, "session", protocol.SessionQuery{ID: parent.SessionID}, &d)
		return d.Session.Status == domain.ExecutionCompleted
	})
	if len(d.Turns) != 1 || len(d.Queue.Items) != 0 {
		t.Fatal(d.Turns, d.Queue)
	}
	found := false
	for _, request := range p.Inputs() {
		if strings.Contains(request, child.Child.SessionID) && strings.Contains(request, "resultRef") && strings.Contains(request, "SHIOJI_SLOW") {
			found = true
		}
	}
	if !found {
		t.Fatal("the parent model did not receive the delegated result reference")
	}
}
