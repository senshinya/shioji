//go:build (darwin && !ios) || (linux && !android)

package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"shioji/internal/domain"
	"shioji/internal/supervisor"
	"shioji/internal/transport"
)

const (
	runtimeHostHealthCacheTTL  = 10 * time.Second
	runtimeHostSelfHealIdle    = 30 * time.Second
	runtimeHostSelfHealRetry   = 15 * time.Second
	runtimeHostSelfHealTimeout = 30 * time.Second
)

type runtimeSelfHealRecord struct {
	Target      string    `json:"target"`
	OperationID string    `json:"operationId,omitempty"`
	BuildID     string    `json:"buildId,omitempty"`
	AttemptedAt time.Time `json:"attemptedAt"`
}

func (s *Server) runtimeHostSelfHealPath() string {
	return filepath.Join(s.config.Directory, "supervisor", "runtime-self-heal.json")
}

func (s *Server) loadRuntimeSelfHealRecord() *runtimeSelfHealRecord {
	raw, err := os.ReadFile(s.runtimeHostSelfHealPath())
	if err != nil {
		return nil
	}
	var rec runtimeSelfHealRecord
	if err := json.Unmarshal(raw, &rec); err != nil || rec.Target == "" {
		return nil
	}
	return &rec
}

func (s *Server) saveRuntimeSelfHealRecord(rec runtimeSelfHealRecord) {
	dir := filepath.Dir(s.runtimeHostSelfHealPath())
	if err := os.MkdirAll(dir, 0700); err != nil {
		return
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		return
	}
	tmp, err := os.CreateTemp(dir, ".runtime-self-heal-*")
	if err != nil {
		return
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return
	}
	if err := tmp.Chmod(0600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return
	}
	if err := os.Rename(tmpName, s.runtimeHostSelfHealPath()); err != nil {
		_ = os.Remove(tmpName)
	}
}

func (s *Server) inspectRuntimeHostHealth(ctx context.Context, force bool) transport.RuntimeHostHealth {
	if s.checkRuntimeHost == nil && (s.build.Lifecycle != 1 || !s.build.SafeUpdate || (!s.build.RuntimeHosted && !s.build.Managed)) {
		return transport.RuntimeHostHealth{}
	}
	s.runtimeHostMu.Lock()
	if !force && !s.runtimeHostCheckedAt.IsZero() && time.Since(s.runtimeHostCheckedAt) < runtimeHostHealthCacheTTL {
		cached := s.runtimeHostCached
		s.runtimeHostMu.Unlock()
		return cached
	}
	check := s.checkRuntimeHost
	s.runtimeHostMu.Unlock()

	if check == nil {
		check = transport.CheckCurrentWorkerRuntimeHost
	}
	checkCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	health := check(checkCtx)

	s.runtimeHostMu.Lock()
	s.runtimeHostCached = health
	s.runtimeHostCheckedAt = time.Now()
	s.runtimeHostMu.Unlock()
	return health
}

func (s *Server) currentBuild(forceRuntimeCheck bool) domain.WorkerBuild {
	build := s.build
	health := s.inspectRuntimeHostHealth(s.ctx, forceRuntimeCheck)
	if health.NeedsHandoff {
		build.RuntimeHostStale = true
		build.RuntimeHostReason = health.Reason
		build.RuntimeHostTarget = health.Target
		s.wakeRuntimeHostSelfHeal()
	}
	return build
}

func (s *Server) wakeRuntimeHostSelfHeal() {
	if s.runtimeHostWake == nil {
		return
	}
	select {
	case s.runtimeHostWake <- struct{}{}:
	default:
	}
}

func (s *Server) runtimeHostSelfHealLoop() {
	defer s.wg.Done()
	interval := runtimeHostSelfHealIdle
	timer := time.NewTimer(interval)
	defer timer.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-s.runtimeHostWake:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		case <-timer.C:
		}
		if s.ctx.Err() != nil {
			return
		}
		callCtx, cancel := context.WithTimeout(s.ctx, runtimeHostSelfHealTimeout)
		dispatched, retrySoon := s.trySelfHealRuntimeHost(callCtx)
		cancel()
		if dispatched {
			interval = runtimeHostSelfHealIdle
		} else if retrySoon {
			interval = runtimeHostSelfHealRetry
		} else {
			interval = runtimeHostSelfHealIdle
		}
		timer.Reset(interval)
	}
}

// trySelfHealRuntimeHost autonomously hands off a managed background worker
// when its Runtime host has become stale (for example, after an external
// Shioji.app update on a headless Mac that only receives remote connections).
// It returns (dispatched, retrySoon), where retrySoon is true when the Runtime
// is stale and eligible but deferred because the device is currently busy.
func (s *Server) trySelfHealRuntimeHost(ctx context.Context) (bool, bool) {
	if s.updating.Load() || s.backgroundStopping.Load() {
		return false, false
	}
	if s.build.Lifecycle != 1 || !s.build.SafeUpdate || !s.build.Managed {
		return false, false
	}
	health := s.inspectRuntimeHostHealth(ctx, true)
	if !health.NeedsHandoff || health.Target == "" || health.AppHostPath == "" {
		return false, false
	}

	s.runtimeHostMu.Lock()
	attempted := s.runtimeHostAttempted
	s.runtimeHostMu.Unlock()
	if attempted == health.Target {
		return false, false
	}
	if rec := s.loadRuntimeSelfHealRecord(); rec != nil && rec.Target == health.Target {
		s.runtimeHostMu.Lock()
		s.runtimeHostAttempted = health.Target
		s.runtimeHostMu.Unlock()
		return false, false
	}

	if op, err := supervisor.Query(ctx, s.config.Directory, ""); err == nil && op.Phase != "" && (op.Phase == "blocked" || !op.Terminal()) {
		return false, false
	}
	if pending, err := transport.PendingWorkerMigration(s.config.Directory); err != nil || pending != nil {
		return false, false
	}
	if pending, err := transport.PendingDeviceRecovery(s.config.Directory); err != nil || pending != nil {
		return false, false
	}

	if s.activeTerminals.Load() > 0 {
		return false, true
	}
	ready, err := s.businessStopReady()
	if err != nil || !ready.Ready {
		return false, true
	}

	appWorker := filepath.Join(health.AppHostPath, "Contents", "MacOS", "shioji-worker")
	stageFn := s.stageSelfHealWorker
	if stageFn == nil {
		stageFn = transport.StageWorker
	}
	candidate, err := stageFn(ctx, s.config.Directory, appWorker)
	if err != nil {
		return false, true
	}
	if candidate.BuildID == "" || !candidate.SafeUpdate || candidate.Lifecycle != 1 || candidate.RuntimeHost < 1 {
		return false, false
	}
	if candidate.Schema != s.build.Schema {
		return false, false
	}
	if candidate.BuildID != s.build.BuildID && (s.build.BuiltAt <= 0 || candidate.BuiltAt < s.build.BuiltAt) {
		return false, false
	}

	stagedPath := appWorker
	dispatchFn := s.dispatchSelfHealUpdate
	if dispatchFn == nil {
		stagedPath, err = transport.StagedWorkerPath(s.config.Directory, candidate.BuildID)
		if err != nil {
			return false, false
		}
		dispatchFn = dispatchSelfHealSchemaUpgrade
	}

	in := domain.WorkerReplacement{
		ID:              "runtime-self-heal-" + domain.NewID(),
		Policy:          "when-idle",
		Explicit:        false,
		ExpectedBuildID: s.build.BuildID,
		BuildID:         candidate.BuildID,
		RuntimeHandoff:  true,
	}

	if supervisor.RuntimeHandoffHeld(s.config.Directory, s.store.DeviceID(), health.Target, in) {
		return false, false
	}
	s.runtimeHostMu.Lock()
	s.runtimeHostAttempted = health.Target
	s.runtimeHostMu.Unlock()
	s.saveRuntimeSelfHealRecord(runtimeSelfHealRecord{
		Target:      health.Target,
		OperationID: in.ID,
		BuildID:     candidate.BuildID,
		AttemptedAt: time.Now().UTC(),
	})

	if err := dispatchFn(ctx, s.config.Directory, stagedPath, s.store.DeviceID(), in); err != nil {
		return false, false
	}
	return true, false
}

func dispatchSelfHealSchemaUpgrade(ctx context.Context, directory, stagedPath, device string, in domain.WorkerReplacement) error {
	raw, err := json.Marshal(in)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, stagedPath,
		"--state-dir", directory,
		"--service-schema-upgrade", "start",
		"--service-device", device,
	)
	cmd.Stdin = bytes.NewReader(raw)
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return err
	}
	var reply struct {
		Error string
	}
	if err := json.Unmarshal(out.Bytes(), &reply); err != nil {
		return err
	}
	if reply.Error != "" {
		return errors.New(reply.Error)
	}
	return nil
}
