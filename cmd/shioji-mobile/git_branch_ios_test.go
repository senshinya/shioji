package main

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func newGitBranchTestApp(t *testing.T, connected bool, epoch string) (*mobileApp, *app.Controller) {
	t.Helper()
	m := app.NewModel()
	m.Connected = connected
	m.ConnectionEpoch = epoch
	m.ConnectionPhase = app.ConnectionIdle
	m.WorkspaceID = "w1"
	m.SessionID = ""
	m.Snapshot = domain.Snapshot{
		DeviceID: "dev-1",
		Workspaces: []domain.Workspace{{
			ID:       "w1",
			DeviceID: "dev-1",
			Name:     "Shioji",
			Folders:  []string{"/repo"},
		}},
	}
	m.Readiness = domain.Readiness{
		State:       domain.RuntimeReady,
		HarnessID:   "codex",
		Models:      []domain.Model{{ID: "gpt-5", Name: "GPT-5", Default: true}},
		Permissions: []string{"default"},
	}
	c := app.NewController("")
	a := &mobileApp{
		mobileShared: newMobileShared(),
		model:        m,
		controller:   c,
		directory:    t.TempDir(),
		history:      make(map[string]*ui.ListState),
	}
	a.stateWriter = a.newDraftWriter()
	t.Cleanup(a.stateWriter.Close)
	return a, c
}

func drainMobileJob(t *testing.T, c *app.Controller, method string) app.Job {
	t.Helper()
	for len(c.Jobs) > 0 {
		job := <-c.Jobs
		if job.Method == method {
			return job
		}
	}
	t.Fatalf("expected queued job %q, none found", method)
	return app.Job{}
}

func assertNoMobileJob(t *testing.T, c *app.Controller, method string) {
	t.Helper()
	for len(c.Jobs) > 0 {
		job := <-c.Jobs
		if job.Method == method {
			t.Fatalf("unexpected queued job %q: %+v", method, job)
		}
	}
}

func awaitMobileSubmission(t *testing.T, c *app.Controller) domain.Submission {
	t.Helper()
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	for {
		select {
		case job := <-c.Jobs:
			if job.Method != "session.submit" {
				continue
			}
			sub, ok := job.Input.(domain.Submission)
			if !ok {
				t.Fatalf("unexpected submission payload: %#v", job.Input)
			}
			return sub
		case <-timer.C:
			t.Fatal("expected session.submit after saving the pending submission")
		}
	}
}

func TestMobileNewSessionGitRowExpandsWhenStatusArrives(t *testing.T) {
	for _, tc := range []struct {
		name         string
		reduceMotion bool
	}{
		{name: "animated"},
		{name: "reduced motion", reduceMotion: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, controller := newGitBranchTestApp(t, true, "epoch-1")
			tester := ui.NewTester(func(c *ui.Context) {
				a.newConversationView(c, false)
			}, 390, 640)
			tester.SetPreferences(ui.Preferences{ReduceMotion: tc.reduceMotion})
			workspaceY := func() float32 {
				t.Helper()
				bounds, ok := tester.Find("选择工作区，Shioji")
				if !ok {
					t.Fatalf("workspace picker missing: %v", tester.Texts())
				}
				return bounds.Y
			}
			before := workspaceY()
			job := drainMobileJob(t, controller, "git.status")
			job.Apply(a.model, json.RawMessage(`{"applicable":true,"repository":"/repo","branch":"main","branches":["main"]}`), nil)
			tester.Frame()
			first := workspaceY()
			tester.Advance(80 * time.Millisecond)
			middle := workspaceY()
			tester.Advance(time.Second)
			after := workspaceY()
			if after >= before || !tester.HasText("新建 worktree") {
				t.Fatalf("expected Git row above composer: before=%g after=%g texts=%v", before, after, tester.Texts())
			}
			if tc.reduceMotion {
				if first != after || middle != after {
					t.Fatalf("Reduce Motion should show the full row immediately: first=%g middle=%g after=%g", first, middle, after)
				}
			} else if first != before || middle >= before || middle <= after {
				t.Fatalf("expected gradual Git row expansion: before=%g first=%g middle=%g after=%g", before, first, middle, after)
			}
		})
	}
}

func TestMobileNewSessionWithoutBranchChoiceDoesNotBlockOnCheckingBranch(t *testing.T) {
	a, c := newGitBranchTestApp(t, true, "epoch-1")
	a.model.Drafts[a.model.DraftKey()] = "hello mobile"
	tester := ui.NewTester(func(c *ui.Context) {
		a.newConversationView(c, false)
	}, 390, 640)
	tester.Frame()

	// Keep git.status in flight.
	_ = drainMobileJob(t, c, "git.status")
	if tester.HasText("正在核对当前分支…") {
		t.Fatalf("new session without branch choice should not show checking branch: %v", tester.Texts())
	}

	a.submit(false, nil)
	sub := awaitMobileSubmission(t, c)
	if a.model.Error != "" {
		t.Fatalf("expected submission without branch choice to succeed, got error %q", a.model.Error)
	}
	if sub.Git.Branch != "" {
		t.Fatalf("submission picked a branch without a draft choice: %+v", sub.Git)
	}
	restored := app.NewModel()
	if err := restored.Load(filepath.Join(a.directory, "state.json")); err != nil {
		t.Fatal(err)
	}
	if sub.OperationID == "" || restored.Pending[sub.OperationID].Text != "hello mobile" {
		t.Fatal("pending submission was not saved before dispatch")
	}
}

func TestMobileCachedBranchDraftChecksAndRecoversAfterReconnect(t *testing.T) {
	a, c := newGitBranchTestApp(t, false, "")
	a.model.GitDrafts["w1"] = domain.GitChoice{Branch: "main"}
	a.model.Drafts[a.model.DraftKey()] = "continue on main"

	tester := ui.NewTester(func(c *ui.Context) {
		a.newConversationView(c, false)
	}, 390, 640)
	tester.Frame()
	assertNoMobileJob(t, c, "git.status")

	// Device connects on epoch-1; draft automatically checks the branch.
	a.model.Connected = true
	a.model.ConnectionEpoch = "epoch-1"
	tester.Frame()
	first := drainMobileJob(t, c, "git.status")
	if !tester.HasText("正在核对当前分支…") {
		t.Fatalf("expected checking branch status while git.status is in flight, got %v", tester.Texts())
	}

	// Submitting while checking keeps waiting without trapping on PrepareSubmission error.
	a.submit(false, nil)
	if a.model.Error != "" {
		t.Fatalf("expected no stale error while waiting for git.status, got %q", a.model.Error)
	}
	if a.gitSendWait != "workspace:w1" {
		t.Fatalf("expected gitSendWait to track workspace:w1, got %q", a.gitSendWait)
	}
	assertNoMobileJob(t, c, "session.submit")

	// Reconnect transitions to epoch-2 before epoch-1 settles.
	a.model.ConnectionEpoch = "epoch-2"
	a.gitSendWait = ""
	tester.Frame()
	second := drainMobileJob(t, c, "git.status")

	// Late epoch-1 result must be ignored and must not mark epoch-2 fresh.
	staleStatus, err := json.Marshal(domain.GitStatus{Applicable: true, Repository: "/repo", Branch: "old", Branches: []string{"old", "main"}})
	if err != nil {
		t.Fatal(err)
	}
	first.Apply(a.model, staleStatus, nil)
	if a.model.GitEpochs["workspace:w1"] == "epoch-2" {
		t.Fatal("stale epoch-1 git.status erroneously satisfied epoch-2")
	}

	// Epoch-2 settles cleanly and unblocks sending.
	freshStatus, err := json.Marshal(domain.GitStatus{Applicable: true, Repository: "/repo", Branch: "main", Branches: []string{"main", "dev"}})
	if err != nil {
		t.Fatal(err)
	}
	second.Apply(a.model, freshStatus, nil)
	tester.Frame()
	if tester.HasText("正在核对当前分支…") {
		t.Fatalf("expected checking branch indicator to clear after settle, got %v", tester.Texts())
	}

	a.submit(false, nil)
	sub := awaitMobileSubmission(t, c)
	if a.model.Error != "" {
		t.Fatalf("expected submission after fresh git.status to succeed, got %q", a.model.Error)
	}
	if sub.Git.Branch != "main" {
		t.Fatalf("expected submission on main after reconnect, got %q", sub.Git.Branch)
	}
}

func TestMobileFailedBranchReadShowsRetryAndRecoversInPlace(t *testing.T) {
	a, c := newGitBranchTestApp(t, true, "epoch-1")
	tester := ui.NewTester(func(c *ui.Context) {
		a.newConversationView(c, false)
	}, 390, 640)
	tester.Frame()

	failed := drainMobileJob(t, c, "git.status")
	failed.Apply(a.model, nil, errors.New("context deadline exceeded"))
	tester.Frame()
	tester.Advance(time.Second)

	// Redrawing must not spin-retry the same failed epoch/revision tag.
	assertNoMobileJob(t, c, "git.status")
	if !tester.HasText("无法读取分支") || !tester.HasText("重新读取分支") {
		t.Fatalf("expected inline branch failure and retry button, got %v", tester.Texts())
	}
	errorY, ok := tester.Find("选择工作区，Shioji")
	if !ok {
		t.Fatalf("workspace row missing in error state: %v", tester.Texts())
	}

	if err := tester.Click("重新读取分支"); err != nil {
		t.Fatal(err)
	}
	retry := drainMobileJob(t, c, "git.status")
	if retry.Input != failed.Input {
		t.Fatalf("retry targeted different workspace: got %#v want %#v", retry.Input, failed.Input)
	}
	tester.Frame()
	if !tester.HasText("正在读取分支…") {
		t.Fatalf("expected loading status after tapping retry, got %v", tester.Texts())
	}
	checkingY, ok := tester.Find("选择工作区，Shioji")
	if !ok || checkingY.Y != errorY.Y {
		t.Fatalf("expected equal-height in-place transition from error to checking: errorY=%g checkingY=%g", errorY.Y, checkingY.Y)
	}

	raw, err := json.Marshal(domain.GitStatus{Applicable: true, Repository: "/repo", Branch: "main", Branches: []string{"main", "feature"}})
	if err != nil {
		t.Fatal(err)
	}
	retry.Apply(a.model, raw, nil)
	tester.Frame()
	if tester.HasText("无法读取分支") || !tester.HasText("新建 worktree") {
		t.Fatalf("expected branch controls restored after retry, got %v", tester.Texts())
	}
	readyY, ok := tester.Find("选择工作区，Shioji")
	if !ok || readyY.Y != errorY.Y {
		t.Fatalf("expected equal-height in-place transition from checking to ready: errorY=%g readyY=%g", errorY.Y, readyY.Y)
	}
}

func TestMobileSubmitOnFailedBranchReadForcesRetryAndRecovers(t *testing.T) {
	a, c := newGitBranchTestApp(t, true, "epoch-1")
	a.model.GitDrafts["w1"] = domain.GitChoice{Branch: "main"}
	a.model.Drafts[a.model.DraftKey()] = "ship fix"

	tester := ui.NewTester(func(c *ui.Context) {
		a.newConversationView(c, false)
	}, 390, 640)
	tester.Frame()

	failed := drainMobileJob(t, c, "git.status")
	failed.Apply(a.model, nil, errors.New("context deadline exceeded"))
	tester.Frame()
	if !tester.HasText("无法读取分支") {
		t.Fatalf("expected failure notice before submit retry, got %v", tester.Texts())
	}

	// Submitting forces a retry rather than getting stuck on an unrecoverable error.
	a.submit(false, nil)
	retry := drainMobileJob(t, c, "git.status")
	tester.Frame()
	if !tester.HasText("正在核对当前分支…") {
		t.Fatalf("expected checking branch status during forced submit retry, got %v", tester.Texts())
	}
	if q, ok := retry.Input.(protocol.GitQuery); !ok || q.WorkspaceID != "w1" {
		t.Fatalf("unexpected retry query: %#v", retry.Input)
	}

	raw, err := json.Marshal(domain.GitStatus{Applicable: true, Repository: "/repo", Branch: "main", Branches: []string{"main"}})
	if err != nil {
		t.Fatal(err)
	}
	retry.Apply(a.model, raw, nil)
	tester.Frame()
	if a.gitSendWait != "" {
		t.Fatalf("expected gitSendWait cleared after settle, got %q", a.gitSendWait)
	}

	a.submit(false, nil)
	if sub := awaitMobileSubmission(t, c); sub.Git.Branch != "main" {
		t.Fatalf("expected submission on main after retry, got %q", sub.Git.Branch)
	}
}

func TestMobileNewSessionOptionAEqualHeightGitTrackTransitions(t *testing.T) {
	a, c := newGitBranchTestApp(t, true, "epoch-1")
	a.model.GitDrafts["w1"] = domain.GitChoice{Branch: "main"}

	tester := ui.NewTester(func(c *ui.Context) {
		a.newConversationView(c, false)
	}, 390, 640)
	tester.Frame()

	workspaceY := func() float32 {
		t.Helper()
		bounds, ok := tester.Find("选择工作区，Shioji")
		if !ok {
			t.Fatalf("workspace row missing: %v", tester.Texts())
		}
		return bounds.Y
	}

	// 1. Initial checking state (cached branch draft triggers checking track).
	firstJob := drainMobileJob(t, c, "git.status")
	if !tester.HasText("正在核对当前分支…") {
		t.Fatalf("expected initial checking track, got %v", tester.Texts())
	}
	checkingY := workspaceY()

	// 2. Branch ready arrives in-place: 0pt height shift, Worktree pill appears.
	readyRaw, err := json.Marshal(domain.GitStatus{
		Applicable: true, Repository: "/repo", Branch: "main", Branches: []string{"main", "feat/handoff"},
	})
	if err != nil {
		t.Fatal(err)
	}
	firstJob.Apply(a.model, readyRaw, nil)
	tester.Frame()
	if !tester.HasText("main") || !tester.HasText("新建 worktree") {
		t.Fatalf("expected branch trigger and worktree pill, got %v", tester.Texts())
	}
	readyY := workspaceY()
	if readyY != checkingY {
		t.Fatalf("checking -> ready changed card height: checkingY=%g readyY=%g", checkingY, readyY)
	}

	// 3. Reconnect triggers cached recheck: single equal-height row with inline whisper (no dual-row stacking).
	a.model.ConnectionEpoch = "epoch-2"
	tester.Frame()
	recheckJob := drainMobileJob(t, c, "git.status")
	if !tester.HasText("main") || !tester.HasText("正在核对当前分支…") {
		t.Fatalf("expected in-place cached recheck whisper alongside branch, got %v", tester.Texts())
	}
	if tester.HasText("新建 worktree") {
		t.Fatalf("expected worktree pill to yield to inline recheck whisper without stacking, got %v", tester.Texts())
	}
	recheckY := workspaceY()
	if recheckY != readyY {
		t.Fatalf("ready -> cached recheck stacked or shifted height: readyY=%g recheckY=%g", readyY, recheckY)
	}

	// 4. Non-Git result collapses the Git slot smoothly downward.
	nonGitRaw, err := json.Marshal(domain.GitStatus{Applicable: false})
	if err != nil {
		t.Fatal(err)
	}
	recheckJob.Apply(a.model, nonGitRaw, nil)
	tester.Frame()
	collapseStart := workspaceY()
	tester.Advance(80 * time.Millisecond)
	collapseMid := workspaceY()
	tester.Advance(time.Second)
	collapseEnd := workspaceY()
	if collapseStart != recheckY || collapseMid <= collapseStart || collapseEnd <= collapseMid {
		t.Fatalf("expected smooth non-Git collapse downward: start=%g mid=%g end=%g", collapseStart, collapseMid, collapseEnd)
	}
	if tester.HasText("新建 worktree") || tester.HasText("正在核对当前分支…") {
		t.Fatalf("expected Git track hidden for non-Git workspace, got %v", tester.Texts())
	}
}

func TestMobileNewSessionOmitsDirtyWorkspaceNotice(t *testing.T) {
	a, c := newGitBranchTestApp(t, true, "epoch-1")
	tester := ui.NewTester(func(c *ui.Context) {
		a.newConversationView(c, false)
	}, 390, 640)
	tester.Frame()
	job := drainMobileJob(t, c, "git.status")
	raw, err := json.Marshal(domain.GitStatus{
		Applicable: true,
		Repository: "/repo",
		Branch:     "main",
		Branches:   []string{"main"},
		Dirty:      true,
	})
	if err != nil {
		t.Fatal(err)
	}
	job.Apply(a.model, raw, nil)
	tester.Frame()
	tester.Advance(time.Second)
	if tester.HasText("工作区有未提交改动") || tester.HasText("当前工作区有未提交改动") {
		t.Fatalf("dirty workspace notice should be removed, got %v", tester.Texts())
	}
}

func TestMobileNewSessionContextCardEqualHeightsAndHairline(t *testing.T) {
	for _, tc := range []struct {
		name string
		zoom float32
		dark bool
	}{
		{name: "light-100%", zoom: 1},
		{name: "dark-100%", zoom: 1, dark: true},
		{name: "light-75%", zoom: 0.75},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, c := newGitBranchTestApp(t, true, "epoch-1")
			tester := ui.NewTester(func(c *ui.Context) {
				a.newConversationView(c, false)
			}, 390, 640)
			tester.SetScale(2)
			tester.SetZoom(tc.zoom)
			tester.SetDark(tc.dark)
			tester.Frame()

			job := drainMobileJob(t, c, "git.status")
			raw, err := json.Marshal(domain.GitStatus{
				Applicable: true,
				Repository: "/repo",
				Branch:     "main",
				Branches:   []string{"main", "feat/context-card"},
			})
			if err != nil {
				t.Fatal(err)
			}
			job.Apply(a.model, raw, nil)
			tester.Frame()
			tester.Advance(time.Second)

			wsRect, ok := tester.Find("选择工作区，Shioji")
			if !ok {
				t.Fatalf("workspace row missing: %v", tester.Texts())
			}
			branchRect, ok := tester.Find("选择分支")
			if !ok {
				t.Fatalf("branch trigger missing: %v", tester.Texts())
			}
			wtRect, ok := tester.Find("新建 worktree")
			if !ok {
				t.Fatalf("worktree toggle missing: %v", tester.Texts())
			}

			// tester.Find returns viewport coordinates (logical size * zoom);
			// mobileTapSize divides by min(1, zoom) so the physical row height stays tapSize.
			wantRowH := tapSize
			if abs32(wsRect.H-wantRowH) > 0.5 {
				t.Fatalf("workspace row height = %g, want %g", wsRect.H, wantRowH)
			}
			if abs32(branchRect.H-wsRect.H) > 0.5 || abs32(wtRect.H-wsRect.H) > 0.5 {
				t.Fatalf("workspace/branch/worktree heights differ: ws=%g branch=%g wt=%g", wsRect.H, branchRect.H, wtRect.H)
			}

			// The 0.5pt hairline separates the two equal-height rows cleanly.
			wantHairline := float32(0.5) * tc.zoom
			hairlineGap := branchRect.Y - (wsRect.Y + wsRect.H)
			if abs32(hairlineGap-wantHairline) > 0.25 {
				t.Fatalf("hairline gap between rows = %g, want %g (ws=%+v branch=%+v)", hairlineGap, wantHairline, wsRect, branchRect)
			}

			// Outer card inset matches the home composer's 12pt side inset (+1pt card border).
			wantInset := float32(13) * tc.zoom
			if abs32(wsRect.X-wantInset) > 0.5 {
				t.Fatalf("workspace row X = %g, want %g (12pt inset + 1pt border)", wsRect.X, wantInset)
			}
			if abs32((wsRect.X+wsRect.W)-(390-wantInset)) > 0.5 {
				t.Fatalf("workspace row right = %g, want %g", wsRect.X+wsRect.W, 390-wantInset)
			}

			// Verify rendered hairline pixels at 100% zoom: clear to the left of the text
			// column (x < wsRect.X+40), visible along the text column through the right edge.
			if tc.zoom == 1 {
				img := tester.Image()
				hairlineY := int((wsRect.Y + wsRect.H) * 2)
				leftPx := img.RGBAAt(int((wsRect.X+16)*2), hairlineY)
				midPx := img.RGBAAt(int((wsRect.X+60)*2), hairlineY)
				rightPx := img.RGBAAt(int((wsRect.X+wsRect.W-4)*2), hairlineY)
				if leftPx == midPx {
					t.Fatalf("expected hairline visible at text column x=%g, got same pixel %v as inset gap", wsRect.X+60, midPx)
				}
				if midPx != rightPx {
					t.Fatalf("expected hairline to extend cleanly to trailing edge: mid=%v right=%v", midPx, rightPx)
				}
			}
		})
	}
}

func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}
