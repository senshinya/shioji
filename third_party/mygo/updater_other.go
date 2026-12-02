//go:build !js && (!darwin || ios)

package mygo

import (
	"errors"
	"os/exec"
	"path/filepath"
)

func cleanDarwinUpdateLeftovers() {}

func darwinStagingParent(target string) string {
	return filepath.Dir(target)
}

func darwinHelperCommand(pid int, target, bundle, work string) *exec.Cmd {
	return nil
}

func runDarwinUpdateHelper(args []string) error {
	return errors.New("mygo: update helper is only supported on macOS")
}

