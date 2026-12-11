package app

import (
	"path/filepath"
	"shioji/internal/domain"
	"shioji/internal/protocol"
	"testing"
	"time"
)

func harnessModel() *Model {
	m := NewModel()
	m.Connected = true
	m.WorkerMinor = 10
	m.WorkspaceID = "w"
	m.Snapshot.Workspaces = []domain.Workspace{{ID: "w"}}
	m.Readiness = domain.Readiness{HarnessID: "alpha", Harnesses: []domain.HarnessInfo{
		{ID: "alpha", Name: "Alpha", State: "ready", Models: []domain.Model{{ID: "a", Default: true, Fast: true, Efforts: []string{"medium"}, DefaultEffort: "medium"}}, Permissions: []string{"limited"}, Plan: true, Capabilities: domain.HarnessCapabilities{Steer: true}},
		{ID: "beta", Name: "Beta", State: "ready", Models: []domain.Model{{ID: "b", Default: true}}, Permissions: []string{"ask"}},
	}}
	return m
}
func TestHarnessSelectionKeepsDraftAndIndependentConfiguration(t *testing.T) {
	m := harnessModel()
	m.Drafts["home"] = "keep ordinary draft"
	first := m.Config()
	first.Fast, first.Plan = true, true
	m.Configs["home"] = first
	if err := m.SelectHarness("beta"); err != nil {
		t.Fatal(err)
	}
	if c := m.Config(); c.Model != "b" || c.Permission != "ask" || c.Effort != "" || c.Fast || c.Plan {
		t.Fatal("borrowed another harness's configuration", c)
	}
	in, err := m.BeginSubmission()
	if err != nil {
		t.Fatal(err)
	}
	if in.HarnessID != "beta" || in.Config.Model != "b" || m.Drafts["home"] != "keep ordinary draft" {
		t.Fatal("wrong submission or lost draft", in)
	}
	m.Reject(in, "not sent")
	if err = m.SelectHarness("alpha"); err != nil {
		t.Fatal(err)
	}
	if c := m.Config(); c.Model != "a" || !c.Fast || !c.Plan || c.Effort != "medium" {
		t.Fatal("lost original harness settings", c)
	}
}
func TestExistingSessionUsesItsHarnessWhenAnotherIsDeviceDefault(t *testing.T) {
	m := harnessModel()
	m.SessionID = "saved"
	m.Snapshot.Sessions = []domain.Session{{ID: "saved", WorkspaceID: "w", HarnessID: "beta", Status: "completed"}}
	m.Drafts["session:saved"] = "next"
	in, err := m.BeginSubmission()
	if err != nil {
		t.Fatal(err)
	}
	if in.HarnessID != "beta" || in.Config.Model != "b" {
		t.Fatal("existing conversation adopted device default", in)
	}
	if err = m.SelectHarness("alpha"); err == nil {
		t.Fatal("existing session changed harness")
	}
}
func TestUnavailableHarnessPreservesSelectionWithoutAcceptingInput(t *testing.T) {
	m := harnessModel()
	m.Drafts["home"] = "keep"
	if err := m.SelectHarness("beta"); err != nil {
		t.Fatal(err)
	}
	m.Readiness.Harnesses = m.Readiness.Harnesses[:1]
	if _, err := m.BeginSubmission(); err == nil {
		t.Fatal("missing adapter silently fell back")
	}
	if m.HarnessID() != "beta" || m.Drafts["home"] != "keep" || len(m.Pending) != 0 {
		t.Fatal("lost unavailable selection or draft")
	}
}

func TestUnavailableCatalogDoesNotErasePreviouslyChosenConfiguration(t *testing.T) {
	m := harnessModel()
	c := m.Config()
	c.Fast, c.Plan = true, true
	m.Configs["home"] = c
	m.Readiness = domain.Readiness{HarnessID: "alpha", State: "unavailable"}
	if got := m.Config(); got != c {
		t.Fatalf("offline catalog overwrote saved choices: %+v", got)
	}
	if _, err := m.BeginSubmission(); err == nil {
		t.Fatal("offline configuration authorized a submission")
	}
}

func TestHomeHarnessConfigurationsStayWithWorkspaceAcrossNavigation(t *testing.T) {
	m := harnessModel()
	m.Readiness.Harnesses[1].Models = append(m.Readiness.Harnesses[1].Models, domain.Model{ID: "b-plus"})
	if err := m.SelectHarness("beta"); err != nil {
		t.Fatal(err)
	}
	c := m.Config()
	c.Model = "b-plus"
	m.Configs["home"] = c
	m.WorkspaceID = "second"
	second := m.Config()
	if second.Model != "a" {
		t.Fatal("new workspace inherited another harness")
	}
	second.Plan = true
	m.Configs["home"] = second
	m.WorkspaceID = "w"
	if got := m.Config(); got.Model != "b-plus" {
		t.Fatal("workspace lost its chosen model", got)
	}
	m.WorkspaceID = "second"
	if got := m.Config(); !got.Plan {
		t.Fatal("workspace lost its planning selection", got)
	}
}

func TestLegacyHomeConfigurationSurvivesFirstCatalogArrival(t *testing.T) {
	m := NewModel()
	m.WorkspaceID = "w"
	m.WorkerMinor = 10
	m.Configs["home"] = domain.RunConfig{Model: "a-plus", Permission: "limited", Effort: "medium"}
	m.Config() // The initial disconnected render has no harness identity yet.
	ready := harnessModel().Readiness
	ready.Harnesses[0].Models = append(ready.Harnesses[0].Models, domain.Model{ID: "a-plus", Efforts: []string{"medium"}, DefaultEffort: "medium"})
	m.Readiness = ready
	if got := m.Config(); got.Model != "a-plus" || got.Effort != "medium" {
		t.Fatal("first catalog arrival discarded legacy settings", got)
	}
}

func TestHomeHarnessConfigurationSurvivesRestartOnAnotherWorkspace(t *testing.T) {
	m := harnessModel()
	if err := m.SelectHarness("beta"); err != nil {
		t.Fatal(err)
	}
	m.Drafts["home"] = "unsent"
	m.WorkspaceID = "second" // Visit another workspace's session without rendering home.
	m.SessionID = "saved"
	data, err := m.EncodeState()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "state.json")
	if err := WriteState(path, data); err != nil {
		t.Fatal(err)
	}
	next := harnessModel()
	if err := next.Load(path); err != nil {
		t.Fatal(err)
	}
	next.SessionID = ""
	if got := next.Config(); got.Model != "a" {
		t.Fatal("wrong workspace configuration after restart", got)
	}
	next.WorkspaceID = "w"
	if got := next.Config(); got.Model != "b" || next.Drafts["home"] != "unsent" {
		t.Fatal("saved harness choices or draft were lost", got)
	}
}

func TestSavedDefaultHarnessChoicesSurviveOfflineFirstRender(t *testing.T) {
	m := harnessModel()
	c := m.Config()
	c.Plan = true
	m.Configs["home"] = c
	b, err := m.EncodeState()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "state.json")
	if err := WriteState(path, b); err != nil {
		t.Fatal(err)
	}
	next := NewModel()
	next.WorkerMinor = 10
	if err := next.Load(path); err != nil {
		t.Fatal(err)
	}
	next.Config()
	next.Readiness = m.Readiness
	if got := next.Config(); got != c {
		t.Fatal("offline first render erased saved default choices", got, c)
	}
}

func TestExclusivePlanModeUsesDefaultPermission(t *testing.T) {
	ready := domain.Readiness{
		State: domain.RuntimeReady, Models: []domain.Model{{ID: "model", Default: true}},
		Permissions: []string{"default", "accept-edits"}, Plan: true,
		Capabilities: domain.HarnessCapabilities{ExclusivePlan: true},
	}
	result := normalizeRunConfig(domain.RunConfig{Model: "model", Permission: "accept-edits", Plan: true}, ready)
	if !result.Plan || result.Permission != "default" {
		t.Fatalf("configuration cannot enter plan mode: %+v", result)
	}
}

func TestMidSessionHarnessSwitchDraftAndReconcile(t *testing.T) {
	m := harnessModel()
	m.WorkerMinor = protocol.SessionHarnessSwitchMinor
	m.Readiness = domain.Readiness{HarnessID: "alpha", Harnesses: []domain.HarnessInfo{
		{ID: "alpha", Name: "Alpha", State: domain.RuntimeReady,
			Models:      []domain.Model{{ID: "a", Default: true, Fast: true, Efforts: []string{"medium"}, DefaultEffort: "medium"}},
			Permissions: []string{"limited"}, Plan: true,
			Capabilities: domain.HarnessCapabilities{Steer: true, AcceptsHandoff: true}},
		{ID: "beta", Name: "Beta", State: domain.RuntimeReady,
			Models:            []domain.Model{{ID: "b", Default: true}, {ID: "b-pro"}},
			Permissions:       []string{"ask", "auto"},
			PermissionChoices: []domain.OptionChoice{{ID: "ask", Name: "Ask", Live: true}, {ID: "auto", Name: "Auto", Live: true}},
			Capabilities:      domain.HarnessCapabilities{AcceptsHandoff: true}},
		{ID: "gamma", Name: "Gamma", State: domain.RuntimeReady,
			Models:      []domain.Model{{ID: "g", Default: true}},
			Permissions: []string{"default"},
			Capabilities: domain.HarnessCapabilities{AcceptsHandoff: false}},
	}}
	sid := "s-switch"
	s := domain.Session{
		ID: sid, WorkspaceID: "w", HarnessID: "alpha", Status: domain.ExecutionCompleted, Revision: 1,
		Config: domain.RunConfig{Model: "a", Effort: "medium", Permission: "limited", Plan: true, Fast: true},
	}
	m.Snapshot.Sessions = []domain.Session{s}
	m.SessionID = sid
	m.Drafts["session:"+sid] = "handoff to beta"

	// Switchable harnesses must include current (alpha) and handoff-capable (beta), excluding gamma.
	if !m.CanSwitchHarness() {
		t.Fatal("expected CanSwitchHarness to be true on idle session with modern worker")
	}
	choices := m.SwitchableHarnesses(sid)
	if len(choices) != 2 || choices[0].ID != "alpha" || choices[1].ID != "beta" {
		t.Fatalf("unexpected switchable harnesses: %+v", choices)
	}
	if err := m.SelectHarness("gamma"); err == nil {
		t.Fatal("expected error selecting harness without AcceptsHandoff")
	}

	// Selecting beta stages a lazy switch draft with beta defaults and preserves text draft.
	if err := m.SelectHarness("beta"); err != nil {
		t.Fatal(err)
	}
	if m.HarnessID() != "beta" || m.PendingSessionHarness(sid) != "beta" {
		t.Fatalf("expected pending switch to beta, got harness=%q pending=%q", m.HarnessID(), m.PendingSessionHarness(sid))
	}
	if m.ModelUnavailable() {
		t.Fatal("target harness default model must not be marked unavailable")
	}
	if c := m.Config(); c.Model != "b" || c.Permission != "ask" || c.Effort != "" || c.Plan || c.Fast {
		t.Fatalf("target harness config leaked source choices: %+v", c)
	}
	if m.Drafts["session:"+sid] != "handoff to beta" {
		t.Fatal("selecting target harness lost draft text")
	}

	// SelectPermission while switching must update draft instead of firing live RPC on alpha.
	dispatched := false
	m.SelectPermission("session:"+sid, m.RunReadiness(), m.Config(), "auto", func(Job) bool {
		dispatched = true
		return true
	})
	if dispatched {
		t.Fatal("SelectPermission must not dispatch live session.permission RPC during pending harness switch")
	}
	if c := m.Config(); c.Permission != "auto" {
		t.Fatalf("expected draft permission auto, got %+v", c)
	}

	// /goal cannot be combined with a mid-session harness switch.
	m.Drafts["session:"+sid] = "/goal ship it"
	if _, err := m.BeginSubmission(); err == nil {
		t.Fatal("expected /goal to reject pending harness switch")
	}
	m.Drafts["session:"+sid] = "handoff to beta"

	// Persistence round-trip retains pending draft switch.
	encoded, err := m.EncodeState()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "switch_state.json")
	if err := WriteState(path, encoded); err != nil {
		t.Fatal(err)
	}
	restored := harnessModel()
	restored.WorkerMinor = protocol.SessionHarnessSwitchMinor
	restored.Readiness = m.Readiness
	restored.Snapshot.Sessions = []domain.Session{s}
	if err := restored.Load(path); err != nil {
		t.Fatal(err)
	}
	restored.SessionID = sid
	if restored.HarnessID() != "beta" || restored.Config().Permission != "auto" {
		t.Fatalf("persistence lost pending harness switch draft: harness=%q cfg=%+v", restored.HarnessID(), restored.Config())
	}

	// While session becomes active on alpha, draft switch must not mask live harness or leak config.
	m.Snapshot.Sessions[0].Status = domain.ExecutionRunning
	if m.CanSwitchHarness() {
		t.Fatal("active session must not allow harness switching")
	}
	if m.HarnessID() != "alpha" || m.Config().Model != "a" {
		t.Fatalf("active session leaked staged target harness: harness=%q cfg=%+v", m.HarnessID(), m.Config())
	}
	m.Snapshot.Sessions[0].Status = domain.ExecutionCompleted

	// Submitting carries target harness and config; confirmation reconciles and clears draft override.
	in, err := m.BeginSubmission()
	if err != nil {
		t.Fatal(err)
	}
	if in.HarnessID != "beta" || in.Config.Model != "b" || in.Config.Permission != "auto" {
		t.Fatalf("submission did not carry target harness/config: %+v", in)
	}
	m.Snapshot.Sessions[0].HarnessID = "beta"
	m.Snapshot.Sessions[0].Config = in.Config
	m.Snapshot.Sessions[0].Revision = 2
	m.ApplyOperation(domain.Operation{ID: in.OperationID, SessionID: sid, Kind: "submit", State: domain.OperationConfirmed})
	if m.PendingSessionHarness(sid) != "" || len(m.sessionConfigDrafts) != 0 {
		t.Fatalf("confirmed switch did not reconcile draft: pending=%q drafts=%+v", m.PendingSessionHarness(sid), m.sessionConfigDrafts)
	}

	// Switching back to current harness restores accepted config cleanly.
	if err := m.SelectHarness("alpha"); err != nil {
		t.Fatal(err)
	}
	if m.PendingSessionHarness(sid) != "alpha" {
		t.Fatal("expected pending switch back to alpha")
	}
	if err := m.SelectHarness("beta"); err != nil {
		t.Fatal(err)
	}
	if m.PendingSessionHarness(sid) != "" || m.Config().Permission != "auto" {
		t.Fatalf("cancelling switch draft did not restore beta config: pending=%q cfg=%+v", m.PendingSessionHarness(sid), m.Config())
	}
}

func TestHomeHarnessSwitchInheritsRecentProviderConfigAndPermission(t *testing.T) {
	t1 := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(5 * time.Minute)
	t3 := t1.Add(10 * time.Minute)
	t4 := t1.Add(15 * time.Minute)

	m := recentSessionModel()
	m.Readiness.Harnesses[0].Permissions = []string{"limited", "yolo"}
	m.Readiness.Harnesses[0].Plan = true
	m.Snapshot.Sessions = []domain.Session{
		{ID: "alpha-used-recently", WorkspaceID: "other-workspace", HarnessID: "alpha", Config: domain.RunConfig{Model: "a-plus", Effort: "high", Permission: "yolo", Plan: true}},
		{ID: "alpha-created-later", WorkspaceID: "w", HarnessID: "alpha", Config: domain.RunConfig{Model: "a", Effort: "medium", Permission: "limited"}},
		{ID: "beta-latest", WorkspaceID: "w", HarnessID: "beta", Config: domain.RunConfig{Model: "b-pro", Effort: "high", Permission: "yolo", Plan: true, Fast: true}},
		{ID: "remote-alpha-newest", WorkspaceID: "remote-workspace", HarnessID: "alpha", Config: domain.RunConfig{Model: "a", Effort: "medium", Permission: "limited"}},
	}
	m.Snapshot.SessionInputTimes = map[string]time.Time{
		"alpha-created-later": t1,
		"beta-latest":         t2,
		"alpha-used-recently": t3,
		"remote-alpha-newest": t4,
	}

	// Home starts with the newest device session (beta-latest).
	if got := m.Config(); m.HarnessID() != "beta" || got.Model != "b-pro" || got.Permission != "yolo" {
		t.Fatalf("unexpected initial home defaults: harness=%q cfg=%+v", m.HarnessID(), got)
	}

	// Switching to alpha inherits the most recently used alpha config on this device, ignoring other devices.
	if err := m.SelectHarness("alpha"); err != nil {
		t.Fatal(err)
	}
	wantAlpha := domain.RunConfig{Model: "a-plus", Effort: "high", Permission: "yolo", Plan: true}
	if got := m.Config(); got != wantAlpha {
		t.Fatalf("home harness switch did not inherit recent alpha config: got %+v want %+v", got, wantAlpha)
	}

	// Manual edits in the same home draft stay intact when toggling away and back.
	manual := domain.RunConfig{Model: "a", Effort: "medium", Permission: "limited"}
	m.SetConfig("home", manual)
	if err := m.SelectHarness("beta"); err != nil {
		t.Fatal(err)
	}
	if err := m.SelectHarness("alpha"); err != nil {
		t.Fatal(err)
	}
	if got := m.Config(); got != manual {
		t.Fatalf("manual home draft override lost on toggle: got %+v want %+v", got, manual)
	}

	// A newer alpha session on the same device invalidates stale inactive home harness overrides.
	if err := m.SelectHarness("beta"); err != nil {
		t.Fatal(err)
	}
	updatedAlpha := domain.Session{ID: "alpha-new", WorkspaceID: "other-workspace", HarnessID: "alpha", Revision: 1, Config: domain.RunConfig{Model: "a-plus", Effort: "medium", Permission: "yolo"}}
	if err := m.ApplyEvent(domain.Event{Sequence: m.Sequence + 1, Type: "session", Session: &updatedAlpha}); err != nil {
		t.Fatal(err)
	}
	t5 := t4.Add(time.Minute)
	if err := m.ApplyEvent(domain.Event{Sequence: m.Sequence + 1, Type: "submission", SessionID: "alpha-new", Item: &domain.Item{ID: "u1", Kind: "user", SentAt: &t5}}); err != nil {
		t.Fatal(err)
	}
	if err := m.SelectHarness("alpha"); err != nil {
		t.Fatal(err)
	}
	if got := m.Config(); got != updatedAlpha.Config {
		t.Fatalf("home harness switch kept stale override after newer session: got %+v want %+v", got, updatedAlpha.Config)
	}
}

func TestMidSessionHarnessSwitchInheritsRecentProviderConfigAndPermission(t *testing.T) {
	t1 := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(5 * time.Minute)
	t3 := t1.Add(10 * time.Minute)

	m := recentSessionModel()
	m.WorkerMinor = protocol.SessionHarnessSwitchMinor
	m.Readiness.Harnesses[0].Capabilities.AcceptsHandoff = true
	m.Readiness.Harnesses[1].Capabilities.AcceptsHandoff = true
	m.Readiness.Harnesses[1].Models = []domain.Model{
		{ID: "b", Default: true, Efforts: []string{"low", "medium"}, DefaultEffort: "medium"},
		{ID: "b-pro", Efforts: []string{"low", "medium", "high"}, DefaultEffort: "high", Fast: true},
	}

	current := domain.Session{
		ID:          "s-alpha",
		WorkspaceID: "w",
		HarnessID:   "alpha",
		Status:      domain.ExecutionCompleted,
		Config:      domain.RunConfig{Model: "a", Effort: "medium", Permission: "limited"},
		Revision:    1,
	}
	m.Snapshot.Sessions = []domain.Session{
		current,
		{ID: "s-beta-old", WorkspaceID: "w", HarnessID: "beta", Config: domain.RunConfig{Model: "b", Effort: "medium", Permission: "ask"}},
		{ID: "s-beta-recent", WorkspaceID: "other-workspace", HarnessID: "beta", Config: domain.RunConfig{Model: "b-pro", Effort: "low", Permission: "yolo", Plan: true, Fast: true}},
		{ID: "s-beta-remote", WorkspaceID: "remote-workspace", HarnessID: "beta", Config: domain.RunConfig{Model: "b", Effort: "medium", Permission: "ask"}},
	}
	m.Snapshot.SessionInputTimes = map[string]time.Time{
		"s-beta-old":    t1,
		"s-beta-recent": t2,
		"s-beta-remote": t3,
	}
	m.SessionID = current.ID

	if err := m.SelectHarness("beta"); err != nil {
		t.Fatal(err)
	}
	want := domain.RunConfig{Model: "b-pro", Effort: "low", Permission: "yolo", Plan: true, Fast: true}
	if got := m.Config(); got != want {
		t.Fatalf("mid-session switch did not inherit recent beta config: got %+v want %+v", got, want)
	}

	// Changing effort to match the catalog default model's default effort must stick to the selected model.
	edited := want
	edited.Effort = "medium"
	m.SetConfig("session:"+current.ID, edited)
	if got := m.Config(); got.Effort != "medium" || got.Model != "b-pro" || got.Permission != "yolo" {
		t.Fatalf("manual effort edit on switched session did not stick: got %+v", got)
	}

	// Switching when recent choices include unsupported capabilities normalizes them to valid target defaults.
	if err := m.SelectHarness("alpha"); err != nil {
		t.Fatal(err)
	}
	m.Readiness.Harnesses[1].Plan = false
	m.Readiness.Harnesses[1].Models[1].Fast = false
	m.Readiness.Harnesses[1].Permissions = []string{"ask"}
	if err := m.SelectHarness("beta"); err != nil {
		t.Fatal(err)
	}
	wantNormalized := domain.RunConfig{Model: "b-pro", Effort: "low", Permission: "ask", Plan: false, Fast: false}
	if got := m.Config(); got != wantNormalized {
		t.Fatalf("mid-session switch did not normalize unsupported recent options: got %+v want %+v", got, wantNormalized)
	}

	// Switching when the recent model was removed retains the unavailable model without silently substituting it.
	if err := m.SelectHarness("alpha"); err != nil {
		t.Fatal(err)
	}
	m.Readiness.Harnesses[1].Models = m.Readiness.Harnesses[1].Models[:1]
	if err := m.SelectHarness("beta"); err != nil {
		t.Fatal(err)
	}
	if got := m.Config(); got.Model != "b-pro" || !m.ModelUnavailable() {
		t.Fatalf("mid-session switch replaced unavailable recent model: got %+v unavailable=%v", got, m.ModelUnavailable())
	}
}

func TestSwitchAwayRetainsProviderRecentConfigAcrossRestartAndLivePermissionUpdate(t *testing.T) {
	t1 := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(5 * time.Minute)
	t3 := t1.Add(10 * time.Minute)

	m := recentSessionModel()
	m.WorkerMinor = protocol.SessionHarnessSwitchMinor
	m.Readiness.Harnesses[0].Capabilities.AcceptsHandoff = true
	m.Readiness.Harnesses[1].Capabilities.AcceptsHandoff = true
	m.Readiness.Harnesses[0].Permissions = []string{"limited", "yolo"}
	m.Readiness.Harnesses[0].Plan = true

	soleAlpha := domain.Session{
		ID:          "s-only",
		WorkspaceID: "w",
		HarnessID:   "alpha",
		Status:      domain.ExecutionCompleted,
		Config:      domain.RunConfig{Model: "a-plus", Effort: "high", Permission: "yolo", Plan: true},
		Revision:    1,
	}
	m.Snapshot.Sessions = []domain.Session{soleAlpha}
	m.Snapshot.SessionInputTimes = map[string]time.Time{"s-only": t1}
	m.SessionID = soleAlpha.ID

	// Switching the only alpha session over to beta preserves alpha's recent config.
	switched := soleAlpha
	switched.HarnessID = "beta"
	switched.Config = domain.RunConfig{Model: "b-pro", Effort: "high", Permission: "yolo", Fast: true}
	switched.Revision = 2
	if err := m.ApplyEvent(domain.Event{Sequence: m.Sequence + 1, Type: "session", Session: &switched}); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(t.TempDir(), "recent_harness_state.json")
	if err := m.Save(path); err != nil {
		t.Fatal(err)
	}
	restored := recentSessionModel()
	restored.WorkerMinor = protocol.SessionHarnessSwitchMinor
	restored.Readiness = m.Readiness
	restored.Snapshot.Sessions = []domain.Session{switched}
	restored.Snapshot.SessionInputTimes = map[string]time.Time{"s-only": t2}
	if err := restored.Load(path); err != nil {
		t.Fatal(err)
	}
	restored.SessionID = switched.ID

	if err := restored.SelectHarness("alpha"); err != nil {
		t.Fatal(err)
	}
	if got := restored.Config(); got != soleAlpha.Config {
		t.Fatalf("mid-session switch back after restart lost preserved alpha config: got %+v want %+v", got, soleAlpha.Config)
	}

	// Opening Home and switching to alpha also recovers the preserved config.
	restored.PrepareNewSession()
	if err := restored.SelectHarness("alpha"); err != nil {
		t.Fatal(err)
	}
	if got := restored.Config(); got != soleAlpha.Config {
		t.Fatalf("home switch after restart lost preserved alpha config: got %+v want %+v", got, soleAlpha.Config)
	}

	// A live permission update on an older beta session becomes beta's most recent config until a newer turn runs.
	olderBeta := domain.Session{ID: "b-old", WorkspaceID: "w", HarnessID: "beta", Status: domain.ExecutionCompleted, Config: domain.RunConfig{Model: "b", Permission: "yolo"}, Revision: 1}
	newerBeta := domain.Session{ID: "b-new", WorkspaceID: "w", HarnessID: "beta", Status: domain.ExecutionCompleted, Config: domain.RunConfig{Model: "b-pro", Effort: "high", Permission: "yolo"}, Revision: 1}
	restored.Snapshot.Sessions = []domain.Session{olderBeta, newerBeta}
	restored.Snapshot.SessionInputTimes = map[string]time.Time{"b-old": t1, "b-new": t2}
	restored.Sequence = 0

	olderBetaLive := olderBeta
	olderBetaLive.Config.Permission = "ask"
	olderBetaLive.Revision = 2
	if err := restored.ApplyEvent(domain.Event{Sequence: 1, Type: "session", Session: &olderBetaLive}); err != nil {
		t.Fatal(err)
	}
	if err := restored.SelectHarness("beta"); err != nil {
		t.Fatal(err)
	}
	if got := restored.Config(); got.Permission != "ask" || got.Model != "b" {
		t.Fatalf("live permission change did not update recent beta config: got %+v", got)
	}

	// Once newerBeta receives a newer user turn, newerBeta takes precedence again.
	if err := restored.SelectHarness("alpha"); err != nil {
		t.Fatal(err)
	}
	if err := restored.ApplyEvent(domain.Event{Sequence: 2, Type: "submission", SessionID: "b-new", Item: &domain.Item{ID: "u-new", Kind: "user", SentAt: &t3}}); err != nil {
		t.Fatal(err)
	}
	if err := restored.SelectHarness("beta"); err != nil {
		t.Fatal(err)
	}
	if got := restored.Config(); got.Permission != "yolo" || got.Model != "b-pro" || got.Effort != "high" {
		t.Fatalf("newer beta turn did not supersede older live permission change: got %+v", got)
	}
}

func TestHarnessSwitchIgnoresDelegatedChildSessionsAndOrdinarySubagents(t *testing.T) {
	t1 := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(5 * time.Minute)
	t3 := t1.Add(10 * time.Minute)
	t4 := t1.Add(15 * time.Minute)

	m := recentSessionModel()
	m.WorkerMinor = protocol.SessionHarnessSwitchMinor
	m.Readiness.Harnesses[0].Capabilities.AcceptsHandoff = true
	m.Readiness.Harnesses[1].Capabilities.AcceptsHandoff = true
	m.Readiness.Harnesses[0].Permissions = []string{"limited", "yolo"}
	m.Readiness.Harnesses[0].Plan = true

	userAlpha := domain.Session{
		ID:          "user-alpha",
		WorkspaceID: "w",
		HarnessID:   "alpha",
		Status:      domain.ExecutionCompleted,
		Config:      domain.RunConfig{Model: "a-plus", Effort: "high", Permission: "yolo", Plan: true},
		Revision:    1,
	}
	userBeta := domain.Session{
		ID:          "user-beta",
		WorkspaceID: "w",
		HarnessID:   "beta",
		Status:      domain.ExecutionCompleted,
		Config:      domain.RunConfig{Model: "b-pro", Effort: "high", Permission: "yolo", Plan: true, Fast: true},
		Revision:    1,
	}
	delegatedAlpha := domain.Session{
		ID:          "child-alpha",
		WorkspaceID: "w",
		HarnessID:   "alpha",
		Status:      domain.ExecutionCompleted,
		Config:      domain.RunConfig{Model: "a", Effort: "medium", Permission: "limited"},
		Lineage:     &domain.SessionLineage{ParentSessionID: userBeta.ID, RootSessionID: userBeta.ID, Depth: 1},
		Revision:    1,
	}
	m.Snapshot.Sessions = []domain.Session{userAlpha, userBeta, delegatedAlpha}
	m.Snapshot.SessionInputTimes = map[string]time.Time{
		userAlpha.ID:      t1,
		userBeta.ID:       t2,
		delegatedAlpha.ID: t3,
	}

	// Home starts on userBeta and switching to alpha ignores delegatedAlpha even though delegatedAlpha is newer.
	if got := m.Config(); m.HarnessID() != "beta" || got != userBeta.Config {
		t.Fatalf("unexpected initial home config: harness=%q cfg=%+v", m.HarnessID(), got)
	}
	if err := m.SelectHarness("alpha"); err != nil {
		t.Fatal(err)
	}
	if got := m.Config(); got != userAlpha.Config {
		t.Fatalf("home harness switch inherited delegated child config: got %+v want %+v", got, userAlpha.Config)
	}

	// Preserve manual home override for alpha while a delegated alpha child receives live updates and prompts.
	manualAlpha := domain.RunConfig{Model: "a", Effort: "medium", Permission: "yolo"}
	m.SetConfig("home", manualAlpha)
	if err := m.SelectHarness("beta"); err != nil {
		t.Fatal(err)
	}
	m.Sequence = 0
	delegatedLive := delegatedAlpha
	delegatedLive.Config.Permission = "limited"
	delegatedLive.Config.Model = "a"
	delegatedLive.Revision = 2
	if err := m.ApplyEvent(domain.Event{Sequence: 1, Type: "session", Session: &delegatedLive}); err != nil {
		t.Fatal(err)
	}
	if err := m.ApplyEvent(domain.Event{Sequence: 2, Type: "submission", SessionID: delegatedAlpha.ID, Item: &domain.Item{ID: "u-child", Kind: "user", SentAt: &t4}}); err != nil {
		t.Fatal(err)
	}
	// Snapshot arrival with another delegated alpha child must also not clear manualAlpha or record RecentHarnessConfigs.
	snap := m.Snapshot
	snap.Sequence = 3
	snap.Sessions = append(append([]domain.Session(nil), m.Snapshot.Sessions...), domain.Session{
		ID:          "child-alpha-2",
		WorkspaceID: "w",
		HarnessID:   "alpha",
		Config:      domain.RunConfig{Model: "a", Permission: "limited"},
		Lineage:     &domain.SessionLineage{ParentSessionID: userBeta.ID, RootSessionID: userBeta.ID, Depth: 1},
		Revision:    1,
	})
	m.ApplySnapshot(snap)
	if len(m.RecentHarnessConfigs) != 0 {
		t.Fatalf("delegated child events polluted RecentHarnessConfigs: %+v", m.RecentHarnessConfigs)
	}
	if err := m.SelectHarness("alpha"); err != nil {
		t.Fatal(err)
	}
	if got := m.Config(); got != manualAlpha {
		t.Fatalf("delegated child cleared manual home harness config: got %+v want %+v", got, manualAlpha)
	}

	// Mid-session switch from userBeta to alpha also ignores delegatedAlpha.
	m.SessionID = userBeta.ID
	if err := m.SelectHarness("alpha"); err != nil {
		t.Fatal(err)
	}
	if got := m.Config(); got != userAlpha.Config {
		t.Fatalf("mid-session harness switch inherited delegated child config: got %+v want %+v", got, userAlpha.Config)
	}

	// Detaching delegatedAlpha without changing its config does not fabricate a live config update over a newer recorded config.
	if err := m.SelectHarness("beta"); err != nil {
		t.Fatal(err)
	}
	t5 := t4.Add(time.Minute)
	m.recordRecentHarnessConfig(userAlpha.WorkspaceID, "alpha", userAlpha.Config, t5)
	detached := delegatedLive
	detached.Lineage = &domain.SessionLineage{DetachedFrom: userBeta.ID}
	detached.Revision = 3
	if err := m.ApplyEvent(domain.Event{Sequence: m.Sequence + 1, Type: "session", Session: &detached}); err != nil {
		t.Fatal(err)
	}
	if err := m.SelectHarness("alpha"); err != nil {
		t.Fatal(err)
	}
	if got := m.Config(); got != userAlpha.Config {
		t.Fatalf("detaching child without user edits overwrote recent alpha config: got %+v want %+v", got, userAlpha.Config)
	}

	// Once the user explicitly updates config on the now-detached standalone session, it does count.
	if err := m.SelectHarness("beta"); err != nil {
		t.Fatal(err)
	}
	detachedEdited := detached
	detachedEdited.Config = domain.RunConfig{Model: "a", Effort: "medium", Permission: "yolo"}
	detachedEdited.Revision = 4
	if err := m.ApplyEvent(domain.Event{Sequence: m.Sequence + 1, Type: "session", Session: &detachedEdited}); err != nil {
		t.Fatal(err)
	}
	if err := m.SelectHarness("alpha"); err != nil {
		t.Fatal(err)
	}
	if got := m.Config(); got != detachedEdited.Config {
		t.Fatalf("explicit config edit on detached session was not recorded: got %+v want %+v", got, detachedEdited.Config)
	}
}

