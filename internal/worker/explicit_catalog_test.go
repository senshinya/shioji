package worker

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"shioji/internal/domain"
	"shioji/internal/harness"
)

type inProcessHarness struct{ memoryHarness }

func (inProcessHarness) CatalogInProcess() bool { return true }

func TestInProcessCatalogRecoversOnlyItsEmptyLaunchRecord(t *testing.T) {
	dir, err := os.MkdirTemp("", "sh-catalog-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	adapters := []harness.Adapter{memoryHarness{id: "default"}}
	for _, id := range []string{"profile", "session", "live", "external"} {
		a := memoryHarness{id: id}
		if id == "external" {
			adapters = append(adapters, a)
		} else {
			adapters = append(adapters, inProcessHarness{a})
		}
		path := filepath.Join(dir, "catalogs", id)
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
		switch id {
		case "session":
			err = recordSessionProcess(path, "active", 0)
		case "live":
			err = recordProcess(path, os.Getpid())
		default:
			err = recordProcess(path, 0)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	s, err := New(context.Background(), Config{Directory: dir, Harnesses: adapters})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, id := range []string{"session", "live", "external"} {
		if s.catalogRuntime(id) != nil || checkPreviousProcess(s.catalogDirectory(id)) == nil {
			t.Errorf("lost ownership protection for %s", id)
		}
	}
	check := func() {
		t.Helper()
		if s.catalogRuntime("profile") == nil {
			t.Fatal(s.catalogFailure("profile"))
		}
		if _, err := os.Stat(filepath.Join(s.catalogDirectory("profile"), "runtime-process.json")); !os.IsNotExist(err) {
			t.Fatalf("in-process catalog left a launch record: %v", err)
		}
	}
	check()
	if _, err := s.recheckRuntime("profile"); err != nil {
		t.Fatal(err)
	}
	check()
}

type explicitCatalogHarness struct {
	memoryHarness
	probes chan harness.StartOptions
}

func (a explicitCatalogHarness) Start(ctx context.Context, opts harness.StartOptions) (harness.Runtime, error) {
	a.probes <- opts
	return a.memoryHarness.Start(ctx, opts)
}

func TestDeviceCatalogMarksOnlyUserRequestedModelDiscovery(t *testing.T) {
	probe := explicitCatalogHarness{memoryHarness: memoryHarness{id: "explicit"}, probes: make(chan harness.StartOptions, 4)}
	s, _ := memoryWorker(t, probe)
	background := <-probe.probes
	if background.RefreshCatalog || background.CatalogDirectory != s.catalogDirectory("explicit") {
		t.Fatalf("startup discovery: %+v", background)
	}
	if _, err := s.recheckRuntime("explicit"); err != nil {
		t.Fatal(err)
	}
	select {
	case refreshed := <-probe.probes:
		if !refreshed.RefreshCatalog || refreshed.CatalogDirectory != background.CatalogDirectory {
			t.Fatalf("explicit discovery: %+v", refreshed)
		}
	default:
		t.Fatal("device catalog was not refreshed")
	}
}

func TestWorkerCatalogSeparatesAgentsFromProfileProviders(t *testing.T) {
	var ids, providers []string
	for _, a := range SystemAdapters("") {
		d := a.Descriptor()
		if d.ProfileOnly {
			providers = append(providers, d.ID)
		} else {
			ids = append(ids, d.ID)
		}
	}
	if !slices.Equal(ids, []string{"codex", "antigravity", domain.AgentClaude}) ||
		!slices.Equal(providers, []string{"deepseek", domain.AgentResponses, domain.AgentAnthropic}) {
		t.Fatalf("worker Agents = %v, Profile providers = %v", ids, providers)
	}
}
