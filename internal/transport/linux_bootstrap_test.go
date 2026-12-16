package transport

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"shioji/internal/domain"
	"shioji/internal/linuxworker"
)

func TestLinuxWorkerWithSymlinkedHome(t *testing.T) {
	base := t.TempDir()
	home := filepath.Join(base, "builder's home")
	if err := os.Symlink(filepath.Join(base, "data00"), home); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, ".local/state/shioji/worker")
	if err := os.MkdirAll(filepath.Join(base, "data00", ".local/state/shioji/worker"), 0700); err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(dir, "shioji-worker")
	script := `#!/bin/sh
test "$1" = --state-dir && test "$2" = "$HOME/.local/state/shioji/worker" || exit 1
echo '{"operation":{"deviceID":"device","phase":"applied"}}'
`
	if err := os.WriteFile(entry, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	physical, err := filepath.EvalSymlinks(entry)
	if err != nil {
		t.Fatal(err)
	}
	run := func(ctx context.Context, command string, in io.Reader, out, diag io.Writer) (int, error) {
		cmd := exec.CommandContext(ctx, "/bin/sh", "-c", command)
		cmd.Env = append(cmd.Environ(), "HOME="+home)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = in, out, diag
		err := cmd.Run()
		return cmd.ProcessState.ExitCode(), err
	}
	t.Run("install", func(t *testing.T) {
		open := signedLinuxTestArtifact(t)
		for _, tc := range []struct {
			worker, arch string
			wantError    string
		}{
			{physical, "amd64", ""},
			{entry, "amd64", ""},
			{physical, "arm64", "平台"},
			{filepath.Join(base, "other", "shioji-worker"), "amd64", "路径"},
		} {
			info := WorkerInfo{DeviceID: "device", Directory: dir, Worker: tc.worker, Build: &domain.WorkerBuild{OS: "linux", Arch: tc.arch}}
			got, err := installLinux(t.Context(), "amd64", func(ctx context.Context, command string, in io.Reader, out, diag io.Writer) (int, error) {
				if in != nil {
					return 0, json.NewEncoder(out).Encode(info)
				}
				return run(ctx, command, in, out, diag)
			}, open)
			if tc.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantError) {
					t.Errorf("%+v: %v", tc, err)
				}
			} else if err != nil || got.Worker != entry || got.Directory != dir {
				t.Errorf("install %+v: %+v, %v", tc, got, err)
			}
		}
	})
	t.Run("reconnect", func(t *testing.T) {
		probed := false
		got, err := BootstrapWithLinux(t.Context(), physical, dir, nil, func(ctx context.Context, command string, in io.Reader, out, diag io.Writer) (int, error) {
			if !probed {
				probed = true
				return 0, json.NewEncoder(out).Encode(WorkerInfo{DeviceID: "device", Directory: dir, Worker: physical, Build: &domain.WorkerBuild{OS: "linux", Arch: "amd64"}})
			}
			return run(ctx, command, in, out, diag)
		}, nil)
		if err != nil || got.Worker != entry || got.Directory != dir || got.DeviceID != "device" {
			t.Fatalf("reconnect: %+v, %v", got, err)
		}
	})
	t.Run("saved route", func(t *testing.T) {
		remote := RemoteWorker{LinuxArch: "amd64", Directory: dir, Worker: physical, Run: run}
		digest := fmt.Sprintf("%x", sha256.Sum256([]byte(script)))
		op, err := remote.Control(t.Context(), digest, "device", "status", "upgrade")
		if err != nil || op.Phase != "applied" {
			t.Fatalf("status: %+v %v", op, err)
		}
		stage := filepath.Join(dir, "updates", digest)
		if err = os.MkdirAll(stage, 0700); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(stage, "shioji-worker"), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
		op, err = remote.Install(t.Context(), "device", domain.WorkerReplacement{BuildID: digest}, true)
		if err != nil || op.Phase != "applied" {
			t.Fatalf("repair: %+v %v", op, err)
		}
		remote.Worker = filepath.Join(base, "other", "shioji-worker")
		if _, err = remote.Control(t.Context(), digest, "device", "status", "upgrade"); err == nil {
			t.Fatal("accepted a worker outside the installation")
		}
		if err = os.Rename(entry, entry+".original"); err != nil {
			t.Fatal(err)
		}
		if err = os.Symlink(entry+".original", entry); err != nil {
			t.Fatal(err)
		}
		remote.Worker = physical
		if _, err = remote.Control(t.Context(), digest, "device", "status", "upgrade"); err == nil {
			t.Fatal("accepted a symlink in place of the fixed worker")
		}
	})
}

func signedLinuxTestArtifact(t *testing.T) LinuxArtifact {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	previous := linuxworker.PublicKey
	t.Cleanup(func() { linuxworker.PublicKey = previous })
	linuxworker.PublicKey = base64.StdEncoding.EncodeToString(pub)
	f, err := os.CreateTemp(t.TempDir(), "worker")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	header := make([]byte, 64)
	copy(header, "\x7fELF\x02\x01")
	header[18] = 62
	if _, err = f.Write(header); err != nil {
		t.Fatal(err)
	}
	if err = linuxworker.Sign(f, linuxworker.Manifest{Arch: "amd64", Version: "1.0.0", BuiltAt: 1, Major: 2, Schema: 19}, priv); err != nil {
		t.Fatal(err)
	}
	return func(context.Context, string) (*os.File, error) { return os.Open(f.Name()) }
}

func TestLinuxInstallNeedsExactProbeAndNewDevice(t *testing.T) {
	for _, tc := range []struct {
		dir, output string
		code        int
		wantOpen    bool
	}{
		{"", "shioji-linux-missing-v1 amd64\n", 45, true},
		{"", "shioji-linux-missing-v1 arm64\n", 45, true},
		{"", "shioji-linux-missing-v1 amd64\n", 255, false},
		{"", "shioji-linux-missing-v1 ../other\n", 45, false},
		{"", "shioji-linux-missing-v1 amd64\nextra", 45, false},
		{"/home/test/state", "shioji-linux-missing-v1 amd64\n", 45, false},
	} {
		calls, opened := 0, false
		_, err := BootstrapWithLinux(t.Context(), "", tc.dir, func(ctx context.Context, arch string) (*os.File, error) {
			opened = true
			if !strings.Contains(tc.output, arch) {
				t.Fatal("wrong platform")
			}
			return nil, ErrWorkerMissing
		}, func(ctx context.Context, cmd string, in io.Reader, out, diag io.Writer) (int, error) {
			calls++
			if in != nil {
				t.Fatal("unexpected upload")
			}
			_, _ = io.WriteString(out, tc.output)
			return tc.code, errors.New("probe failed")
		}, nil)
		if err == nil || calls != 1 || opened != tc.wantOpen {
			t.Fatal(tc, calls, opened, err)
		}
	}
}

func TestLinuxRoutePersistsPlatformAndUsesNativeTools(t *testing.T) {
	info := WorkerInfo{Directory: "/home/a/.local/state/shioji/worker", Build: &domain.WorkerBuild{OS: "linux", Arch: "arm64"}}
	info.Worker = info.Directory + "/shioji-worker"
	ssh := SSH{Target: "builder"}.WithWorker(info)
	b, err := json.Marshal(ssh)
	if err != nil {
		t.Fatal(err)
	}
	var saved SSH
	if err = json.Unmarshal(b, &saved); err != nil || saved.LinuxArch != "arm64" || saved.Worker != info.Worker {
		t.Fatal(saved, err)
	}
	digest := strings.Repeat("c", 64)
	for _, script := range []func(string, string, string) (string, error){nativeWorkerStageScript, workerStageScript} {
		body, err := script(saved.StateDirectory, digest, saved.LinuxArch)
		if err != nil || strings.Contains(body, "codesign") || strings.Contains(body, "stat -f") || !strings.Contains(body, "sha256sum") {
			t.Fatal("non-Linux transfer script", err)
		}
		if _, err = script(saved.StateDirectory, digest, "../arm64"); err == nil {
			t.Fatal("unknown target")
		}
	}
	info.Build = nil
	if saved.WithWorker(info).LinuxArch != "" {
		t.Fatal("stale architecture on old Mac")
	}
}
