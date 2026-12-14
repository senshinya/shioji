//go:build !ios

package transport

import (
	"context"
	"os/exec"
)

func verifyExecutable(ctx context.Context, path string) error {
	return exec.CommandContext(ctx, "/usr/bin/codesign", "--verify", "--strict", path).Run()
}
