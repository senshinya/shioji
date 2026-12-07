package managedexec

import (
	"testing"
)

func TestScopePhaseTransitionsAndNonClobberingRollback(t *testing.T) {
	m, err := New(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	scope, err := m.Begin("sess-phase")
	if err != nil {
		t.Fatal(err)
	}
	phase, err := scope.Phase()
	if err != nil || phase != ScopePhaseActive {
		t.Fatalf("expected active phase, got %q (err=%v)", phase, err)
	}

	// PauseAdmission -> Maintenance -> undo -> Active
	undoPause, err := scope.PauseAdmission()
	if err != nil {
		t.Fatal(err)
	}
	if phase, err = scope.Phase(); err != nil || phase != ScopePhaseMaintenance {
		t.Fatalf("expected maintenance phase after PauseAdmission, got %q (err=%v)", phase, err)
	}
	if err = undoPause(); err != nil {
		t.Fatal(err)
	}
	if phase, err = scope.Phase(); err != nil || phase != ScopePhaseActive {
		t.Fatalf("expected active phase after undoPause, got %q (err=%v)", phase, err)
	}

	// BeginManualStop rollback must preserve concurrent fields like CancelledTurn.
	obs, err := scope.InspectMaintenance()
	if err != nil {
		t.Fatal(err)
	}
	undoManual, err := scope.BeginManualStop("op-manual", obs.Ref)
	if err != nil {
		t.Fatal(err)
	}
	if err = scope.RecordCancellation("turn-concurrent"); err != nil {
		t.Fatal(err)
	}
	if err = undoManual(); err != nil {
		t.Fatal(err)
	}
	if phase, err = scope.Phase(); err != nil || phase != ScopePhaseActive {
		t.Fatalf("expected active phase after manual stop rollback, got %q (err=%v)", phase, err)
	}
	if turn, err := scope.CancelledTurn(); err != nil || turn != "turn-concurrent" {
		t.Fatalf("manual stop rollback clobbered concurrent CancelledTurn: got %q (err=%v)", turn, err)
	}

	// AuthorizeRetirement -> Retiring
	if err = scope.AuthorizeRetirement("op-retire"); err != nil {
		t.Fatal(err)
	}
	if phase, err = scope.Phase(); err != nil || phase != ScopePhaseRetiring {
		t.Fatalf("expected retiring phase, got %q (err=%v)", phase, err)
	}

	// Detach -> Detached -> ResolveDetached -> Retiring/Fenced
	if err = scope.Detach(); err != nil {
		t.Fatal(err)
	}
	if phase, err = scope.Phase(); err != nil || phase != ScopePhaseDetached {
		t.Fatalf("expected detached phase, got %q (err=%v)", phase, err)
	}
	if err = scope.ResolveDetached(); err != nil {
		t.Fatal(err)
	}
	if phase, err = scope.Phase(); err != nil || phase != ScopePhaseRetiring {
		t.Fatalf("expected retiring phase after ResolveDetached, got %q (err=%v)", phase, err)
	}
}
