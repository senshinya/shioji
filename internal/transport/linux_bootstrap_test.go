package transport

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"shioji/internal/domain"
)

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
