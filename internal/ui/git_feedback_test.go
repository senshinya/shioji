package ui

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func TestContextChangeRefreshesPreviouslyNonGitComposerAndExposesConfirmation(t *testing.T) {
	m := layoutModel()
	m.WorkerMinor = protocol.ActiveGitConfirmationMinor
	m.ConnectionEpoch = "git-epoch"
	const draft = "Continue after cloning"
	m.Drafts[m.DraftKey()] = draft
	v := New(m, app.NewController(""), "")
	ui := n.NewTester(v.View, 1100, 680)
	feedbackJob(t, v, "git.status").Apply(m, json.RawMessage(`{}`), nil)
	v.Sync()
	ui.Frame()
	if ui.HasText("选择分支") {
		t.Fatal("the initial non-Git session shows a branch")
	}

	session := m.Details["s"].Session
	session.ContextChanged = true
	session.Revision++
	if err := m.ApplyEvent(domain.Event{Sequence: 1, Type: "session", SessionID: "s", Session: &session}); err != nil {
		t.Fatal(err)
	}
	v.Sync()
	ui.Frame()
	status := json.RawMessage(`{"applicable":true,"branch":"main","head":"abcdef1234","branches":["main"]}`)
	feedbackJob(t, v, "git.status").Apply(m, status, nil)
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)
	feedbackClick(t, ui, "选择分支")
	feedbackJob(t, v, "git.status").Apply(m, status, nil)
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)
	feedbackClick(t, ui, "确认当前分支")
	job := feedbackJob(t, v, "git.confirm")
	if input, ok := job.Input.(protocol.ConfirmCheckoutInput); !ok || input.SessionID != "s" || input.Branch != "main" || input.Head != "abcdef1234" {
		t.Fatalf("confirmation did not target the checkout shown in the menu: %+v", job.Input)
	}
	if m.Drafts[m.DraftKey()] != draft {
		t.Fatal("opening branch confirmation changed the unsent draft")
	}
}

func TestBackgroundBranchReadDoesNotRepeatTheSameFailure(t *testing.T) {
	m := layoutModel()
	c := app.NewController("")
	v := New(m, c, "")
	ui := n.NewTester(v.View, 1100, 680)
	failed := historyJob(t, v, "git.status")
	failed.Apply(m, nil, errors.New("Git:  (exec: WaitDelay expired before I/O complete)"))
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)
	if ui.HasText("弹出消息") {
		t.Fatalf("background branch read interrupted the conversation: %v", ui.Texts())
	}
	for len(c.Jobs) > 0 {
		if job := <-c.Jobs; job.Method == "git.status" {
			t.Fatal("the same failed read started again on redraw")
		}
	}
}

func TestFirstBranchReadFailureCanBeRetriedInPlace(t *testing.T) {
	m := layoutModel()
	m.SessionID = ""
	v := New(m, app.NewController(""), "")
	ui := n.NewTester(v.View, 1100, 680)
	failed := historyJob(t, v, "git.status")
	failed.Apply(m, nil, errors.New("context deadline exceeded"))
	v.Sync()
	ui.Frame()
	ui.Advance(250 * time.Millisecond)
	if !ui.HasText("无法读取分支") || ui.HasText("弹出消息") {
		t.Fatalf("the first branch read failure should stay on the branch row: %v", ui.Texts())
	}
	if err := ui.Click("重新读取分支"); err != nil {
		t.Fatal(err)
	}
	retry := historyJob(t, v, "git.status")
	if retry.Input != failed.Input {
		t.Fatal("branch retry reads a different workspace")
	}
	b, err := json.Marshal(domain.GitStatus{Applicable: true, Branch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	retry.Apply(m, b, nil)
	v.Sync()
	ui.Frame()
	ui.Advance(250 * time.Millisecond)
	if ui.HasText("无法读取分支") || !ui.HasText("选择分支") {
		t.Fatalf("successful reread did not restore branch selection: %v", ui.Texts())
	}
}

func TestHomeSendWithoutGitChoiceDoesNotStickOnCheckingBranch(t *testing.T) {
	m := deviceUIModel()
	m.WorkspaceID = "wb"
	m.SessionID = ""
	m.ActiveConnection = "air"
	m.RefreshDevices()
	m.Drafts[m.DraftKey()] = "hello remote"
	c := app.NewController("")
	v := New(m, c, "")
	ui := n.NewTester(v.View, 1100, 680)
	_ = historyJob(t, v, "git.status") // Keep git.status in flight.
	v.sendMessage(false)
	v.Sync()
	ui.Frame()
	ui.Advance(250 * time.Millisecond)
	if ui.HasText("正在核对当前分支") {
		t.Fatalf("new session without branch choice should not stall on checking branch: %v", ui.Texts())
	}
	sub := historyJob(t, v, "session.submit")
	if sub.ConnectionID != "air" {
		t.Fatalf("submission routed to wrong device: %+v", sub)
	}
}

func TestRemoteWorkspaceGitStatusClearsFeedbackWaitAndSurvivesDeviceSwitch(t *testing.T) {
	m := deviceUIModel()
	m.WorkspaceID = "wb"
	m.SessionID = ""
	m.ActiveConnection = "air"
	m.GitDrafts["wb"] = domain.GitChoice{Branch: "main"}
	m.Drafts[m.DraftKey()] = "hello remote"
	m.RefreshDevices()
	c := app.NewController("")
	v := New(m, c, "")
	ui := n.NewTester(v.View, 1100, 680)
	remoteGit := historyJob(t, v, "git.status")
	if remoteGit.ConnectionID != "air" {
		t.Fatalf("git.status routed to wrong device: %+v", remoteGit)
	}
	v.sendMessage(false)
	v.Sync()
	ui.Frame()
	ui.Advance(250 * time.Millisecond)
	if !ui.HasText("正在核对当前分支") {
		t.Fatalf("explicit branch draft waiting on git.status did not show checking caption: %v", ui.Texts())
	}
	// Switch to local device while remote git.status is still in flight.
	m.WorkspaceID = "w"
	m.ActiveConnection = "local"
	m.RefreshDevices()
	v.Sync()
	ui.Frame()
	// Remote git.status completes while viewing local; its device epoch still matches.
	body, err := json.Marshal(domain.GitStatus{Applicable: true, Repository: "/srv/repo", Branch: "main", Head: "abcdef1234", Branches: []string{"main"}})
	if err != nil {
		t.Fatal(err)
	}
	remoteGit.Apply(m, body, nil)
	if m.GitEpochs["workspace:wb"] != "b" {
		t.Fatalf("remote git.status lost its owning device epoch: %q", m.GitEpochs["workspace:wb"])
	}
	if v.feedbackGitWait != "" {
		t.Fatalf("feedbackGitWait remained latched after git.status settled: %q", v.feedbackGitWait)
	}
	// Switching back to the remote workspace immediately shows the loaded branch.
	m.WorkspaceID = "wb"
	m.ActiveConnection = "air"
	m.RefreshDevices()
	v.Sync()
	ui.Frame()
	ui.Advance(250 * time.Millisecond)
	if ui.HasText("正在核对当前分支") || !ui.HasText("选择分支") {
		t.Fatalf("returning to remote workspace did not reflect settled git.status: %v", ui.Texts())
	}
}

func TestGitStatusDisconnectAndReconnectDoesNotStickOnCheckingBranch(t *testing.T) {
	m := deviceUIModel()
	m.WorkspaceID = "wb"
	m.SessionID = ""
	m.ActiveConnection = "air"
	m.GitDrafts["wb"] = domain.GitChoice{Branch: "main"}
	m.Drafts[m.DraftKey()] = "hello remote"
	m.RefreshDevices()
	c := app.NewController("")
	v := New(m, c, "")
	ui := n.NewTester(v.View, 1100, 680)
	staleGit := historyJob(t, v, "git.status")
	v.sendMessage(false)
	v.Sync()
	ui.Frame()
	ui.Advance(250 * time.Millisecond)
	if !ui.HasText("正在核对当前分支") {
		t.Fatalf("expected checking branch caption while waiting: %v", ui.Texts())
	}
	// Remote disconnects and reconnects with a new epoch before staleGit returns.
	m.ApplyDeviceUpdate("air", func(p *app.Model) {
		p.Connected = false
		p.ConnectionEpoch = ""
		p.ConnectionPhase = app.ConnectionReconnecting
	})
	v.Sync()
	ui.Frame()
	ui.Advance(250 * time.Millisecond)
	if ui.HasText("正在核对当前分支") {
		t.Fatalf("disconnected device stayed stuck on checking branch: %v", ui.Texts())
	}
	m.ApplyDeviceUpdate("air", func(p *app.Model) {
		p.Connected = true
		p.ConnectionEpoch = "b2"
		p.ConnectionPhase = app.ConnectionIdle
	})
	v.Sync()
	ui.Frame()
	freshGit := historyJob(t, v, "git.status")
	if freshGit.ConnectionEpoch != "b2" {
		t.Fatalf("reconnect did not issue a fresh git.status for the new epoch: %+v", freshGit)
	}
	// Late response from the old epoch must not clobber the active fresh request.
	staleGit.Apply(m, nil, errors.New("context canceled"))
	if !v.gitLoading("workspace:wb") {
		t.Fatal("stale git.status completion clobbered the active new-epoch request")
	}
	body, err := json.Marshal(domain.GitStatus{Applicable: true, Repository: "/srv/repo", Branch: "main", Head: "abcdef1234", Branches: []string{"main"}})
	if err != nil {
		t.Fatal(err)
	}
	freshGit.Apply(m, body, nil)
	v.Sync()
	ui.Frame()
	ui.Advance(250 * time.Millisecond)
	if ui.HasText("正在核对当前分支") || !ui.HasText("选择分支") {
		t.Fatalf("fresh git.status after reconnect did not settle branch row: %v", ui.Texts())
	}
}

func TestGitStatusFailureAfterSendWaitShowsErrorAndClearsWait(t *testing.T) {
	m := deviceUIModel()
	m.WorkspaceID = "wb"
	m.SessionID = ""
	m.ActiveConnection = "air"
	m.GitRepositories["wb"] = "/srv/repo"
	m.GitDrafts["wb"] = domain.GitChoice{Branch: "main"}
	m.Drafts[m.DraftKey()] = "hello remote"
	m.RefreshDevices()
	c := app.NewController("")
	v := New(m, c, "")
	ui := n.NewTester(v.View, 1100, 680)
	failed := historyJob(t, v, "git.status")
	v.sendMessage(false)
	v.Sync()
	ui.Frame()
	ui.Advance(250 * time.Millisecond)
	if !ui.HasText("正在核对当前分支") {
		t.Fatalf("expected checking branch caption while waiting: %v", ui.Texts())
	}
	failed.Apply(m, nil, errors.New("context deadline exceeded"))
	v.Sync()
	ui.Frame()
	ui.Advance(250 * time.Millisecond)
	if ui.HasText("正在核对当前分支") || !ui.HasText("无法读取分支") || !ui.HasText("重新读取分支") {
		t.Fatalf("failed git.status did not transition from checking to retryable error: %v", ui.Texts())
	}
	if v.feedbackGitWait != "" {
		t.Fatalf("feedbackGitWait remained set after failure: %q", v.feedbackGitWait)
	}
	for len(c.Jobs) > 0 {
		if job := <-c.Jobs; job.Method == "git.status" {
			t.Fatal("failed git.status retried automatically in a loop")
		}
	}
}

func TestCachedHomeBranchReadFailureOffersRetryBeforeSending(t *testing.T) {
	m := deviceUIModel()
	m.DeviceStates["local"].Readiness = domain.Readiness{State: "ready"}
	m.SessionID, m.WorkspaceID = "", "w"
	m.GitRepositories["w"] = "/Users/test/Downloads/repo"
	m.GitDrafts["w"] = domain.GitChoice{Branch: "main"}
	m.Drafts[m.DraftKey()] = "keep this draft"
	m.RefreshDevices()
	v := New(m, app.NewController(""), "")
	ui := n.NewTester(v.View, 1100, 680)
	failed := feedbackJob(t, v, "git.status")
	failed.Apply(m, nil, &protocol.RemoteError{Message: "open /Users/test/Downloads/repo: operation not permitted"})
	v.Sync()
	ui.Frame()
	ui.Advance(250 * time.Millisecond)
	if !ui.HasText("无法读取分支") || !ui.HasText("重新读取分支") {
		t.Fatalf("cached branch hid the current connection's read failure: %v", ui.Texts())
	}
	feedbackClick(t, ui, "重新读取分支")
	retry := feedbackJob(t, v, "git.status")
	if retry.ConnectionID != "local" || retry.Input != failed.Input {
		t.Fatalf("retry changed the owning workspace: %+v", retry)
	}
	retry.Apply(m, json.RawMessage(`{"applicable":true,"repository":"/Users/test/Downloads/repo","branch":"main","branches":["main"]}`), nil)
	v.Sync()
	ui.Frame()
	ui.Advance(250 * time.Millisecond)
	if ui.HasText("无法读取分支") || !ui.HasText("选择分支") || m.GitEpochs["workspace:w"] != "a" {
		t.Fatalf("successful retry did not restore fresh branch state: %v", ui.Texts())
	}
	if m.Drafts[m.DraftKey()] != "keep this draft" || len(m.Pending) != 0 {
		t.Fatal("branch retry changed or submitted the draft")
	}
}

func TestHomeSendRetriesFailedBranchReadWithoutSubmittingStaleChoice(t *testing.T) {
	m := deviceUIModel()
	m.DeviceStates["local"].Readiness = domain.Readiness{State: "ready"}
	m.SessionID, m.WorkspaceID = "", "w"
	m.GitRepositories["w"] = "/repo"
	m.GitDrafts["w"] = domain.GitChoice{Branch: "main"}
	m.Drafts[m.DraftKey()] = "keep this draft"
	m.RefreshDevices()
	c := app.NewController("")
	v := New(m, c, "")
	ui := n.NewTester(v.View, 1100, 680)
	feedbackJob(t, v, "git.status").Apply(m, nil, &protocol.RemoteError{Message: "operation not permitted"})
	v.Sync()
	ui.Frame()
	v.sendMessage(false)
	retry := feedbackJob(t, v, "git.status")
	if retry.ConnectionID != "local" || retry.ConnectionEpoch != "a" {
		t.Fatalf("retry was not bound to the current owning connection: %+v", retry)
	}
	if m.Error != "" || len(m.Pending) != 0 || m.Drafts[m.DraftKey()] != "keep this draft" {
		t.Fatalf("send bypassed the failed branch read or reported a fake pending check: error=%q pending=%d", m.Error, len(m.Pending))
	}
	v.sendMessage(false)
	for len(c.Jobs) > 0 {
		job := <-c.Jobs
		if job.Method == "git.status" || job.Method == "session.submit" {
			t.Fatalf("submission duplicated an in-flight check or sent stale Git intent: %s", job.Method)
		}
	}
	retry.Apply(m, json.RawMessage(`{"applicable":true,"repository":"/repo","branch":"main","branches":["main"]}`), nil)
	v.Sync()
	ui.Frame()
	if len(m.Pending) != 0 || m.Drafts[m.DraftKey()] != "keep this draft" {
		t.Fatal("branch check automatically replayed the user's submission")
	}
	v.sendMessage(false)
	sub := feedbackJob(t, v, "session.submit")
	if in := sub.Input.(domain.Submission); in.Git.Branch != "main" || in.Text != "keep this draft" {
		t.Fatalf("explicit submission lost the confirmed branch or draft: %+v", in)
	}
}

func TestBranchPickerAcceptsReviewedHeadDuringRefresh(t *testing.T) {
	m := layoutModel()
	m.WorkerMinor = protocol.ActiveGitConfirmationMinor
	m.ConnectionEpoch = "git-epoch"
	detail := m.Details["s"]
	detail.Session.GitBranch, detail.Session.ContextChanged = "main", true
	m.Details["s"] = detail
	m.Snapshot.Sessions[0] = detail.Session
	v := New(m, app.NewController(""), "")
	ui := n.NewTester(v.View, 1100, 680)
	status := json.RawMessage(`{"applicable":true,"branch":"topic","head":"abcdef","branches":["main","topic"]}`)
	feedbackJob(t, v, "git.status").Apply(m, status, nil)
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)
	feedbackClick(t, ui, "选择分支")
	refresh := feedbackJob(t, v, "git.status")
	ui.Advance(time.Second)
	feedbackClick(t, ui, "搜索分支")
	ui.Type("TOP")
	ui.Frame()
	ui.Advance(time.Second)
	saveNativeSkillImage(t, ui, "branch-search.png")
	if _, ok := ui.Find("分支:topic"); !ok {
		t.Fatal("cached search result missing")
	}
	ui.Key(0, n.KeyEnter)
	job := feedbackJob(t, v, "git.confirm")
	if in := job.Input.(protocol.ConfirmCheckoutInput); in.Branch != "topic" || in.Head != "abcdef" {
		t.Fatal(in)
	}
	job.Apply(m, status, nil)
	refresh.Apply(m, json.RawMessage(`{"applicable":true,"branch":"main","head":"old"}`), nil)
	v.Sync()
	ui.Frame()
	if got := m.GitStatuses["session:s"]; got.Branch != "topic" || got.Head != "abcdef" {
		t.Fatalf("older read overwrote confirmation: %+v", got)
	}
}
