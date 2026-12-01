package worker_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"shioji/internal/protocol"
	"shioji/internal/worker"
)

func TestWorkerTerminalPTYRunsCommandsResizesAndPropagatesExitCode(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "sterm-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	workdir := filepath.Join(dir, "proj")
	if err := os.MkdirAll(workdir, 0755); err != nil {
		t.Fatal(err)
	}
	resolvedWorkdir, err := filepath.EvalSymlinks(workdir)
	if err != nil {
		resolvedWorkdir = workdir
	}

	server, err := worker.New(context.Background(), worker.Config{Directory: dir})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close() })
	go server.Serve()

	sock := filepath.Join(dir, "worker.sock")
	dial := func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", sock)
	}

	// Discover device ID via normal protocol client.
	probeConn, err := dial(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	probe, err := protocol.Connect(context.Background(), probeConn, "")
	if err != nil {
		probeConn.Close()
		t.Fatal(err)
	}
	deviceID := probe.DeviceID
	if probe.TerminalStreamVersion != protocol.TerminalStreamVersion {
		t.Fatalf("expected worker to advertise TerminalStreamVersion=%d, got %d", protocol.TerminalStreamVersion, probe.TerminalStreamVersion)
	}
	probe.Close()

	// Upgrade a fresh connection to a live worker PTY.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	stream, err := protocol.OpenTerminal(ctx, dial, deviceID, protocol.TerminalOpenRequest{
		Workdir: workdir,
		Cols:    92,
		Rows:    31,
	})
	if err != nil {
		t.Fatalf("OpenTerminal failed: %v", err)
	}
	defer stream.Close()

	// Resize before checking `stty size` and `pwd`, then exit with status 7.
	if err := stream.Resize(111, 37); err != nil {
		t.Fatalf("Resize failed: %v", err)
	}
	script := "printf 'PWD=%s\\n' \"$(pwd -P)\"; printf 'SIZE=%s\\n' \"$(stty size)\"; exit 7\n"
	if _, err := stream.Write([]byte(script)); err != nil {
		t.Fatalf("Write failed: %v", err)
	}

	var out bytes.Buffer
	buf := make([]byte, 4096)
	readDone := make(chan error, 1)
	go func() {
		for {
			n, rerr := stream.Read(buf)
			if n > 0 {
				out.Write(buf[:n])
			}
			if errors.Is(rerr, io.EOF) {
				readDone <- nil
				return
			}
			if rerr != nil {
				readDone <- rerr
				return
			}
		}
	}()

	select {
	case rerr := <-readDone:
		if rerr != nil {
			t.Fatalf("stream Read error: %v", rerr)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out waiting for PTY exit; captured output:\n%s", out.String())
	}

	captured := out.String()
	if !strings.Contains(captured, "PWD="+resolvedWorkdir) {
		t.Fatalf("expected shell to start in workdir %q, output:\n%s", resolvedWorkdir, captured)
	}
	if !strings.Contains(captured, "SIZE=37 111") {
		t.Fatalf("expected resized PTY dimensions 'SIZE=37 111', output:\n%s", captured)
	}
	if code, ok := stream.ExitCode(); !ok || code != 7 {
		t.Fatalf("expected exit code 7, got code=%d ok=%v", code, ok)
	}
}

func TestWorkerTerminalClientCloseTearsDownPTYCleanly(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "sterm-close-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	server, err := worker.New(context.Background(), worker.Config{Directory: dir})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close() })
	go server.Serve()

	sock := filepath.Join(dir, "worker.sock")
	dial := func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", sock)
	}
	probeConn, err := dial(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	probe, err := protocol.Connect(context.Background(), probeConn, "")
	if err != nil {
		probeConn.Close()
		t.Fatal(err)
	}
	deviceID := probe.DeviceID
	probe.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	stream, err := protocol.OpenTerminal(ctx, dial, deviceID, protocol.TerminalOpenRequest{Cols: 80, Rows: 24})
	if err != nil {
		t.Fatalf("OpenTerminal failed: %v", err)
	}
	// Trigger a long sleep and close client immediately; server must tear down cleanly without blocking.
	_, _ = stream.Write([]byte("sleep 60\n"))
	if err := stream.Close(); err != nil {
		t.Fatalf("stream.Close failed: %v", err)
	}
}
