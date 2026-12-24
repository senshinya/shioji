//go:build !android

package transport

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"shioji/internal/linuxworker"
	"shioji/internal/supervisor"
)

func verifyExecutable(ctx context.Context, path string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = linuxworker.Verify(f, runtime.GOARCH)
	return err
}

const AppHostResponsibleEnv = "SHIOJI_APP_HOST_RESPONSIBLE"

type RuntimeHostHealth struct {
	NeedsHandoff                                           bool
	Reason, Target, AppHostPath, RunningPath, ExpectedPath string
	RunningPID                                             int
}

// Linux services are not hosted by a macOS application bundle.
func CheckLocalRuntimeHost(context.Context, string, string) RuntimeHostHealth {
	return RuntimeHostHealth{}
}
func CheckCurrentWorkerRuntimeHost(context.Context) RuntimeHostHealth { return RuntimeHostHealth{} }
func IsCurrentProcessInsideAppHost(context.Context) bool              { return false }

func CheckInstallationRuntime(ctx context.Context, dir, registration string) error {
	if registration != "" {
		return errors.New("Linux 不支持 Apple 后台项")
	}
	return verifyExecutable(ctx, filepath.Join(dir, "shioji-worker"))
}
func StartExecutionRuntime(ctx context.Context, dir string) error {
	if err := CheckInstallationRuntime(ctx, dir, ""); err != nil {
		return err
	}
	return startLinuxService(ctx, dir, filepath.Join(dir, "shioji-worker"))
}
func HandoffWorkerInstallation(ctx context.Context, dir string, install supervisor.LegacyInstall) error {
	if err := supervisor.InstallationHandoff(dir, install); err != nil {
		return err
	}
	if err := StartExecutionRuntime(ctx, dir); err != nil {
		return err
	}
	return install.Lease.Close()
}
