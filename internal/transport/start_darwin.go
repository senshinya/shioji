//go:build !ios

package transport

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

func startLocalSupervisor(ctx context.Context, directory, binary, codex string, log *os.File, pendingInstall bool) error {
	var err error
	if pendingInstall {
		if err := StartExecutionRuntime(ctx, directory); err != nil {
			return err
		}
	} else if _, markerErr := os.Lstat(filepath.Join(directory, "execution-host.json")); markerErr == nil {
		if err := StartExecutionRuntime(ctx, directory); err != nil {
			return err
		}
	} else if !os.IsNotExist(markerErr) {
		return markerErr
	} else {
		cmd := exec.Command(binary, "--state-dir", directory, "--codex", codex)
		cmd.Env = append(os.Environ(), "PATH=/opt/homebrew/bin:/usr/local/bin:"+os.Getenv("PATH"))
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		cmd.Stdout, cmd.Stderr = log, log
		if err = cmd.Start(); err != nil {
			return err
		}
		// Developer bootstraps without a prepared Runtime retain their own host.
		go func() { _ = cmd.Wait() }()
	}
	return nil
}

func registrationCancelled(context.Context) bool { return false }
