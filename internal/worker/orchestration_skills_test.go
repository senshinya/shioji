package worker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"shioji/internal/domain"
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

	// Built-in defaults for all three playbooks explicitly require orch_delegate and mention isolation="shared".
	for _, name := range []string{"committee", "advisor", "feature-team"} {
		tpl, ok := builtInTeamSkillTemplate(name)
		if !ok {
			t.Fatalf("missing built-in template %q", name)
		}
		for _, want := range []string{"orch_delegate", "Agent", `isolation="shared"`} {
			if !strings.Contains(tpl.Markdown, want) {
				t.Fatalf("built-in %q playbook missing %q:\n%s", name, want, tpl.Markdown)
			}
		}
	}
}
