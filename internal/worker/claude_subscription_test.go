package worker

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"shioji/internal/domain"
	"shioji/internal/harness"
	"shioji/internal/managedexec"
	"shioji/internal/protocol"
)

type claudeSubscriptionTestRuntime struct {
	*memoryRuntime
	account *domain.RuntimeAccount
}

func (r *claudeSubscriptionTestRuntime) Readiness() domain.Readiness {
	ready := r.memoryRuntime.Readiness()
	ready.Account = r.account
	for i := range ready.Harnesses {
		ready.Harnesses[i].Account = r.account
	}
	return ready
}

type claudeSubscriptionTestHarness struct {
	memoryHarness
	account      *domain.RuntimeAccount
	startErr     error
	installation domain.RuntimeInstallation
	quotaSnap    domain.QuotaSnapshot
	quotaErr     error
	onSignIn     func(context.Context, domain.SignInMethod, func(domain.RuntimeSetupProgress)) (harness.SignIn, domain.SignInChallenge, error)
	onRepair     func(context.Context, func(domain.RuntimeSetupProgress)) (domain.Readiness, error)
	repaired     *bool
}

func (a claudeSubscriptionTestHarness) Descriptor() domain.HarnessDescriptor {
	id := a.id
	if id == "" {
		id = domain.AgentClaude
	}
	return domain.HarnessDescriptor{ID: id, Name: "Claude Code", Icon: "claude"}
}

func (a claudeSubscriptionTestHarness) ProfileModes() []domain.AgentProfileMode {
	if a.id != "" && a.id != domain.AgentClaude {
		return nil
	}
	return []domain.AgentProfileMode{domain.AgentProfileAccount}
}

func (a claudeSubscriptionTestHarness) WithAgentProfile(id, _ string, _ string, mode domain.AgentProfileMode) (harness.Adapter, error) {
	if mode != domain.AgentProfileAccount {
		return nil, harness.Unsupported("agent-profile")
	}
	a.id = id
	return a, nil
}

func (a claudeSubscriptionTestHarness) Installation() domain.RuntimeInstallation {
	return a.installation
}

func (a claudeSubscriptionTestHarness) WithExecutable(string) (harness.Adapter, error) {
	return a, nil
}

func (a claudeSubscriptionTestHarness) Start(ctx context.Context, opts harness.StartOptions) (harness.Runtime, error) {
	if a.startErr != nil {
		return nil, a.startErr
	}
	r, err := a.memoryHarness.Start(ctx, opts)
	if err != nil {
		return nil, err
	}
	return &claudeSubscriptionTestRuntime{
		memoryRuntime: r.(*memoryRuntime),
		account:       a.account,
	}, nil
}

func (a claudeSubscriptionTestHarness) BeginSignIn(ctx context.Context, method domain.SignInMethod) (harness.SignIn, domain.SignInChallenge, error) {
	return a.BeginSignInWithProgress(ctx, method, nil)
}

func (a claudeSubscriptionTestHarness) BeginSignInWithProgress(ctx context.Context, method domain.SignInMethod, progress func(domain.RuntimeSetupProgress)) (harness.SignIn, domain.SignInChallenge, error) {
	if a.onSignIn != nil {
		return a.onSignIn(ctx, method, progress)
	}
	return nil, domain.SignInChallenge{}, harness.Unsupported("sign-in")
}

func (a claudeSubscriptionTestHarness) RepairAPIRuntime(ctx context.Context, progress func(domain.RuntimeSetupProgress)) (domain.Readiness, error) {
	if a.repaired != nil {
		*a.repaired = true
	}
	if a.onRepair != nil {
		return a.onRepair(ctx, progress)
	}
	return domain.Readiness{
		HarnessID: a.Descriptor().ID,
		State:     domain.RuntimeReady,
		Account:   &domain.RuntimeAccount{Mode: "account", State: "authenticated", Label: "Claude Code"},
		Models:    []domain.Model{{ID: "claude-sonnet-4-6"}},
	}, nil
}

func (a claudeSubscriptionTestHarness) Quota(context.Context, *managedexec.Scope) (domain.QuotaSnapshot, error) {
	if a.quotaErr != nil {
		return domain.QuotaSnapshot{}, a.quotaErr
	}
	return a.quotaSnap, nil
}

func TestLegacyRuntimeSettingsDoesNotAutoAddAuthenticatedClaude(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "shioji-w-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	// Pre-populate runtime-settings.json with only codex selected (predates claude).
	raw, _ := json.Marshal(runtimeSettingsDocument{
		Version:  1,
		Paths:    map[string]string{},
		Selected: []string{"codex"},
	})
	if err := os.WriteFile(filepath.Join(dir, "runtime-settings.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}

	codexH := memoryHarness{id: "codex"}
	claudeH := claudeSubscriptionTestHarness{
		memoryHarness: memoryHarness{id: domain.AgentClaude},
		account:       &domain.RuntimeAccount{Mode: "account", State: "authenticated", Label: "Claude Code", Identity: "user@example.com"},
		installation:  domain.RuntimeInstallation{AutoInstall: true, NoReSignIn: true, SignInMethods: []domain.SignInMethod{domain.SignInBrowser}},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s, err := New(ctx, Config{Directory: dir, DefaultHarnessID: "codex", Harnesses: []harness.Adapter{codexH, claudeH}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	time.Sleep(100 * time.Millisecond)
	if s.agentEnabled(domain.AgentClaude) {
		t.Fatal("authenticated system claude must NOT be auto-enabled without explicit user addition")
	}
	if _, exists := s.systemAgentProfile(domain.AgentClaude); exists {
		t.Fatal("authenticated system claude must NOT be auto-registered in system-agent-profiles.json")
	}

	// Read-only probe detects native authentication without registering or enabling claude.
	probeBody, _ := json.Marshal(protocol.SystemProfileInput{HarnessID: domain.AgentClaude})
	probeAny, err := s.handle("runtime.profile.probe_system", probeBody)
	if err != nil {
		t.Fatalf("probe_system failed: %v", err)
	}
	probed, ok := probeAny.(domain.HarnessInfo)
	if !ok || probed.Account == nil || probed.Account.Identity != "user@example.com" {
		t.Fatalf("expected read-only probe to detect native account, got %+v", probeAny)
	}
	if s.agentEnabled(domain.AgentClaude) || probed.SystemProfile {
		t.Fatal("read-only probe must not enable or register claude")
	}

	// Explicit manual addition registers claude and enables it.
	addAny, err := s.handle("runtime.profile.add_system", probeBody)
	if err != nil {
		t.Fatalf("add_system failed: %v", err)
	}
	addRes, ok := addAny.(protocol.AgentSetupResult)
	if !ok || !addRes.Ready {
		t.Fatalf("unexpected add_system result: %+v", addAny)
	}
	if !s.agentEnabled(domain.AgentClaude) {
		t.Fatal("expected claude enabled after explicit add_system")
	}
	if _, exists := s.systemAgentProfile(domain.AgentClaude); !exists {
		t.Fatal("expected claude registered in systemAgentProfiles after explicit add_system")
	}
}

func TestLegacyRuntimeSettingsDoesNotReEnableDisabledMigratedClaude(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "shioji-w-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(runtimeSettingsDocument{
		Version:  1,
		Paths:    map[string]string{},
		Selected: []string{"codex"},
	})
	if err := os.WriteFile(filepath.Join(dir, "runtime-settings.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	// Already present in system-agent-profiles.json -> user explicitly disabled it.
	sysRaw, _ := json.Marshal([]systemAgentProfile{{ID: domain.AgentClaude, Name: "Claude Code"}})
	if err := os.WriteFile(filepath.Join(dir, systemAgentProfilesFile), sysRaw, 0600); err != nil {
		t.Fatal(err)
	}

	codexH := memoryHarness{id: "codex"}
	claudeH := claudeSubscriptionTestHarness{
		memoryHarness: memoryHarness{id: domain.AgentClaude},
		account:       &domain.RuntimeAccount{Mode: "account", State: "authenticated", Label: "Claude Code"},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s, err := New(ctx, Config{Directory: dir, DefaultHarnessID: "codex", Harnesses: []harness.Adapter{codexH, claudeH}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	time.Sleep(80 * time.Millisecond)
	if s.agentEnabled(domain.AgentClaude) {
		t.Fatal("already-migrated disabled claude should not be re-enabled on restart")
	}
}

func TestSignInWithProgressStreamsSetupAndSupportsSystemAndAccountRuntimeRepair(t *testing.T) {
	repaired := false
	var progressSeen bool
	started := make(chan struct{})
	release := make(chan struct{})

	claudeH := claudeSubscriptionTestHarness{
		memoryHarness: memoryHarness{id: domain.AgentClaude},
		startErr: &harness.SetupError{
			Issue:   domain.RuntimeMissing,
			Message: "需要在所属设备上安装 Claude Agent SDK",
			Account: &domain.RuntimeAccount{Mode: "account", State: "authenticated", Label: "Claude Code"},
		},
		installation: domain.RuntimeInstallation{
			AutoInstall:   true,
			NoReSignIn:    true,
			CanRepair:     true,
			Issue:         domain.RuntimeMissing,
			SignInMethods: []domain.SignInMethod{domain.SignInBrowser},
		},
		repaired: &repaired,
		onSignIn: func(_ context.Context, _ domain.SignInMethod, progress func(domain.RuntimeSetupProgress)) (harness.SignIn, domain.SignInChallenge, error) {
			if progress != nil {
				progress(domain.RuntimeSetupProgress{Phase: "downloading", Downloaded: 512, Total: 1024})
				progressSeen = true
			}
			close(started)
			<-release
			return nil, domain.SignInChallenge{}, &harness.SetupError{Message: "canceled for test"}
		},
	}

	s, _ := memoryWorker(t, memoryHarness{id: "codex"}, claudeH)

	// 1. System claude with authenticated account + CanRepair accepts runtime repair.
	repairIn := protocol.SignInInput{
		ID:        "repair-sys-claude",
		HarnessID: domain.AgentClaude,
		Method:    domain.SignInAPI,
		API:       &domain.APIConfiguration{InstallRuntime: true},
	}
	if _, err := s.signInCommand("runtime.signin.start", repairIn); err != nil {
		t.Fatalf("system claude runtime repair rejected: %v", err)
	}
	waitSignInPhase(t, s, domain.AgentClaude, repairIn.ID, domain.SignInCompleted)
	if !repaired {
		t.Fatal("expected RepairAPIRuntime to be invoked for system claude")
	}

	// 2. Create an isolated account profile, verify BeginSignInWithProgress streams Setup progress.
	profileID := domain.NewID()
	_, err := s.createAgentProfile(domain.AgentProfile{
		ID:        profileID,
		HarnessID: domain.AgentClaude,
		Name:      "Work Claude",
		Mode:      domain.AgentProfileAccount,
	})
	if err != nil {
		t.Fatalf("createAgentProfile: %v", err)
	}
	signInReq := protocol.SignInInput{
		ID:        "signin-progress",
		HarnessID: profileID,
		Method:    domain.SignInBrowser,
	}
	if _, err := s.signInCommand("runtime.signin.start", signInReq); err != nil {
		t.Fatalf("BeginSignInWithProgress start: %v", err)
	}
	<-started
	status, err := s.signInCommand("runtime.signin.status", protocol.SignInInput{ID: signInReq.ID, HarnessID: profileID})
	if err != nil {
		t.Fatalf("signIn status: %v", err)
	}
	if !progressSeen || status.Setup == nil || status.Setup.Phase != "downloading" || status.Setup.Downloaded != 512 {
		t.Fatalf("expected downloading setup progress in SignInStatus, got %+v", status.Setup)
	}
	close(release)
	waitSignInPhase(t, s, profileID, signInReq.ID, domain.SignInFailed)

	// 3. Bind account profile and verify runtime repair is permitted for bound account profiles.
	if err := s.bindAgentProfile(profileID); err != nil {
		t.Fatalf("bindAgentProfile: %v", err)
	}
	repaired = false
	profileRepair := protocol.SignInInput{
		ID:        "repair-account-profile",
		HarnessID: profileID,
		Method:    domain.SignInAPI,
		API:       &domain.APIConfiguration{InstallRuntime: true},
	}
	if _, err := s.signInCommand("runtime.signin.start", profileRepair); err != nil {
		t.Fatalf("bound account profile runtime repair rejected: %v", err)
	}
	waitSignInPhase(t, s, profileID, profileRepair.ID, domain.SignInCompleted)
	if !repaired {
		t.Fatal("expected RepairAPIRuntime to be invoked for bound account profile")
	}
}

func TestWorkerClaudeQuotaEligibilityAndPush(t *testing.T) {
	pct := 35.0
	mins := int64(300)
	claudeH := claudeSubscriptionTestHarness{
		memoryHarness: memoryHarness{id: domain.AgentClaude},
		account:       &domain.RuntimeAccount{Mode: "account", State: "authenticated", Label: "Claude Code", Subscription: "Claude Max"},
		quotaSnap: domain.QuotaSnapshot{
			HarnessID: domain.AgentClaude,
			Kind:      domain.QuotaKindClaude,
			PlanType:  "Claude Max",
			Windows:   []domain.QuotaWindow{{ID: "five_hour", Label: "5h", WindowMinutes: &mins, UsedPercent: &pct}},
		},
	}
	s, _ := memoryWorker(t, memoryHarness{id: "codex"}, claudeH)

	res, err := s.readQuota(protocol.QuotaQuery{HarnessID: domain.AgentClaude, Force: true})
	if err != nil {
		t.Fatalf("readQuota: %v", err)
	}
	if res.Error != "" || res.Unsupported || res.Snapshot == nil || res.Snapshot.Kind != domain.QuotaKindClaude || len(res.Snapshot.Windows) != 1 || *res.Snapshot.Windows[0].UsedPercent != 35 {
		t.Fatalf("unexpected claude quota result: %+v", res)
	}

	// Push update via onHarnessEvent should win over cached poll.
	pushedPct := 60.0
	if err := s.onHarnessEvent(domain.AgentClaude, "", domain.Event{
		Type: "quota.updated",
		Quota: &domain.QuotaSnapshot{
			HarnessID: domain.AgentClaude,
			Kind:      domain.QuotaKindClaude,
			Windows:   []domain.QuotaWindow{{ID: "five_hour", Label: "5h", WindowMinutes: &mins, UsedPercent: &pushedPct}},
		},
	}); err != nil {
		t.Fatalf("onHarnessEvent quota.updated: %v", err)
	}
	res2, err := s.readQuota(protocol.QuotaQuery{HarnessID: domain.AgentClaude})
	if err != nil || res2.Snapshot == nil || res2.Snapshot.Source != domain.QuotaSourcePush || *res2.Snapshot.Windows[0].UsedPercent != 60 {
		t.Fatalf("expected pushed claude quota, got %+v (err=%v)", res2, err)
	}
}

func TestOnHarnessEventMarksRuntimeAuthenticationExpiredOnlyForNon403AuthFailure(t *testing.T) {
	claudeH := claudeSubscriptionTestHarness{
		memoryHarness: memoryHarness{id: domain.AgentClaude, hold: true},
		account:       &domain.RuntimeAccount{Mode: "account", State: "authenticated", Label: "Claude Code"},
		installation:  domain.RuntimeInstallation{NoReSignIn: true, SignInMethods: []domain.SignInMethod{domain.SignInBrowser}},
	}
	s, ws := memoryWorker(t, claudeH)
	op, err := s.submit(domain.Submission{
		OperationID: domain.NewID(),
		WorkspaceID: ws.ID,
		HarnessID:   domain.AgentClaude,
		Text:        "hello",
		Config:      domain.RunConfig{Model: "claude-model", Permission: "limited"},
	})
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for s.currentRuntime(op.SessionID) == nil && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if s.currentRuntime(op.SessionID) == nil {
		t.Fatal("session runtime did not start")
	}

	findClaude := func() domain.HarnessInfo {
		for _, h := range s.runtimeReadiness().Harnesses {
			if h.ID == domain.AgentClaude {
				return h
			}
		}
		t.Fatal("claude harness info missing")
		return domain.HarnessInfo{}
	}

	// HTTP 403 must NOT trigger RuntimeAuthenticationExpired.
	_ = s.onHarnessEvent(domain.AgentClaude, op.SessionID, domain.Event{
		Type:      "turn",
		SessionID: op.SessionID,
		Turn: &domain.Turn{
			ID:     "turn-403",
			Status: domain.ExecutionFailed,
			Error:  "permission denied",
			Failure: &domain.TurnFailure{
				Class: "error",
				Code:  "403",
			},
		},
	})
	info := findClaude()
	if info.Installation != nil && info.Installation.Issue == domain.RuntimeAuthenticationExpired {
		t.Fatal("HTTP 403 should not mark RuntimeAuthenticationExpired")
	}

	// Non-403 authentication_failed MUST mark RuntimeAuthenticationExpired.
	_ = s.onHarnessEvent(domain.AgentClaude, op.SessionID, domain.Event{
		Type:      "turn",
		SessionID: op.SessionID,
		Turn: &domain.Turn{
			ID:     "turn-401",
			Status: domain.ExecutionFailed,
			Error:  "Claude Code 登录已过期，请重新登录",
			Failure: &domain.TurnFailure{
				Class: "auth",
				Code:  "authentication_failed",
			},
		},
	})
	info = findClaude()
	if info.Installation == nil || info.Installation.Issue != domain.RuntimeAuthenticationExpired {
		t.Fatalf("expected RuntimeAuthenticationExpired after auth failure, got %+v", info.Installation)
	}
	if !slices.Contains(info.Installation.SignInMethods, domain.SignInBrowser) {
		t.Fatalf("expected system claude to keep SignInBrowser after auth expiration, got %+v", info.Installation.SignInMethods)
	}
}

func waitSignInPhase(t *testing.T, s *Server, harnessID, id string, want domain.SignInPhase) domain.SignInStatus {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		status, err := s.signInCommand("runtime.signin.status", protocol.SignInInput{ID: id, HarnessID: harnessID})
		if err != nil {
			t.Fatalf("signInCommand status: %v", err)
		}
		if status.Phase == want {
			return status
		}
		time.Sleep(10 * time.Millisecond)
	}
	status, _ := s.signInCommand("runtime.signin.status", protocol.SignInInput{ID: id, HarnessID: harnessID})
	t.Fatalf("timed out waiting for phase %q, got %+v", want, status)
	return status
}
