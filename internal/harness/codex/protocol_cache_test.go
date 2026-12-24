package codex

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAlternatingProtocolImages(t *testing.T) {
	dir := t.TempDir()
	schema, err := filepath.Abs("testdata/request-shapes-0167.json")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "cli")
	if err = os.WriteFile(path, []byte(`#!/bin/sh
if [ "$1" = "--version" ]; then echo "$PROFILE" >> "$LOG"; exit 0; fi
/bin/cp "$SRC" "$5/ClientRequest.json"
`), 0700); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a", "b", "a"} {
		if _, _, err := compatibleExecutable(t.Context(), path, []string{"PROFILE=" + id, "LOG=" + dir + "/count", "SRC=" + schema}); err != nil {
			t.Fatal(err)
		}
	}
	data, _ := os.ReadFile(dir + "/count")
	if strings.TrimSpace(string(data)) != "a\nb" {
		t.Fatal("probe cache evicted first profile", string(data))
	}
}

func TestSharedProtocolUsesOnlyInstallationContext(t *testing.T) {
	a := []string{"HOME=/same", "CODEX_HOME=/a", "PATH=/bin"}
	b := []string{"PATH=/bin", "HOME=/same", "CODEX_HOME=/b"}
	if protocolKey("image", a, true) != protocolKey("image", b, true) {
		t.Fatal("trusted CLI probe still keyed by profile")
	}
	if protocolKey("image", a, false) == protocolKey("image", b, false) {
		t.Fatal("arbitrary wrapper shared between profiles")
	}
	if protocolKey("image", a, true) == protocolKey("image", append(b, "PROFILE=x"), true) || protocolKey("image", a, true) == protocolKey("other", b, true) {
		t.Fatal("environment or image changed")
	}
	if a[1] != "CODEX_HOME=/a" {
		t.Fatal("mutated process environment")
	}
}

func TestSharedSchemaRevalidatedAcrossWorkers(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	dir := t.TempDir()
	schema, err := filepath.Abs("testdata/request-shapes-0167.json")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "cli")
	if err = os.WriteFile(path, []byte(`#!/bin/sh
if [ "$1" = "--version" ]; then echo "$CODEX_HOME" >> "$LOG"; exit 0; fi
/bin/cp "$SRC" "$5/ClientRequest.json"
`), 0700); err != nil {
		t.Fatal(err)
	}
	env := []string{"CODEX_HOME=/private/a", "LOG=" + dir + "/count", "SRC=" + schema}
	image, err := installedExecutable(path, env)
	if err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		if _, _, e := probeProtocol(t.Context(), image, env, true); e != nil {
			t.Fatal(e)
		}
	}
	check()
	env[0] = "CODEX_HOME=/private/b"
	check()
	data, _ := os.ReadFile(dir + "/count")
	if strings.Count(string(data), "\n") != 1 || strings.Contains(string(data), "/private/") {
		t.Fatal("duplicate or nonisolated schema probe", string(data))
	}
	if err = os.WriteFile(schemaCachePath(image.version, env), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	check()
	env = append(env, "PATH=/bin")
	check()
	data, _ = os.ReadFile(dir + "/count")
	if strings.Count(string(data), "\n") != 3 {
		t.Fatal("changed environment or invalid schema reused", string(data))
	}
}

func TestLateSignatureDoesNotRepeatCompletedProbe(t *testing.T) {
	dir := t.TempDir()
	schema, err := filepath.Abs("testdata/request-shapes-0167.json")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "cli")
	if err = os.WriteFile(path, []byte(`#!/bin/sh
if [ "$1" = "--version" ]; then echo x >> "$LOG"; exit 0; fi
/bin/cp "$SRC" "$5/ClientRequest.json"
`), 0700); err != nil {
		t.Fatal(err)
	}
	env := []string{"CODEX_HOME=" + dir + "/a", "LOG=" + dir + "/count", "SRC=" + schema}
	image, err := installedExecutable(path, env)
	if err != nil {
		t.Fatal(err)
	}
	for _, shared := range []bool{false, true} {
		if _, _, err := cachedProtocol(t.Context(), image, env, shared); err != nil {
			t.Fatal(err)
		}
	}
	data, _ := os.ReadFile(dir + "/count")
	if string(data) != "x\n" {
		t.Fatal("reprobed after verification", string(data))
	}
}

func TestProfileProtocolStableAcrossWorkerHandoff(t *testing.T) {
	env := stripProfileEnvironment([]string{"SHIOJI_WORKER_INSTANCE=a", "SHIOJI_SUPERVISOR_OPERATION=old", "SHIOJI_WORKER_LIFECYCLE_FD=3", "SHIOJI_WORKER_PAUSED=true", "PATH=/bin", "SHIOJI_CUSTOM=yes"})
	if strings.Join(env, ",") != "PATH=/bin,SHIOJI_CUSTOM=yes" {
		t.Fatal("worker lifecycle leaked into profile", env)
	}
}
