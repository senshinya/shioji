package app

import (
	"path/filepath"
	"shioji/internal/domain"
	"shioji/internal/protocol"
	"testing"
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
