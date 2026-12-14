//go:build darwin && !ios

package transport

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"shioji/internal/domain"
	"shioji/internal/protocol"
	"strings"
	"testing"
	"time"
)

// Explicitly opt in with a pinned test host and a signed Linux bundle. Never
// register a login service, overwrite an existing installation or use a model.
func TestLinuxSSHLive(t *testing.T) {
	target := os.Getenv("SHIOJI_TEST_LINUX_HOST")
	binary := os.Getenv("SHIOJI_TEST_MAC_WORKER")
	if target == "" || binary == "" {
		t.Skip("requires a Linux SSH test host and signed bundle")
	}
	ssh := SSH{Target: target}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	shell := func(script string) string {
		cmd, err := ssh.command(ctx, script)
		if err != nil {
			t.Fatal(err)
		}
		b, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("%v %s", e, b)
		}
		return strings.TrimSpace(string(b))
	}
	root := shell(`umask 077; mktemp -d "$HOME/.shioji-test.XXXXXXXX"`)
	if !filepath.IsAbs(root) || filepath.Clean(root) != root || !regexp.MustCompile(`^\.shioji-test\.[a-zA-Z0-9]{8}$`).MatchString(filepath.Base(root)) || strings.ContainsAny(root, "\r\n") {
		t.Fatal("bad isolated root")
	}
	dir := root + "/.local/state/shioji/worker"
	unit := fmt.Sprintf("shioji-demand-%x.service", sha256.Sum256([]byte(dir)))
	defer func() {
		var cleanup context.CancelFunc
		ctx, cleanup = context.WithTimeout(context.Background(), 20*time.Second)
		defer cleanup()
		if t.Failed() {
			t.Log(shell("tail -c 1500 " + shellQuote(dir+"/worker.log") + " 2>/dev/null || true; journalctl -q --user -u " + unit + " -n 8 --no-pager || true"))
		}
		shell("systemctl --user stop " + unit + " 2>/dev/null || true; test ! -S " + shellQuote(dir+"/worker.sock") + " && find " + shellQuote(root) + " -depth -delete")
	}()
	cmd := func(ctx context.Context, remote string) (*exec.Cmd, error) {
		return ssh.command(ctx, "export HOME="+shellQuote(root)+"; "+remote)
	}
	info, err := ssh.bootstrap(ctx, binary, cmd)
	if err != nil {
		t.Fatal(err)
	}
	if info.Directory != dir || info.Build == nil || info.Build.OS != "linux" || info.DeviceID == "" {
		t.Fatal("unexpected installation")
	}
	ssh = ssh.WithWorker(info)
	connect := func() *protocol.Client {
		conn, err := ssh.Dial(ctx)
		if err != nil {
			t.Fatal(err)
		}
		client, err := protocol.Connect(ctx, conn, info.DeviceID)
		if err != nil {
			conn.Close()
			t.Fatal(err)
		}
		return client
	}
	c := connect()
	var created domain.Workspace
	if err = c.Call(ctx, "workspace.create", protocol.WorkspaceInput{Name: "Linux probe", Folders: []string{root}}, &created); err != nil {
		c.Close()
		t.Fatal(err)
	}
	c.Close()
	again, err := ssh.bootstrap(ctx, "", cmd)
	if err != nil || again.DeviceID != info.DeviceID || again.Started {
		t.Fatalf("reuse: %v", err)
	}
	c = connect()
	defer c.Close()
	snapshot, err := c.ReadSnapshot(ctx)
	if err != nil || len(snapshot.Workspaces) != 1 || snapshot.Workspaces[0].ID != created.ID {
		t.Fatalf("workspace reconnect: %v", err)
	}
	var ready domain.Readiness
	if err = c.Call(ctx, "runtime.catalog", nil, &ready); err != nil {
		t.Fatal(err)
	}
	t.Logf("linux/%s protocol 2.%d, workspace persisted, %d harnesses", info.Build.Arch, c.Minor, len(ready.Harnesses))

	tty, e := protocol.OpenTerminal(ctx, ssh.Dial, info.DeviceID, protocol.TerminalOpenRequest{Workdir: root, Cols: 81, Rows: 24})
	if e != nil {
		t.Fatal(e)
	}
	defer tty.Close()
	if _, e = io.WriteString(tty, "printf 'LIVE_%s\\n' SHIOJI; exit\n"); e != nil {
		t.Fatal(e)
	}
	buf := make([]byte, 1024)
	var text strings.Builder
	timeout := time.AfterFunc(8*time.Second, func() { tty.Close() })
	defer timeout.Stop()
	for !strings.Contains(text.String(), "LIVE_SHIOJI") && text.Len() < 8192 {
		n, readErr := tty.Read(buf)
		text.Write(buf[:n])
		if readErr != nil {
			break
		}
	}
	tty.Close()
	if !strings.Contains(text.String(), "LIVE_SHIOJI") {
		t.Fatal("no terminal response")
	}
	t.Log("interactive PTY ok")
	replacement := os.Getenv("SHIOJI_TEST_LINUX_UPDATE")
	if replacement == "" {
		return
	}
	remote := RemoteWorker{Directory: dir, Worker: ssh.Worker, LinuxArch: ssh.LinuxArch, Run: func(ctx context.Context, script string, in io.Reader, out, diag io.Writer) (int, error) {
		cmd, e := ssh.command(ctx, script)
		if e != nil {
			return -1, e
		}
		cmd.Stdin, cmd.Stdout, cmd.Stderr = in, out, diag
		e = cmd.Run()
		return cmd.ProcessState.ExitCode(), e
	}}
	verified, e := ssh.InspectCandidate(ctx, replacement)
	if e != nil {
		t.Fatal(e)
	}
	if e = remote.Stage(ctx, verified.BuildID, func(ctx context.Context) (io.ReadCloser, string, error) {
		f, e := bundledLinux(replacement)(ctx, ssh.LinuxArch)
		return f, verified.BuildID, e
	}); e != nil {
		t.Fatal(e)
	}
	t.Log("native SSH staging ok")
	staged, err := ssh.StageWorker(ctx, replacement)
	if err != nil {
		t.Fatal(err)
	}
	if staged.OS != "linux" || staged.BuildID == info.Build.BuildID {
		t.Fatal("expected a distinct Linux artifact")
	}
	op := domain.WorkerReplacement{ID: domain.NewID(), ExpectedBuildID: info.Build.BuildID, BuildID: staged.BuildID, Explicit: true, Policy: "when-idle"}
	var result domain.WorkerUpdateResult
	err = c.Call(ctx, "worker.update", op, &result)
	c.Close()
	if err != nil {
		t.Log("update acknowledgement lost", err)
	}
	for deadline := time.Now().Add(40 * time.Second); ; {
		status, e := ssh.WorkerServiceControl(ctx, replacement, "status", op.ID, info.DeviceID)
		if e == nil && status.Phase == "applied" {
			break
		}
		if time.Now().After(deadline) || e == nil && status.Terminal() {
			t.Fatalf("upgrade: %v %s %s", e, status.Phase, status.Error)
		}
		time.Sleep(300 * time.Millisecond)
	}
	c = connect()
	defer c.Close()
	snapshot, err = c.ReadSnapshot(ctx)
	if err != nil || c.Worker.BuildID != staged.BuildID || len(snapshot.Workspaces) != 1 || snapshot.Workspaces[0].ID != created.ID {
		t.Fatalf("post upgrade: %v", err)
	}
	status, e := remote.Control(ctx, staged.BuildID, info.DeviceID, "status", op.ID)
	if e != nil || status.Phase != "applied" {
		t.Fatalf("native status: %v, %s", e, status.Phase)
	}
	t.Log("upgrade and identity continuity ok")
	c.Close()
	shell("systemctl --user stop " + unit)
	c = connect()
	defer c.Close()
	snapshot, err = c.ReadSnapshot(ctx)
	if err != nil || c.Worker.BuildID != staged.BuildID || len(snapshot.Workspaces) != 1 || snapshot.Workspaces[0].ID != created.ID {
		t.Fatalf("restart: %v", err)
	}
	t.Log("cold bridge restart ok")
}
