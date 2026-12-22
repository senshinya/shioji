package claudecode

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"shioji/internal/domain"
	"shioji/internal/harness"
	"shioji/internal/harness/modelapi"
)

func TestModelCatalogSubscription(t *testing.T) {
	r := &runtime{subscription: true, opts: harness.StartOptions{CatalogOnly: true}, ready: domain.Readiness{Account: &domain.RuntimeAccount{Mode: "account", Identity: "one@example.org"}, Models: []domain.Model{{ID: "old"}}}}
	if !r.CanRefreshModels() {
		t.Fatal("subscription cannot refresh")
	}
	update, err := r.subscriptionUpdate(sdkCapabilities{Probed: true, Account: &sdkAccountInfo{Email: "one@example.org"}, Models: []nativeModel{{Value: "next"}}})
	if err != nil || r.Readiness().Models[0].ID != "old" {
		t.Fatal(err)
	}
	update.Publish()
	if r.Readiness().Models[0].ID != "next" || r.Validate(domain.RunConfig{Model: "old"}) == nil {
		t.Fatal("stale models")
	}
	if _, err = r.subscriptionUpdate(sdkCapabilities{Probed: true}); err == nil {
		t.Fatal("missing list accepted")
	}
	r.sdkCaps.Account = &sdkAccountInfo{Email: "one@example.org", Organization: "team"}
	for _, account := range []*sdkAccountInfo{{Email: "one@example.org", Organization: "other"}, {Email: "one@example.org", Organization: "team", APIProvider: "bedrock"}} {
		if _, err := r.subscriptionUpdate(sdkCapabilities{Probed: true, Account: account, Models: []nativeModel{{Value: "bad"}}}); err == nil {
			t.Error("accepted changed account")
		}
	}
	r.subscription = false
	if r.CanRefreshModels() {
		t.Fatal("fixed profile must not probe")
	}
}

func TestModelCatalogCacheKeepsOriginalProbeTime(t *testing.T) {
	home := t.TempDir()
	saveCapabilitiesCache(home, cachedCapabilities{
		AccountKey: "key", Endpoint: "subscription", RuntimeVersion: "v1",
		SDK: sdkCapabilities{Probed: true, Models: []nativeModel{{Value: "cached"}}},
	})
	expected, ok := loadAccountCapabilitiesCache(home, "key", "subscription", "")
	if !ok {
		t.Fatal("missing test cache")
	}
	for _, force := range []bool{false, true} {
		caps, at := (Adapter{}).resolveSubscriptionCapabilities(context.Background(), home, "key", "", "", "", "v1", nil, force)
		if !at.Equal(expected.ProbedAt) || at.Equal(time.Time{}) || len(caps.Models) != 1 {
			t.Fatal("cache fallback was treated as a new probe", at)
		}
	}
}

func TestModelCatalogSDKOnlyReadsSupportedModels(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node unavailable")
	}
	path := filepath.Join(t.TempDir(), "sdk.mjs")
	const sdk = `
 export function query({prompt,options}) {
   if (options.persistSession || options.permissionMode || !options.settings.disableAllHooks) process.exit(10);
   prompt.on("data", () => process.exit(11));
   return {
     initializationResult: async () => ({account:{email:"test@example.org"}}),
     supportedModels: async () => [{value:"new-model"}],
     usage_EXPERIMENTAL_MAY_CHANGE_DO_NOT_RELY_ON_THIS_API_YET: () => process.exit(12),
     setPermissionMode: () => process.exit(13),
     close() {}
   };
 }`
	if err = os.WriteFile(path, []byte(sdk), 0600); err != nil {
		t.Fatal(err)
	}
	caps := probeAccountSDK(context.Background(), node, path, "fixture", os.Environ(), "modelsOnly")
	if !caps.Probed || len(caps.Models) != 1 || caps.Models[0].Value != "new-model" {
		t.Fatal("read-only SDK probe failed")
	}
}

func TestCustomAPIProfileRefreshAndModelValidation(t *testing.T) {
	var delisted atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/v1/models" || r.Header.Get("x-api-key") != "fixture" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.Error(w, "error", 400)
			return
		}
		if delisted.Load() {
			fmt.Fprint(w, `{"data":[{"id":"other"}]}`)
			return
		}
		fmt.Fprint(w, `{"data":[{"id":"other","supported_reasoning_levels":["low"],"context_window":256000},{"id":"primary","supported_reasoning_levels":["high"],"context_window":128000}]}`)
	}))
	defer server.Close()
	cfg := configuration{Endpoint: server.URL, Model: "primary", Key: "fixture"}
	r := &runtime{home: t.TempDir(), opts: harness.StartOptions{CatalogOnly: true}, config: cfg, ready: Adapter{id: "p"}.readiness(cfg), apiCaps: modelapi.AnthropicCapabilities{Fast: true, Probed: true}}
	if !r.CanRefreshModels() {
		t.Fatal("API Profile cannot refresh")
	}
	update, err := r.ProbeModels(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Readiness().Models) != 1 || len(update.Models) != 2 {
		t.Fatal("probe published early")
	}
	update.Publish()
	ready := r.Readiness()
	if ready.Models[0].Default || !ready.Models[1].Default || r.effectiveContextWindow("other") != 256000 || r.effectiveContextWindow("") != 128000 {
		t.Fatal(ready.Models)
	}
	if err := r.Validate(domain.RunConfig{Model: "other", Effort: "low"}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []domain.RunConfig{{Model: "other", Fast: true}, {Model: "other", Effort: "high"}, {Model: "missing"}, {Model: "primary", Effort: "low"}} {
		if r.Validate(bad) == nil {
			t.Fatal("invalid model settings accepted", bad)
		}
	}
	cached, ok := loadCapabilitiesCache(r.home, cfg.Endpoint, cfg.Model)
	if !ok || len(cached.API.Models) != 2 {
		t.Fatal("catalog did not survive runtime restart")
	}
	delisted.Store(true)
	update, err = r.ProbeModels(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	update.Publish()
	if len(r.Readiness().Models) != 1 || r.Validate(domain.RunConfig{Model: "primary"}) == nil || r.Validate(domain.RunConfig{}) == nil {
		t.Fatal("delisted default remained available or silently changed", r.Readiness().Models)
	}
}
