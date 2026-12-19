package claudecode

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"shioji/internal/domain"
	"shioji/internal/harness"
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
