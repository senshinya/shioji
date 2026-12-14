package codex

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"shioji/internal/domain"
	"shioji/internal/harness"
	"shioji/internal/harness/managedagent"
)

func TestSystemInstallCapabilitiesAndExplicitOverrides(t *testing.T) {
	state := t.TempDir()
	a := NewSystemAdapter("codex", state)
	// Keep discovery independent of /Applications/Codex.app and the test host's PATH.
	a.Executable = filepath.Join(state, "missing")
	for _, mode := range []domain.AgentProfileMode{"", domain.AgentProfileAccount, domain.AgentProfileAPI} {
		candidate := a
		if mode != "" {
			profile, err := a.WithAgentProfile("profile", "Work", t.TempDir(), mode)
			if err != nil {
				t.Fatal(err)
			}
			candidate = profile.(Adapter)
		}
		inst := candidate.Installation()
		if inst.Issue != domain.RuntimeMissing || !inst.AutoInstall || inst.APISetup != (mode != domain.AgentProfileAccount) || slices.Contains(inst.SignInMethods, domain.SignInBrowser) != (mode != domain.AgentProfileAPI) {
			t.Fatalf("%s: %+v", mode, inst)
		}
		if _, err := candidate.CatalogVersion(); err == nil {
			t.Fatal("missing runtime returned a catalog version")
		}
		var setup *harness.SetupError
		if err := candidate.prepareExecutable(context.Background(), false, nil); !errors.As(err, &setup) || setup.Issue != domain.RuntimeMissing {
			t.Fatalf("unrequested install: %v", err)
		}
	}
	if _, err := os.Stat(filepath.Join(state, "agent-runtimes")); !os.IsNotExist(err) {
		t.Fatal("probing must not install")
	}
	explicit, err := a.WithExecutable(a.Executable)
	if err != nil {
		t.Fatal(err)
	}
	profile, err := explicit.(Adapter).WithAgentProfile("profile", "Work", t.TempDir(), domain.AgentProfileAccount)
	if err != nil {
		t.Fatal(err)
	}
	for _, configured := range []Adapter{NewSystemAdapter(a.Executable, state), explicit.(Adapter), profile.(Adapter), NewSystemAdapter("codex", "")} {
		if configured.canInstall() {
			t.Fatal("must respect explicit executable and unconfigured storage")
		}
	}
}

func TestLiveManagedCodexInstallAndCancel(t *testing.T) {
	if os.Getenv("SHIOJI_LIVE_MANAGED_CODEX") != "1" {
		t.Skip("requires isolated download and login probe")
	}
	state := t.TempDir()
	a := NewSystemAdapter("codex", state)
	a.Executable = filepath.Join(state, "missing")
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	home := t.TempDir()
	profile, err := a.WithAgentProfile("work", "Work", home, domain.AgentProfileAccount)
	if err != nil {
		t.Fatal(err)
	}
	var total, downloaded int64
	login, challenge, err := profile.(Adapter).BeginSignInWithProgress(ctx, domain.SignInBrowser, func(p domain.RuntimeSetupProgress) {
		if p.Phase == "downloading" {
			downloaded, total = p.Downloaded, p.Total
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := login.Cancel(ctx); err != nil {
		t.Fatal(err)
	}
	if challenge.URL == "" || challenge.Callback == nil || !challenge.Callback.Valid() || total == 0 || downloaded != total {
		t.Fatal("missing progress or valid callback")
	}
	if _, err := os.Stat(filepath.Join(home, "auth.json")); !os.IsNotExist(err) {
		t.Fatal("unexpected stored credentials")
	}
	path := managedagent.Codex.Find(state)
	i := a.Installation()
	if path == "" || i.Executable != path || !i.APISetup || !slices.Contains(i.SignInMethods, domain.SignInBrowser) || !slices.Contains(i.SignInMethods, domain.SignInDeviceCode) {
		t.Fatal("installed capabilities do not match pinned release")
	}
	first, err := a.CatalogVersion()
	if err != nil {
		t.Fatal(err)
	}
	second, err := profile.(Adapter).CatalogVersion()
	if err != nil || first == "" || second != first {
		t.Fatal("device and profile must resolve the same binary")
	}
	api, err := a.WithAgentProfile("api", "Work API", t.TempDir(), domain.AgentProfileAPI)
	if err != nil {
		t.Fatal(err)
	}
	apiAdapter := api.(Adapter)
	if err := apiAdapter.prepareExecutable(ctx, false, nil); err != nil || apiAdapter.Executable != path {
		t.Fatal("API did not reuse installed binary")
	}
	t.Logf("verified %d bytes, browser challenge and cancellation, system and API reuse", downloaded)
}
