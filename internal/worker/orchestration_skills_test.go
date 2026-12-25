package worker

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"shioji/internal/domain"
	"shioji/internal/harness"
	"shioji/internal/protocol"
)

func TestTeamSkillEnableToggleAndSlashFiltering(t *testing.T) {
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	if err := os.MkdirAll(repo, 0755); err != nil {
		t.Fatal(err)
	}
	srv := &Server{config: Config{Directory: dir}}
	srv.ensureBuiltInTeamSkills()

	// All built-in team skills start enabled and toggleable.
	managed := srv.managedTeamSkills(nil)
	if len(managed) < 3 {
		t.Fatalf("expected >=3 built-in team skills, got %d", len(managed))
	}
	for _, entry := range managed {
		if !entry.CanEnable || !entry.Enabled {
			t.Fatalf("expected built-in team skill %q enabled & toggleable, got %+v", entry.Name, entry)
		}
	}

	// Disable built-in advisor at user scope.
	rev := srv.combineSkillRevision("base-1")
	res, err := srv.changeTeamSkillEnabled(protocol.SkillManagementInput{
		HarnessID: "codex",
		SkillChange: domain.SkillChange{
			ID:       teamSkillIDPrefix + "advisor",
			Revision: rev,
			Enabled:  false,
		},
	}, nil, rev)
	if err != nil || !res.Saved || res.Enabled {
		t.Fatalf("disable advisor failed: %+v err=%v", res, err)
	}

	// Stale revision must be rejected.
	if _, err := srv.changeTeamSkillEnabled(protocol.SkillManagementInput{
		HarnessID:   "codex",
		SkillChange: domain.SkillChange{ID: teamSkillIDPrefix + "advisor", Revision: rev, Enabled: true},
	}, nil, srv.combineSkillRevision("base-1")); err == nil {
		t.Fatal("expected stale revision to be rejected")
	}

	// Re-seeding built-ins (worker restart) must NOT re-enable disabled advisor.
	srv.ensureBuiltInTeamSkills()
	for _, sk := range srv.teamSkillSummaries(nil) {
		if sk.Name == "advisor" {
			t.Fatal("disabled team skill advisor should be hidden from slash menu summaries")
		}
	}
	var advisorFound bool
	for _, entry := range srv.managedTeamSkills(nil) {
		if entry.Name == "advisor" {
			advisorFound = true
			if entry.Enabled || !entry.CanEnable {
				t.Fatalf("expected advisor to remain visible with Enabled=false, CanEnable=true, got %+v", entry)
			}
		}
	}
	if !advisorFound {
		t.Fatal("disabled advisor must remain listed in Skill management so it can be re-enabled")
	}

	// Re-enabling restores advisor to slash menu discovery.
	rev2 := srv.combineSkillRevision("base-1")
	res, err = srv.changeTeamSkillEnabled(protocol.SkillManagementInput{
		HarnessID:   "codex",
		SkillChange: domain.SkillChange{ID: teamSkillIDPrefix + "advisor", Revision: rev2, Enabled: true},
	}, nil, rev2)
	if err != nil || !res.Saved || !res.Enabled {
		t.Fatalf("re-enable advisor failed: %+v err=%v", res, err)
	}
	var restored bool
	for _, sk := range srv.teamSkillSummaries(nil) {
		if sk.Name == "advisor" {
			restored = true
		}
	}
	if !restored {
		t.Fatal("expected re-enabled advisor to reappear in slash menu summaries")
	}

	// Project-scoped team skill toggling is isolated to workspace scope.
	projDir := filepath.Join(repo, ".shioji", "team-skills", "my-release")
	if err := os.MkdirAll(projDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projDir, "SKILL.md"), []byte("---\nname: my-release\ndescription: release\n---\n\ncheck"), 0600); err != nil {
		t.Fatal(err)
	}
	rev3 := srv.combineSkillRevision("base-1")
	if _, err := srv.changeTeamSkillEnabled(protocol.SkillManagementInput{
		WorkspaceID: "ws-1",
		HarnessID:   "codex",
		SkillChange: domain.SkillChange{ID: teamSkillIDPrefix + "my-release", Revision: rev3, Enabled: false},
	}, []string{repo}, rev3); err != nil {
		t.Fatalf("disable project team skill failed: %v", err)
	}
	for _, sk := range srv.teamSkillSummaries([]string{repo}) {
		if sk.Name == "my-release" {
			t.Fatal("disabled project team skill should be omitted from workspace slash menu")
		}
	}
}

func TestBuiltInTeamSkillsRequireOrchDelegateAndUpgradeLegacyDefaults(t *testing.T) {
	dir := t.TempDir()
	srv := &Server{config: Config{Directory: dir}}

	// Seed an unmodified legacy committee playbook and a user-edited advisor playbook.
	committeeTpl, ok := builtInTeamSkillTemplate("committee")
	if !ok || len(committeeTpl.LegacyMarkdown) == 0 {
		t.Fatal("expected legacy committee template")
	}
	committeePath := filepath.Join(dir, "team-skills", "committee", "SKILL.md")
	advisorPath := filepath.Join(dir, "team-skills", "advisor", "SKILL.md")
	for _, p := range []string{committeePath, advisorPath} {
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(committeePath, []byte(committeeTpl.LegacyMarkdown[0]), 0600); err != nil {
		t.Fatal(err)
	}
	customAdvisor := "---\nname: advisor\ndescription: custom\n---\n\nmy custom advisor\n"
	if err := os.WriteFile(advisorPath, []byte(customAdvisor), 0600); err != nil {
		t.Fatal(err)
	}

	srv.ensureBuiltInTeamSkills()

	// Unmodified legacy committee playbook is upgraded to require orch_delegate and prefer isolation="shared".
	gotCommittee, err := os.ReadFile(committeePath)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"orch_delegate", "Agent", `isolation="shared"`} {
		if !strings.Contains(string(gotCommittee), want) {
			t.Fatalf("upgraded committee playbook missing %q:\n%s", want, string(gotCommittee))
		}
	}

	// User-edited advisor playbook is preserved intact.
	gotAdvisor, err := os.ReadFile(advisorPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotAdvisor) != customAdvisor {
		t.Fatalf("ensureBuiltInTeamSkills overwrote user-edited advisor playbook:\n%s", string(gotAdvisor))
	}

	// Built-in defaults for all three playbooks explicitly require orch_delegate,
	// forbid silent fallback to built-in Agent when orch tools are unavailable, and mention isolation="shared".
	for _, name := range []string{"committee", "advisor", "feature-team"} {
		tpl, ok := builtInTeamSkillTemplate(name)
		if !ok {
			t.Fatalf("missing built-in template %q", name)
		}
		for _, want := range []string{"orch_delegate", "Agent", `isolation="shared"`, "严禁静默降级"} {
			if !strings.Contains(tpl.Markdown, want) {
				t.Fatalf("built-in %q playbook missing %q:\n%s", name, want, tpl.Markdown)
			}
		}
		// Every legacy version must auto-upgrade when unmodified.
		for i, legacy := range tpl.LegacyMarkdown {
			upgradeDir := t.TempDir()
			upgradeSrv := &Server{config: Config{Directory: upgradeDir}}
			p := filepath.Join(upgradeDir, "team-skills", name, "SKILL.md")
			if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(legacy), 0600); err != nil {
				t.Fatal(err)
			}
			upgradeSrv.ensureBuiltInTeamSkills()
			got, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tpl.Markdown {
				t.Fatalf("legacy %s[%d] was not upgraded to current built-in markdown", name, i)
			}
		}
	}
}

type orchTrackingHarness struct {
	memoryHarness
	mu     *sync.Mutex
	starts *[]harness.StartOptions
}

type orchTrackingRuntime struct {
	*memoryRuntime
}

func (r *orchTrackingRuntime) Readiness() domain.Readiness {
	ready := r.memoryRuntime.Readiness()
	ready.Capabilities.Skills = true
	ready.Capabilities.Steer = true
	for i := range ready.Harnesses {
		ready.Harnesses[i].Capabilities.Skills = true
		ready.Harnesses[i].Capabilities.Steer = true
	}
	return ready
}

func (r *orchTrackingRuntime) Steer(context.Context, domain.Session, string, string, harness.TurnInput) error {
	return nil
}

func (r *orchTrackingRuntime) Skills(context.Context, domain.LaunchContext) (domain.SkillCatalog, error) {
	return domain.SkillCatalog{}, nil
}

func (a orchTrackingHarness) Start(ctx context.Context, options harness.StartOptions) (harness.Runtime, error) {
	if !options.CatalogOnly {
		a.mu.Lock()
		*a.starts = append(*a.starts, options)
		a.mu.Unlock()
	}
	base, err := a.memoryHarness.Start(ctx, options)
	if err != nil {
		return nil, err
	}
	return &orchTrackingRuntime{memoryRuntime: base.(*memoryRuntime)}, nil
}

func TestNewSessionMountsOrchestrationByDefaultAndReusesRuntimeForTeamSkills(t *testing.T) {
	var mu sync.Mutex
	var starts []harness.StartOptions
	s, ws := memoryWorker(t, orchTrackingHarness{
		memoryHarness: memoryHarness{id: "orchtrack", hold: true},
		mu:            &mu,
		starts:        &starts,
	})

	// Turn 1: ordinary prompt without team skill -> runtime ALREADY mounts Orchestration by default.
	op1, err := s.submit(domain.Submission{
		HarnessID:   "orchtrack",
		OperationID: "op-plain-1",
		WorkspaceID: ws.ID,
		Text:        "first turn",
		Config:      domain.RunConfig{Model: "orchtrack-model", Permission: "limited"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := awaitReceipt(t, s, "op-plain-1"); got.State != "confirmed" {
		t.Fatalf("op-plain-1 state = %+v", got)
	}
	mu.Lock()
	if len(starts) != 1 || starts[0].Orchestration == nil || starts[0].CallerSessionID != op1.SessionID {
		mu.Unlock()
		t.Fatalf("turn 1 starts = %d orch=%v caller=%q, want 1 with Orchestration mounted for %s",
			len(starts), len(starts) > 0 && starts[0].Orchestration != nil, func() string {
				if len(starts) > 0 {
					return starts[0].CallerSessionID
				}
				return ""
			}(), op1.SessionID)
	}
	mu.Unlock()

	// Steering a team skill into the running turn works immediately because shioji_orch is already mounted.
	d, err := s.store.Session(op1.SessionID, 0, 10)
	if err != nil || len(d.Turns) == 0 {
		t.Fatalf("load session turns: %+v err=%v", d, err)
	}
	if _, err := s.steer(protocol.SteerInput{
		TurnID: d.Turns[0].ID,
		Input: domain.Submission{
			SessionID:   op1.SessionID,
			OperationID: "op-steer-team",
			WorkspaceID: ws.ID,
			Text:        "review now",
			Skills:      []domain.SkillReference{{ID: "shioji:team:committee", Name: "committee"}},
			Config:      domain.RunConfig{Model: "orchtrack-model", Permission: "limited"},
		},
	}); err != nil {
		t.Fatalf("expected team steer on default-orchestration runtime to succeed, got %v", err)
	}
	if got := awaitReceipt(t, s, "op-steer-team"); got.State != "confirmed" {
		t.Fatalf("op-steer-team state = %+v", got)
	}

	// Complete Turn 1 so the session is idle while keeping its runtime warm.
	firstRT := s.currentRuntime(op1.SessionID).(*orchTrackingRuntime)
	if err := firstRT.options.OnEvent(domain.Event{
		SessionID: op1.SessionID,
		Type:      "turn",
		Turn:      &domain.Turn{ID: d.Turns[0].ID, Status: domain.ExecutionCompleted},
	}); err != nil {
		t.Fatal(err)
	}

	// Turn 2: submitting a team skill on the warm session reuses the same runtime without cold-restarting.
	if _, err := s.submit(domain.Submission{
		SessionID:   op1.SessionID,
		HarnessID:   "orchtrack",
		OperationID: "op-team-2",
		WorkspaceID: ws.ID,
		Text:        "review fix plan",
		Skills:      []domain.SkillReference{{ID: "shioji:team:committee", Name: "committee"}},
		Config:      domain.RunConfig{Model: "orchtrack-model", Permission: "limited"},
	}); err != nil {
		t.Fatal(err)
	}
	if got := awaitReceipt(t, s, "op-team-2"); got.State != "confirmed" {
		t.Fatalf("op-team-2 state = %+v", got)
	}
	if s.currentRuntime(op1.SessionID) != firstRT {
		t.Fatal("expected warm session with default orchestration to reuse existing runtime")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(starts) != 1 {
		t.Fatalf("turn 2 unnecessarily restarted runtime: starts=%d, want 1", len(starts))
	}
}

func TestManageSkillsEmptyHarnessListsReadsAndTogglesDeviceTeamSkills(t *testing.T) {
	dir := t.TempDir()
	srv := &Server{config: Config{Directory: dir}}
	srv.ensureBuiltInTeamSkills()

	rawInv, err := srv.manageSkills("runtime.skills.list", protocol.SkillManagementInput{})
	if err != nil {
		t.Fatalf("manageSkills list with empty harness failed: %v", err)
	}
	inv, ok := rawInv.(domain.SkillInventory)
	if !ok || inv.Revision == "" || len(inv.Entries) < 3 {
		t.Fatalf("unexpected team-only inventory: %+v", rawInv)
	}
	for _, entry := range inv.Entries {
		if !entry.Team {
			t.Fatalf("expected only team skills, got %+v", entry)
		}
	}

	rawDoc, err := srv.manageSkills("runtime.skills.read", protocol.SkillManagementInput{
		SkillChange: domain.SkillChange{ID: teamSkillIDPrefix + "advisor"},
	})
	if err != nil {
		t.Fatalf("manageSkills read team skill failed: %v", err)
	}
	doc, ok := rawDoc.(domain.SkillDocument)
	if !ok || doc.ID != teamSkillIDPrefix+"advisor" || !strings.Contains(doc.Text, "orch_delegate") {
		t.Fatalf("unexpected team skill doc: %+v", rawDoc)
	}
	if _, err := srv.manageSkills("runtime.skills.read", protocol.SkillManagementInput{
		SkillChange: domain.SkillChange{ID: "non-team-skill"},
	}); err == nil {
		t.Fatal("expected non-team skill read with empty harness to fail")
	}

	rawChange, err := srv.manageSkills("runtime.skills.change", protocol.SkillManagementInput{
		SkillChange: domain.SkillChange{
			ID:       teamSkillIDPrefix + "advisor",
			Revision: inv.Revision,
			Enabled:  false,
		},
	})
	if err != nil {
		t.Fatalf("manageSkills disable team skill failed: %v", err)
	}
	res := rawChange.(domain.SkillChangeResult)
	if !res.Saved || res.Enabled {
		t.Fatalf("unexpected change result: %+v", res)
	}
	if _, err := srv.manageSkills("runtime.skills.change", protocol.SkillManagementInput{
		SkillChange: domain.SkillChange{
			ID:       teamSkillIDPrefix + "advisor",
			Revision: inv.Revision,
			Enabled:  true,
		},
	}); err == nil {
		t.Fatal("expected stale revision to fail")
	}
	if _, err := srv.manageSkills("runtime.skills.change", protocol.SkillManagementInput{
		SkillChange: domain.SkillChange{
			ID:       "non-team-skill",
			Revision: srv.combineSkillRevision("team"),
			Enabled:  false,
		},
	}); err == nil {
		t.Fatal("expected non-team skill change with empty harness to fail")
	}
}

func TestTeamSkillCreateOnlyAndCheckedRemoval(t *testing.T) {
	s := &Server{config: Config{Directory: t.TempDir()}}
	in := domain.TeamSkillSaveInput{Name: "review-change", Scope: domain.SkillUser, Content: "v1", CreateOnly: true}
	entry, err := s.saveTeamSkill(in)
	if err != nil {
		t.Fatal(err)
	}
	in.Content = "v2"
	if _, err = s.saveTeamSkill(in); err == nil {
		t.Fatal("overwrote existing playbook")
	}
	del := domain.TeamSkillDeleteInput{Scope: in.Scope, Name: in.Name, ExpectedPath: entry.Path + ".moved"}
	if err = s.deleteTeamSkill(del); err == nil {
		t.Fatal("removed a different path")
	}
	if b, err := os.ReadFile(entry.Path); err != nil || string(b) != "v1" {
		t.Fatalf("%s: %v", b, err)
	}
	del.ExpectedPath = entry.Path
	if err = s.deleteTeamSkill(del); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(entry.Path); !os.IsNotExist(err) {
		t.Fatal("file remains")
	}
	in.Name = "feature-team"
	if _, err = s.saveTeamSkill(in); err == nil {
		t.Fatal("created built-in replacement")
	}
}
