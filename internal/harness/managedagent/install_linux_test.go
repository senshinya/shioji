//go:build !android

package managedagent

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// This test uses a private HOME, a real pinned release and no model or account.
func TestLinuxCodexAppServerLive(t *testing.T) {
	if os.Getenv("SHIOJI_LIVE_CODEX_PACKAGE") != "1" {
		t.Skip("requires network and temporary disk space")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	root := t.TempDir()
	binary, err := Codex.Ensure(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, binary, "app-server")
	cmd.Dir = root
	cmd.Stderr = os.Stderr
	if err = os.Mkdir(filepath.Join(root, "codex-home"), 0700); err != nil {
		t.Fatal(err)
	}
	cmd.Env = []string{"HOME=" + root, "CODEX_HOME=" + filepath.Join(root, "codex-home"), "PATH=/usr/bin:/bin"}
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { in.Close(); cancel(); cmd.Wait() }()
	if _, err = fmt.Fprintln(in, `{"id":1,"method":"initialize","params":{"clientInfo":{"name":"shioji","version":"0.0.0"}}}`); err != nil {
		t.Fatal(err)
	}
	var reply struct {
		ID     int
		Result struct{ UserAgent string }
	}
	if err = json.NewDecoder(bufio.NewReader(out)).Decode(&reply); err != nil || reply.ID != 1 || reply.Result.UserAgent == "" {
		t.Fatalf("app-server initialize failed: %v", err)
	}
	t.Log("pinned Linux Codex initialized")
}
