//go:build ios || android

package main

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func TestMobileParityFileChoice(t *testing.T) {
	f := protocol.FileChoice{Resource: domain.FileResource{Path: "/work/report/index.html", Name: "index.html", Size: 1234}}
	if !forwardChosenHTML(f, app.FileLinkPosition{}) || forwardChosenHTML(f, app.FileLinkPosition{Line: 2}) {
		t.Fatal("wrong HTML route")
	}
	f.Challenge = "once"
	if forwardChosenHTML(f, app.FileLinkPosition{}) {
		t.Fatal("outside file would open a resource server")
	}
	system, opens := false, 0
	view := ui.NewTester(func() {
		ui.Column().Children(func() {
			mobileFileChoices("Mac mini", f, app.FileLinkPosition{}, func(s bool) { system = s; opens++ }, func() { t.Fatal("offered export") }, func() {})
		})
	}, 330, 640)
	defer view.Close()
	if opens != 0 || view.HasText("另存为") || !view.HasText("仅本次读取") || !view.HasText(f.Resource.Path) {
		t.Fatal(view.Texts())
	}
	if err := view.Click("通过系统应用打开"); err != nil || !system || opens != 1 {
		t.Fatal(err, view.Texts())
	}
}

func TestMobileParityBackgroundReceipt(t *testing.T) {
	m := app.NewModel()
	base := domain.Session{ID: "id", ThreadID: "thread", Revision: 3}
	m.Snapshot.Sessions = []domain.Session{base}
	m.Details[base.ID] = domain.SessionDetail{Session: base}
	next := base
	next.Revision++
	next.BackgroundCompact = true
	if err := applyBackgroundCompaction(m, base, true, next); err != nil || !m.Snapshot.Sessions[0].BackgroundCompact || !m.Details[base.ID].Session.BackgroundCompact {
		t.Fatal("did not apply confirmed state")
	}
	if err := applyBackgroundCompaction(m, base, false, base); err != nil || !m.Snapshot.Sessions[0].BackgroundCompact {
		t.Fatal("older result replaced current setting")
	}
	next.ThreadID = "other"
	if applyBackgroundCompaction(m, base, true, next) == nil {
		t.Fatal("accepted receipt from another history")
	}
}

func TestMobileParityWorktree(t *testing.T) {
	child := domain.DelegatedChild{SessionID: "child", ParentSessionID: "parent", Branch: "topic", WorktreePath: "/wt", Isolation: domain.IsolationWorktree, State: domain.DelegatedStateCompleted}
	if !mobileWorktreeEligible(child) {
		t.Fatal("owned completed branch missing")
	}
	for _, alter := range []func(*domain.DelegatedChild){
		func(ch *domain.DelegatedChild) { ch.Detached = true },
		func(ch *domain.DelegatedChild) { ch.Remote = true },
		func(ch *domain.DelegatedChild) { ch.State = domain.DelegatedStateRunning },
		func(ch *domain.DelegatedChild) { ch.CancelRequested = true },
		func(ch *domain.DelegatedChild) { ch.Isolation = domain.IsolationShared },
		func(ch *domain.DelegatedChild) { ch.Branch = "" },
	} {
		ch := child
		alter(&ch)
		if mobileWorktreeEligible(ch) {
			t.Fatal(ch)
		}
	}
}

func TestMobileParityProfile(t *testing.T) {
	p := domain.AgentProfile{ID: "custom", HarnessID: domain.AgentResponses, Name: "Review", Executable: "/opt/bin/run", UsageNotes: "notes", SystemPrompt: "system"}
	in := protocol.ProfileEditInput{ID: p.ID, Previous: p, Name: p.Name, Executable: p.Executable, UsageNotes: p.UsageNotes, SystemPrompt: p.SystemPrompt}
	out := protocol.AgentSetupResult{Ready: true, Catalog: []domain.HarnessInfo{{ID: p.ID, Profile: &p}}}
	if !profileEditConfirmed(in, out) {
		t.Fatal("rejected saved profile")
	}
	p.Executable = ""
	if profileEditConfirmed(in, out) {
		t.Fatal("accepted a missing executable")
	}
}

func TestMobileParityPlaybook(t *testing.T) {
	for _, name := range []string{"", "Bad", "../review", "-name", "a/b", "review.md"} {
		if playbookName.MatchString(name) {
			t.Fatal(name)
		}
	}
	s := mobileManagedSkills{workspace: "id", scope: mobileSkillScope{directory: "/work"}}
	entry := domain.ManagedSkill{SkillReference: domain.SkillReference{Name: "review"}, Scope: domain.SkillProject, Team: true, Editable: true, Path: "/work/.shioji/team-skills/review/SKILL.md"}
	if !s.editablePlaybook(entry) {
		t.Fatal("missing project playbook")
	}
	entry.Path = "/second/.shioji/team-skills/review/SKILL.md"
	if s.editablePlaybook(entry) {
		t.Fatal("wrong checkout")
	}
	entry.Scope = domain.SkillUser
	if s.editablePlaybook(entry) {
		t.Fatal("inherited entry should be managed in device scope")
	}
}

func quotaTestApp(t *testing.T) *mobileApp {
	root := &mobileApp{mobileShared: newMobileShared(), model: app.NewModel()}
	root.rootDirectory = t.TempDir()
	for _, id := range []string{"device1", "device2"} {
		dev := &mobileApp{mobileShared: root.mobileShared, owner: root, model: app.NewModel(), controller: app.NewController("")}
		root.poolDevices[id] = dev
		dev.endpoint.DeviceID = id
		dev.model.Snapshot.DeviceID = id
		dev.model.Connected = true
		dev.model.WorkerMinor = protocol.Minor
		dev.model.Readiness.Harnesses = []domain.HarnessInfo{{ID: "p", Name: "Review", Profile: &domain.AgentProfile{ID: "p", HarnessID: domain.QuotaKindCodex, Mode: domain.AgentProfileAccount}}}
	}
	return root
}

func TestMobileParityQuota(t *testing.T) {
	root := quotaTestApp(t)
	choices := root.quotaChoices()
	if len(choices) != 2 || findQuotaSelection(choices, choices[1]) != 1 {
		t.Fatal("profiles collided", choices)
	}
	if err := root.saveQuotaSelection(choices); err != nil {
		t.Fatal(err)
	}
	root.quotaProfiles = nil
	if err := root.loadQuotaSelection(); err != nil || len(root.quotaProfiles) != 2 {
		t.Fatal(err)
	}
	refresh := func(force bool) { root.fetchMobileQuotas(force, func() {}) }
	root.backgroundedAt = time.Now()
	refresh(true)
	first := root.poolDevices["device1"]
	second := root.poolDevices["device2"]
	if len(first.controller.Jobs) != 0 || len(second.controller.Jobs) != 0 {
		t.Fatal("polled in background")
	}
	root.backgroundedAt = time.Time{}
	second.model.Connected = false
	refresh(false)
	refresh(true)
	if len(first.controller.Jobs) != 1 || len(second.controller.Jobs) != 0 {
		t.Fatal("wrong device or duplicate request")
	}
	job := <-first.controller.Jobs
	if job.Method != "runtime.quota" || job.Input.(protocol.QuotaQuery).HarnessID != "p" {
		t.Fatal(job.Method)
	}
	rem := 0.0
	raw, _ := json.Marshal(protocol.QuotaResult{Snapshot: &domain.QuotaSnapshot{HarnessID: "p", Windows: []domain.QuotaWindow{{Label: "每周", RemainingPercent: &rem}}}})
	job.Apply(first.model, raw, nil)
	refresh(false)
	if len(first.controller.Jobs) != 0 {
		t.Fatal("ignored cache TTL")
	}
	refresh(true)
	if len(first.controller.Jobs) != 1 {
		t.Fatal("manual refresh did not send")
	}
	forced := <-first.controller.Jobs
	if !forced.Input.(protocol.QuotaQuery).Force {
		t.Fatal("missing force")
	}
	first.model.ConnectionEpoch = "new"
	forced.Apply(first.model, nil, nil)
	st := first.model.QuotaState(app.QuotaTarget{ProfileID: "p"})
	if st == nil || st.Snapshot == nil || st.Loading || st.Error != "" {
		t.Fatal("lost state", st)
	}
	view := ui.NewTester(func() { ui.Column().Children(func() { mobileQuotaSummary(st, "设备离线") }) }, 370, 700)
	defer view.Close()
	if !view.HasText("剩余 0%") || !view.HasText("设备离线") {
		t.Fatal(view.Texts())
	}
}

func TestMobileQuotaPullToRefresh(t *testing.T) {
	root := quotaTestApp(t)
	var req mobileRequest
	view := ui.NewTester(func() { root.quotaPageBody(nil, &req, req.bump) }, 390, 780)
	defer view.Close()
	view.Advance(time.Second)
	if !view.HasText("选择 Profile") {
		t.Fatal(view.Texts())
	}
	root.quotaProfiles = root.quotaChoices()
	first, second := root.poolDevices["device1"], root.poolDevices["device2"]
	rem := 80.0
	snapshot := domain.QuotaSnapshot{HarnessID: "p", Kind: domain.QuotaKindCodex, Windows: []domain.QuotaWindow{{Label: "每周", RemainingPercent: &rem}}}
	first.model.ReceiveQuotaPush("", snapshot, time.Now())
	req.bump()
	view.Frame()
	if slices.Contains(view.Texts(), "刷新") || !view.HasText("剩余 80%") {
		t.Fatalf("unexpected controls: %v", view.Texts())
	}
	before := stableNodeID(t, view, "剩余 80%")
	req.bump()
	view.Frame()
	if before != stableNodeID(t, view, "剩余 80%") {
		t.Fatal("poll rebuilt unchanged quota")
	}
	pull := func() {
		view.FingerDown(ui.Point{X: 170, Y: 180})
		view.FingerMove(ui.Point{X: 170, Y: 210})
		view.FingerMove(ui.Point{X: 170, Y: 500})
		view.FingerUp(ui.Point{X: 170, Y: 500})
		view.Frame()
	}
	pull()
	take := func(dev *mobileApp) app.Job {
		t.Helper()
		if len(dev.controller.Jobs) != 1 {
			t.Fatalf("expected one job on %s, got %d: %v", dev.endpoint.DeviceID, len(dev.controller.Jobs), view.Texts())
		}
		job := <-dev.controller.Jobs
		if job.Method != "runtime.quota" || !job.Input.(protocol.QuotaQuery).Force {
			t.Fatalf("expected forced quota refresh: %v", job.Input)
		}
		return job
	}
	one, two := take(first), take(second)
	one.Apply(first.model, nil, errors.New("暂时不可用"))
	view.Advance(time.Second)
	if !view.HasText("剩余 80%") || !view.HasText("正在刷新…") {
		t.Fatalf("missing cache or loading state: %v", view.Texts())
	}
	pull()
	if len(first.controller.Jobs)+len(second.controller.Jobs) != 0 {
		t.Fatal("second pull during batch sent duplicate jobs")
	}
	raw, _ := json.Marshal(protocol.QuotaResult{Snapshot: &snapshot})
	two.Apply(second.model, raw, nil)
	view.Advance(2 * time.Second)
	pull()
	retry, next := take(first), take(second)
	if view.HasText("正在刷新…") {
		t.Fatal("loading inserted extra lines above cached quotas")
	}
	retry.Apply(first.model, raw, nil)
	next.Apply(second.model, raw, nil)
	view.Advance(2 * time.Second)
	if view.HasText("正在刷新…") || view.HasText("暂时不可用") || !view.HasText("剩余 80%") {
		t.Fatalf("refresh did not settle: %v", view.Texts())
	}
}
