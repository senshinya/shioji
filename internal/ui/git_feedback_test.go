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
	ui.Frame()
	status := json.RawMessage(`{"applicable":true,"branch":"main","head":"abcdef1234","branches":["main"]}`)
	feedbackJob(t, v, "git.status").Apply(m, status, nil)
	ui.Frame()
	ui.Advance(time.Second)
	feedbackClick(t, ui, "选择分支")
	feedbackJob(t, v, "git.status").Apply(m, status, nil)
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
	ui.Frame()
	ui.Advance(250 * time.Millisecond)
	if !ui.HasText("正在核对当前分支") {
		t.Fatalf("explicit branch draft waiting on git.status did not show checking caption: %v", ui.Texts())
	}
	// Switch to local device while remote git.status is still in flight.
	m.WorkspaceID = "w"
	m.ActiveConnection = "local"
	m.RefreshDevices()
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
	ui.Frame()
	ui.Advance(250 * time.Millisecond)
	if !ui.HasText("正在核对当前分支") {
		t.Fatalf("expected checking branch caption while waiting: %v", ui.Texts())
	}
	failed.Apply(m, nil, errors.New("context deadline exceeded"))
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
