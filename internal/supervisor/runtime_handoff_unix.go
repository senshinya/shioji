//go:build (darwin && !ios) || (linux && !android)

package supervisor

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"shioji/internal/domain"
	"time"
)

// The bootstrap cannot publish current.json until the old supervisor exits.
// Keep a pointer to its original receipt, never a second copy of its phase.
func (j journal) runtimePointer() string { return filepath.Join(j.directory, "runtime-handoff.json") }
func (j journal) latestRuntime() (Operation, error) {
	var pointer struct{ ID string }
	err := readJSON(j.runtimePointer(), &pointer)
	if errors.Is(err, os.ErrNotExist) {
		return Operation{}, nil
	}
	if err != nil {
		return Operation{}, err
	}
	return j.load(pointer.ID)
}
func runtimeTarget(target string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(target))) }
func sameInstallation(op Operation, device, target string, in domain.WorkerReplacement) bool {
	return op.Input.ID != "" && op.DeviceID == device && op.Installation == runtimeTarget(target) &&
		op.Input.RuntimeHandoff && !op.Input.SchemaMigration && op.Input.BuildID == in.BuildID
}
func sameRuntimeRequest(op Operation, device, target string, in domain.WorkerReplacement) bool {
	return sameInstallation(op, device, target, in) && op.Input.ExpectedBuildID == in.ExpectedBuildID && op.Input.Policy == in.Policy
}

// For a managed worker that has recovered on the old build, a prior failure or
// cancellation remains authoritative across changes of PID and GUI restarts.
func RuntimeHandoffHeld(directory, device, target string, in domain.WorkerReplacement) bool {
	op, err := (journal{filepath.Join(directory, "supervisor")}).latestRuntime()
	return err != nil || sameInstallation(op, device, target, in) && op.Phase != "applied"
}

// Only the local controller uses this overlay. The bootstrap itself must see
// the unmodified fixed-host status for its before/after ownership checks.
func RuntimeHandoffStatus(directory, device string) (Operation, bool) {
	j := journal{filepath.Join(directory, "supervisor")}
	op, err := j.latestRuntime()
	if err != nil || op.Input.ID == "" || device != "" && op.DeviceID != device {
		return Operation{}, false
	}
	current, err := j.current()
	if err != nil || current.Input.ID == op.Input.ID || current.Created.After(op.Created) {
		return Operation{}, false
	}
	return checkSchemaBootstrapStatus(directory, op), true
}

// LocalUpdateInProgress reads the journal without waiting for the supervisor
// socket. A completed receipt alone never explains a new disconnection.
func LocalUpdateInProgress(directory, device string) (Operation, bool) {
	op, ok := RuntimeHandoffStatus(directory, device)
	if !ok {
		var err error
		op, err = (journal{filepath.Join(directory, "supervisor")}).current()
		if err != nil {
			return Operation{}, false
		}
	}
	if op.Input.ID == "" || op.DeviceID == "" || device != "" && op.DeviceID != device || op.Terminal() || op.Created.IsZero() || !op.ExpiresAt.IsZero() && time.Now().After(op.ExpiresAt) {
		return Operation{}, false
	}
	return op, true
}
