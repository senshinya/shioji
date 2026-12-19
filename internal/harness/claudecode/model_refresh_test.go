package claudecode

import (
	"shioji/internal/domain"
	"shioji/internal/harness"
	"testing"
)

func TestModelCatalogSubscription(t *testing.T) {
	r := &runtime{subscription: true, opts: harness.StartOptions{CatalogOnly: true}, ready: domain.Readiness{Account: &domain.RuntimeAccount{Mode: "account"}, Models: []domain.Model{{ID: "old"}}}}
	if !r.CanRefreshModels() {
		t.Fatal("subscription cannot refresh")
	}
	update, err := r.subscriptionUpdate(sdkCapabilities{Probed: true, Models: []nativeModel{{Value: "next"}}})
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
	r.subscription = false
	if r.CanRefreshModels() {
		t.Fatal("fixed profile must not probe")
	}
}
