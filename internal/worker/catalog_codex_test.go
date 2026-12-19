package worker

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"shioji/internal/domain"
	"shioji/internal/harness/codex"
	"shioji/internal/testutil"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestRealCodexUpgradeKeepsActiveTurnThenContinuesSameSessionWithoutGuardOrReplay(t *testing.T) {
	binary, err := exec.LookPath("codex")
	if err != nil {
		t.Skip("Codex unavailable")
	}
	p := testutil.NewProvider(t)
	dir := t.TempDir()
	oldPath, nextPath, alias := filepath.Join(dir, "old"), filepath.Join(dir, "new"), filepath.Join(dir, "codex")
	wrapper := []byte("#!/bin/sh\nexec '" + strings.ReplaceAll(binary, "'", "'\\''") + "' \"$@\"\n")
	for _, path := range []string{oldPath, nextPath} {
		if err = os.WriteFile(path, wrapper, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err = os.Symlink(oldPath, alias); err != nil {
		t.Fatal(err)
	}
	s, w := memoryWorker(t, codex.Adapter{Executable: alias, Home: p.Home})
	ready := s.runtimeReadiness()
	if len(ready.Models) < 2 {
		t.Fatal("live catalog lacks test models", ready)
	}
	config := domain.RunConfig{Model: ready.Models[0].ID, Permission: "read-only"}
	first, err := s.submit(domain.Submission{OperationID: "real-before-upgrade", WorkspaceID: w.ID, Text: "SHIOJI_SLOW", Config: config})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-p.Started:
	case <-time.After(8 * time.Second):
		t.Fatal("real response never started")
	}
	// Title leasing has its own regression. Let this independent auxiliary
	// task settle before testing a catalog upgrade during the held real turn.
	titleDeadline := time.Now().Add(25 * time.Second)
	for {
		d, _ := s.store.Session(first.SessionID, 0, 1)
		if d.Session.SourceTitle != "" {
			break
		}
		if time.Now().After(titleDeadline) {
			close(p.Release)
			t.Fatal("auxiliary title did not settle before upgrade")
		}
		time.Sleep(20 * time.Millisecond)
	}
	oldCatalog, oldSession := s.catalogRuntime("codex"), s.currentRuntime(first.SessionID)
	temp := filepath.Join(dir, "replacement")
	if err = os.Symlink(nextPath, temp); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(temp, alias); err != nil {
		t.Fatal(err)
	}
	until := time.Now().Add(8 * time.Second)
	for s.catalogRuntime("codex") == oldCatalog || s.runtimeReadiness().State != domain.RuntimeReady {
		s.handle("readiness", nil)
		time.Sleep(20 * time.Millisecond)
		if time.Now().After(until) {
			close(p.Release)
			t.Fatal("real catalog did not refresh", s.runtimeReadiness().State, "title inputs", len(p.TitleInputs()), "turn inputs", len(p.Inputs()))
		}
	}
	if oldSession.Stopped() || s.currentRuntime(first.SessionID) != oldSession {
		close(p.Release)
		t.Fatal("installation refresh stopped executing session")
	}
	close(p.Release)
	waitDone := func() domain.SessionDetail {
		t.Helper()
		end := time.Now().Add(10 * time.Second)
		for time.Now().Before(end) {
			d, e := s.store.Session(first.SessionID, 0, 100)
			if e == nil && d.Session.Status == "completed" {
				return d
			}
			time.Sleep(15 * time.Millisecond)
		}
		d, _ := s.store.Session(first.SessionID, 0, 100)
		t.Fatal("real session did not finish", d.Session)
		return d
	}
	waitDone()
	config.Model = ready.Models[1].ID
	second, err := s.submit(domain.Submission{OperationID: "real-after-upgrade", SessionID: first.SessionID, WorkspaceID: w.ID, Text: "continue", Config: config})
	if err != nil {
		t.Fatal(err)
	}
	receipt := awaitReceipt(t, s, second.ID)
	after := waitDone()
	if receipt.State != "confirmed" || after.Session.ExecutionGuard != "" || after.Session.Recovery != nil && after.Session.Recovery.Phase == domain.RecoveryAttention {
		t.Fatal("planned retirement was treated as lost execution", receipt, after.Session)
	}
	if !oldSession.Stopped() || s.currentRuntime(first.SessionID) == oldSession || len(after.Turns) != 2 || len(after.Items) != 4 || len(p.Inputs()) != 2 {
		t.Fatal("upgrade lost history or replayed input", len(after.Turns), len(after.Items), len(p.Inputs()))
	}
}

func TestModelRefreshRealCodexReadsOnlyCompleteLists(t *testing.T) {
	if _, err := exec.LookPath("codex"); err != nil {
		t.Skip("Codex unavailable")
	}
	var mode atomic.Int32
	var reads atomic.Int32
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/models" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(400)
			return
		}
		reads.Add(1)
		w.Header().Set("Content-Type", "application/json")
		switch mode.Load() {
		case 0:
			fmt.Fprint(w, `{"data":[{"id":"first"}]}`)
		case 1:
			fmt.Fprint(w, `{"data":[{"id":"second"}]}`)
		case 2:
			fmt.Fprint(w, `{"data":[{"id":"partial"}],"has_more":true}`)
		case 3:
			w.Header().Set("Retry-After", "120")
			w.WriteHeader(429)
		}
	}))
	defer endpoint.Close()
	home := t.TempDir()
	config := fmt.Sprintf("model=\"first\"\nmodel_provider=\"fixture\"\n[model_providers.fixture]\nname=\"Fixture\"\nbase_url=%q\nwire_api=\"responses\"\nrequires_openai_auth=false\n[features]\nplugins=false\n", endpoint.URL+"/v1")
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	s, _ := memoryWorker(t, codex.Adapter{Home: home})
	before := s.catalogRuntime("codex")
	if before == nil || s.runtimeReadiness().ModelUnavailable("first") {
		t.Fatal("no initial catalog", s.runtimeReadiness().Error)
	}
	s.runtimeMu.Lock()
	state := s.catalogStates["codex"]
	// Configuration changes rebuild the catalog with no prior source revision.
	state.revision = ""
	state.models.last = time.Now().Add(-61 * time.Minute)
	s.catalogStates["codex"] = state
	s.runtimeMu.Unlock()
	mode.Store(1)
	s.wakeCatalog()
	deadline := time.Now().Add(15 * time.Second)
	for s.runtimeReadiness().ModelUnavailable("second") && s.runtimeReadiness().Harnesses[0].ModelRefresh == nil && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if got := s.runtimeReadiness(); !got.ModelUnavailable("first") || got.ModelUnavailable("second") || got.State != domain.RuntimeReady {
		t.Fatal("periodic refresh didn't update model set", got.Models, got.Harnesses[0].ModelRefresh)
	}
	check := []byte(`{"harnessId":"codex","refreshModels":true}`)
	for _, failure := range []int32{2, 3} {
		mode.Store(failure)
		out, err := s.handle("runtime.check", check)
		if err != nil {
			t.Fatal(err)
		}
		d := out.(domain.Readiness)
		if d.State != domain.RuntimeReady || d.ModelUnavailable("second") || !d.ModelUnavailable("partial") || d.Harnesses[0].ModelRefresh == nil {
			t.Fatal("failed probe altered confirmed catalog", d.Models, d.Error)
		}
	}
	prev := reads.Load()
	if _, err := s.handle("runtime.check", check); err == nil || reads.Load() != prev || before != s.catalogRuntime("codex") {
		t.Fatal("rate limit or ownership lost")
	}
}
