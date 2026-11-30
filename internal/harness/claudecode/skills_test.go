package claudecode

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"shioji/internal/domain"
	"shioji/internal/harness"
)

func writeSkillFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name, "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestClaudeDiscoversInstalledUserSkillsAndSymlinks(t *testing.T) {
	userHome := t.TempDir()
	privateProfiles := filepath.Join(t.TempDir(), "agent-profiles")
	profileHome := filepath.Join(privateProfiles, "profile-1")
	if err := os.MkdirAll(profileHome, 0700); err != nil {
		t.Fatal(err)
	}
	workspace := t.TempDir()
	externalHome := filepath.Join(userHome, ".claude")
	externalSkills := filepath.Join(externalHome, "skills")
	sharedSkills := filepath.Join(userHome, ".agents", "skills")

	writeSkillFile(t, filepath.Join(profileHome, "skills"), "override", "---\nname: override\ndescription: Profile override\n---\nProfile body")
	writeSkillFile(t, externalSkills, "override", "---\nname: override\ndescription: External duplicate\n---\nExternal body")
	writeSkillFile(t, externalSkills, "direct-user", "---\nname: direct-user\ndescription: Installed directly\n---\nDirect instructions")
	writeSkillFile(t, sharedSkills, "shared-rel", "---\nname: shared-rel\nversion: 1.0.0\nlicense: MIT\nmetadata:\n  author: team\n  nested: value\ndescription: >\n  Shared skill via\n  relative symlink\n---\nUse `Sheet1!` and `!` safely.\n```bash\necho $(date)\n```\n!!!Important!!!")
	writeSkillFile(t, sharedSkills, "shared-abs", "---\nname: shared-abs\ndescription: Shared skill via absolute symlink\n---\nAbsolute symlink instructions")
	writeSkillFile(t, filepath.Join(workspace, ".claude", "skills"), "project-only", "---\nname: project-only\ndescription: Project skill\n---\nProject body")

	if err := os.Symlink(filepath.Join("..", "..", ".agents", "skills", "shared-rel"), filepath.Join(externalSkills, "shared-rel")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(sharedSkills, "shared-abs"), filepath.Join(externalSkills, "shared-abs")); err != nil {
		t.Fatal(err)
	}

	r := runtime{home: profileHome, externalHome: externalHome, userHome: userHome, privateProfiles: privateProfiles}
	launch := domain.LaunchContext{CWD: workspace, AdditionalDirectories: []string{workspace}}

	catalog, err := r.Skills(context.Background(), launch)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]domain.Skill{}
	for _, s := range catalog.Skills {
		byName[s.Name] = s
	}
	for _, want := range []string{"override", "direct-user", "shared-rel", "shared-abs", "project-only"} {
		if _, ok := byName[want]; !ok {
			t.Fatalf("missing expected enabled skill %q in %+v", want, catalog.Skills)
		}
	}
	if got := byName["shared-rel"].Description; got != "Shared skill via relative symlink" {
		t.Fatalf("unexpected multiline description: %q", got)
	}
	if got := byName["override"].Description; got != "Profile override" {
		t.Fatalf("profile skill should override external skill, got %q", got)
	}

	inventory, err := r.SkillInventory(context.Background(), launch)
	if err != nil {
		t.Fatal(err)
	}
	if len(inventory.Entries) != 6 {
		t.Fatalf("expected 6 inventory entries (including shadowed override, deduplicated workspace), got %d: %+v", len(inventory.Entries), inventory.Entries)
	}
	var externalOverride, profileOverride, sharedRelEntry domain.ManagedSkill
	for _, e := range inventory.Entries {
		switch {
		case e.Name == "override" && e.Directory == filepath.Join(profileHome, "skills"):
			profileOverride = e
		case e.Name == "override" && e.Directory == externalSkills:
			externalOverride = e
		case e.Name == "shared-rel":
			sharedRelEntry = e
		}
		if e.Name == "direct-user" || e.Name == "shared-rel" || e.Name == "shared-abs" {
			if e.Directory != externalSkills || e.Scope != domain.SkillUser {
				t.Fatalf("expected grouped external directory %q and user scope for %s, got dir=%q scope=%q", externalSkills, e.Name, e.Directory, e.Scope)
			}
		}
	}
	if externalOverride.Enabled || externalOverride.CanEnable || externalOverride.ReadOnlyReason == "" {
		t.Fatalf("shadowed external skill should be disabled and read-only: %+v", externalOverride)
	}
	if !sharedRelEntry.Enabled || !sharedRelEntry.CanEnable {
		t.Fatalf("symlinked skill should be enabled: %+v", sharedRelEntry)
	}

	// Preparing a symlinked external skill stages a private plugin in profileHome.
	session := domain.Session{Context: launch}
	prepared, err := r.prepareInput(context.Background(), session, harness.TurnInput{
		Text:   "run skill",
		Skills: []domain.SkillReference{sharedRelEntry.SkillReference},
	})
	if err != nil || len(prepared.Plugins) != 1 || !strings.HasSuffix(prepared.Command, ":shared-rel") {
		t.Fatalf("failed to prepare symlinked external skill: %+v %v", prepared, err)
	}

	// Disabling profile override stores state in profileHome and unblocks external override.
	if _, err := r.ChangeSkill(context.Background(), launch, domain.SkillChange{
		ID: profileOverride.ID, Revision: inventory.Revision, Enabled: false,
	}); err != nil {
		t.Fatal(err)
	}
	catalog, err = r.Skills(context.Background(), launch)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range catalog.Skills {
		if s.Name == "override" && s.Description != "External duplicate" {
			t.Fatalf("expected external override after disabling profile override, got %q", s.Description)
		}
	}
}

func TestClaudeSymlinkedSkillsRootInsideUserHome(t *testing.T) {
	userHome := t.TempDir()
	profileHome := t.TempDir()
	externalHome := filepath.Join(userHome, ".claude")
	sharedSkills := filepath.Join(userHome, ".agents", "skills")

	writeSkillFile(t, sharedSkills, "root-linked", "---\nname: root-linked\ndescription: Linked skills dir\n---\nInstructions")
	if err := os.MkdirAll(externalHome, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(sharedSkills, filepath.Join(externalHome, "skills")); err != nil {
		t.Fatal(err)
	}

	r := runtime{home: profileHome, externalHome: externalHome, userHome: userHome}
	catalog, err := r.Skills(context.Background(), domain.LaunchContext{})
	if err != nil {
		t.Fatal(err)
	}
	if len(catalog.Skills) != 1 || catalog.Skills[0].Name != "root-linked" {
		t.Fatalf("expected root-linked skill, got %+v", catalog.Skills)
	}
}

func TestClaudeSkillSymlinkContainment(t *testing.T) {
	userHome := t.TempDir()
	outside := t.TempDir()
	privateProfiles := filepath.Join(userHome, "Library", "Application Support", "Shioji", "worker", "agent-profiles")
	profileHome := filepath.Join(privateProfiles, "profile-1")
	otherProfile := filepath.Join(privateProfiles, "profile-2")
	externalHome := filepath.Join(userHome, ".claude")
	externalSkills := filepath.Join(externalHome, "skills")
	workspace := t.TempDir()

	if err := os.MkdirAll(profileHome, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(externalSkills, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(profileHome, "skills"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(workspace, ".claude", "skills"), 0700); err != nil {
		t.Fatal(err)
	}

	// Targets that MUST be blocked:
	writeSkillFile(t, outside, "outside-skill", "---\nname: outside-skill\ndescription: Outside user home\n---\nEscaped")
	writeSkillFile(t, otherProfile, "private-skill", "---\nname: private-skill\ndescription: Private profile\n---\nSecret")
	writeSkillFile(t, filepath.Join(userHome, ".agents", "skills"), "user-shared", "---\nname: user-shared\ndescription: User shared\n---\nUser body")
	// Intra-workspace target that MUST be allowed:
	writeSkillFile(t, filepath.Join(workspace, "shared-skills"), "intra-project", "---\nname: intra-project\ndescription: Inside workspace\n---\nWorkspace body")

	// 1. External user skill linking outside userHome -> blocked
	if err := os.Symlink(filepath.Join(outside, "outside-skill"), filepath.Join(externalSkills, "ext-outside")); err != nil {
		t.Fatal(err)
	}
	// 2. External user skill linking into Shioji privateProfiles -> blocked
	if err := os.Symlink(filepath.Join(otherProfile, "private-skill"), filepath.Join(externalSkills, "ext-private")); err != nil {
		t.Fatal(err)
	}
	// 3. External user skill whose SKILL.md is a symlink outside userHome -> blocked
	if err := os.MkdirAll(filepath.Join(externalSkills, "ext-doc-escape"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "outside-skill", "SKILL.md"), filepath.Join(externalSkills, "ext-doc-escape", "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	// 4. Profile skill linking outside profileHome -> blocked
	if err := os.Symlink(filepath.Join(outside, "outside-skill"), filepath.Join(profileHome, "skills", "prof-escape")); err != nil {
		t.Fatal(err)
	}
	// 5. Project skill linking outside workspace (even into userHome) -> blocked
	if err := os.Symlink(filepath.Join(userHome, ".agents", "skills", "user-shared"), filepath.Join(workspace, ".claude", "skills", "proj-escape")); err != nil {
		t.Fatal(err)
	}
	// 6. Project skill linking inside workspace -> allowed
	if err := os.Symlink(filepath.Join("..", "..", "shared-skills", "intra-project"), filepath.Join(workspace, ".claude", "skills", "intra-project")); err != nil {
		t.Fatal(err)
	}

	r := runtime{home: profileHome, externalHome: externalHome, userHome: userHome, privateProfiles: privateProfiles}
	inventory, err := r.SkillInventory(context.Background(), domain.LaunchContext{CWD: workspace})
	if err != nil {
		t.Fatal(err)
	}
	if len(inventory.Entries) != 1 || inventory.Entries[0].Name != "intra-project" {
		t.Fatalf("expected only intra-project skill, got %+v", inventory.Entries)
	}
}

func TestClaudeSkillFrontmatterAndDynamicCommands(t *testing.T) {
	home := t.TempDir()
	skillsDir := filepath.Join(home, "skills")

	writeSkillFile(t, skillsDir, "safe-meta", "\xef\xbb\xbf---\nname: safe-meta\ndescription: |-\n  Line one\n  Line two\nversion: 2.1.0\nlicense: Apache-2.0\ncompatibility: claude-code\nauthor: Shioji\ntags:\n  - docs\nmetadata:\n  source: internal\n---\nUse `Sheet1!` and `` `!` ``.\n!!!Warning!!!\n```bash\nOUT=$(echo hi)\n```")
	writeSkillFile(t, skillsDir, "unsafe-hooks", "---\nname: unsafe-hooks\ndescription: Has hooks\nhooks:\n  PreToolUse: echo hi\n---\nBody text")
	writeSkillFile(t, skillsDir, "unsafe-tools", "---\nname: unsafe-tools\ndescription: Has allowed tools\nallowed-tools: Bash(*)\n---\nBody text")
	writeSkillFile(t, skillsDir, "unsafe-inline", "---\nname: unsafe-inline\ndescription: Inline command\n---\nRun !`git status` first")
	writeSkillFile(t, skillsDir, "unsafe-unbalanced", "---\nname: unsafe-unbalanced\ndescription: Crafted backtick\n---\n` !`id`")
	writeSkillFile(t, skillsDir, "unsafe-fenced-bang", "---\nname: unsafe-fenced-bang\ndescription: Fenced bang\n---\n```!\ngit status\n```")
	writeSkillFile(t, skillsDir, "unsafe-bang-fenced", "---\nname: unsafe-bang-fenced\ndescription: Bang fenced\n---\n!```\ngit status\n```")
	writeSkillFile(t, skillsDir, "leaks-key", "---\nname: leaks-key\ndescription: Leaks API key\n---\nsecret-api-key-value")

	r := runtime{home: home, config: configuration{Key: "secret-api-key-value"}}
	inventory, err := r.SkillInventory(context.Background(), domain.LaunchContext{})
	if err != nil {
		t.Fatal(err)
	}
	entries := map[string]domain.ManagedSkill{}
	for _, e := range inventory.Entries {
		entries[e.Name] = e
	}

	safe := entries["safe-meta"]
	if !safe.Enabled || !safe.CanEnable || safe.Description != "Line one Line two" {
		t.Fatalf("safe-meta should be enabled with parsed description: %+v", safe)
	}
	for _, name := range []string{"unsafe-hooks", "unsafe-tools", "unsafe-inline", "unsafe-unbalanced", "unsafe-fenced-bang", "unsafe-bang-fenced", "leaks-key"} {
		e, ok := entries[name]
		if !ok {
			t.Fatalf("missing inventory entry %q", name)
		}
		if e.Enabled || e.CanEnable || e.ReadOnlyReason == "" {
			t.Fatalf("%s should be marked read-only/unsafe: %+v", name, e)
		}
	}

	// Read-only skills can still be inspected unless they contain the profile's API key.
	doc, err := r.ReadSkill(context.Background(), domain.LaunchContext{}, entries["unsafe-hooks"].ID)
	if err != nil || doc.Text != "Body text" {
		t.Fatalf("expected readable body for unsafe-hooks, got %+v %v", doc, err)
	}
	if _, err := r.ReadSkill(context.Background(), domain.LaunchContext{}, entries["leaks-key"].ID); err == nil {
		t.Fatal("skill containing API key must not be readable")
	}
}
