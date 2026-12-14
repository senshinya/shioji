//go:build !android

package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"shioji/internal/transport"
)

// Only restart a previously initialized installation. A plain bridge must
// never silently replace a lost database with a new device identity.
func prepareBridge(ctx context.Context, dir string) error {
	if _, err := os.Stat(filepath.Join(dir, "state.sqlite")); err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	_, err = transport.EnsureLocalWorker(ctx, dir, exe, "")
	return err
}

func serviceRegistration(ctx context.Context, dir, action string) error {
	s, err := transport.LinuxRegistration(ctx, dir, action)
	if err != nil {
		s.Message = err.Error()
	}
	return errors.Join(err, json.NewEncoder(os.Stdout).Encode(s))
}
