//go:build darwin && !ios

package mobileclient

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"shioji/internal/transport"
)

func TestMacBridgeSurvivesWorkerReplacement(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "worker's state")
	old, err := transport.StagedWorkerPath(dir, strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	ep := Endpoint{WorkerPath: old, StateDirectory: dir}
	// Exercise the actual SSH shell commands without accessing an installed app.
	run := func(relay bool) ([]byte, error) {
		command := strings.ReplaceAll(ep.bridgeCommand(relay), DefaultWorkerPath, home+DefaultWorkerPath)
		cmd := exec.Command("/bin/sh", "-c", command)
		cmd.Env = append(os.Environ(), "HOME="+home)
		return cmd.CombinedOutput()
	}
	install := func(file, version string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("#!/bin/sh\necho "+version+" \"$@\"\n"), 0700); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("/usr/bin/codesign", "--force", "--sign", "-", file).CombinedOutput(); err != nil {
			t.Fatalf("sign: %v %s", err, out)
		}
	}
	check := func(version string) {
		t.Helper()
		for relay, mode := range map[bool]string{false: "--bridge", true: "--relay-bridge"} {
			if out, err := run(relay); err != nil || string(out) != version+" "+mode+" --state-dir "+dir+"\n" {
				t.Fatalf("%s after upgrade: %v %q", mode, err, out)
			}
		}
	}
	install(old, "obsolete")
	install(home+DefaultWorkerPath, "app")
	for _, v := range []string{"b", "c"} {
		digest := strings.Repeat(v, 64)
		active, err := transport.StagedWorkerPath(dir, digest)
		if err != nil {
			t.Fatal(err)
		}
		install(active, v)
		if err := transport.SaveActiveWorker(dir, digest); err != nil {
			t.Fatal(err)
		}
		check(v)
		if err := os.Remove(active); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := run(true); err == nil {
		t.Fatal("silently fell back to superseded helper")
	}
	if err := os.Remove(old); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "active-worker.json")); err != nil {
		t.Fatal(err)
	}
	check("app")
}
