package domain

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestValidateDelegatedPermissionNonTotal(t *testing.T) {
	codexPerms := []string{"read-only", "default", "auto-approve", "yolo"}
	agyPerms := []string{"default", "plan", "yolo"}

	if got, err := ValidateDelegatedPermission("default", "read-only", codexPerms); err != nil || got != "read-only" {
		t.Fatalf("expected downgrade default -> read-only on codex, got %q err=%v", got, err)
	}
	if _, err := ValidateDelegatedPermission("default", "yolo", codexPerms); err == nil || !strings.Contains(err.Error(), "permission_escalation_denied") {
		t.Fatalf("expected escalation error for default -> yolo, got %v", err)
	}
	if _, err := ValidateDelegatedPermission("read-only", "", agyPerms); err == nil || !strings.Contains(err.Error(), "permission_unsupported") {
		t.Fatalf("expected unsupported error when read-only parent targets Antigravity without read-only, got %v", err)
	}
	if got, err := ValidateDelegatedPermission("auto-approve", "default", agyPerms); err != nil || got != "default" {
		t.Fatalf("expected auto-approve -> default on Antigravity, got %q err=%v", got, err)
	}
	if _, err := ValidateDelegatedPermission("auto-approve", "yolo", agyPerms); err == nil {
		t.Fatal("expected escalation error for auto-approve -> yolo")
	}
}

func TestOrchestrationPolicyValidationAndDefaults(t *testing.T) {
	def := DefaultOrchestrationPolicy()
	if err := def.Validate(); err != nil {
		t.Fatalf("default policy must validate: %v", err)
	}
	if def.MaxDepth != 2 || def.MaxFanout != 6 || def.CircuitBreakerLimit != 3 {
		t.Fatalf("unexpected defaults: %+v", def)
	}
	bad := def
	bad.MaxDepth = 9
	if err := bad.Validate(); err == nil {
		t.Fatal("expected error for MaxDepth=9")
	}
	dup := def
	dup.Peers = []OrchestrationPeerGrant{{DeviceID: "mac-mini", Enabled: true}, {DeviceID: "mac-mini", Enabled: true}}
	if err := dup.Validate(); err == nil {
		t.Fatal("expected duplicate peer rejection")
	}
}

func TestSessionLineageAndDelegationJSON(t *testing.T) {
	s := Session{
		ID:                   "ses_child",
		OrchestrationEnabled: true,
		Lineage: &SessionLineage{
			ParentSessionID: "ses_parent",
			RootSessionID:   "ses_root",
			Depth:           1,
		},
	}
	raw, err := json.Marshal(s)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var got Session
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !got.Lineage.IsDelegated() || got.Lineage.Depth != 1 || !got.OrchestrationEnabled {
		t.Fatalf("unexpected round-trip session: %+v", got)
	}
}
