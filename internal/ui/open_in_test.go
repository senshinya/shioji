package ui

import (
	"slices"
	"strings"
	"testing"

	"shioji/internal/app"
)

func TestDetectOpenInTargetsAndCustomEditors(t *testing.T) {
	installed := map[string]bool{
		"com.todesktop.230313mzl4w4u92": true,
		"com.apple.finder":              true,
	}
	custom := []app.CustomEditor{
		{ID: "nvim", Name: "Neovim", Program: "/opt/homebrew/bin/nvim", Args: []string{"+{line}", "{file}"}, SupportsRemote: false},
	}
	targets := detectOpenInTargets(custom, func(bundleID, _ string) bool { return installed[bundleID] })
	var ids []string
	for _, tgt := range targets {
		ids = append(ids, tgt.ID)
	}
	want := []string{"cursor", "finder", "nvim"}
	if !slices.Equal(ids, want) {
		t.Fatalf("expected targets %v, got %v", want, ids)
	}
}

func TestBuildOpenInCommandLocalRemoteAndSafeCustomArgs(t *testing.T) {
	dir := t.TempDir()

	// Local Finder reveal file
	prog, args, err := buildOpenInCommand(builtinOpenInTargets[4], openInRequest{Dir: dir, File: dir + "/main.go"})
	if err != nil || prog != "/usr/bin/open" || !slices.Equal(args, []string{"-R", dir + "/main.go"}) {
		t.Fatalf("unexpected finder command: %q %v %v", prog, args, err)
	}

	// Remote Cursor SSH URI with line
	prog, args, err = buildOpenInCommand(builtinOpenInTargets[0], openInRequest{
		Dir:     "/srv/repo",
		File:    "/srv/repo/app.go",
		Line:    42,
		Remote:  true,
		SSHHost: "dev@box.tail.ts.net",
	})
	if err != nil || prog != "/usr/bin/open" || len(args) != 1 || !strings.HasPrefix(args[0], "cursor://vscode-remote/ssh-remote+dev@box.tail.ts.net/srv/repo/app.go:42") {
		t.Fatalf("unexpected remote cursor URI: %q %v %v", prog, args, err)
	}

	// Remote Finder rejected
	if _, _, err := buildOpenInCommand(builtinOpenInTargets[4], openInRequest{Dir: "/srv/repo", Remote: true, SSHHost: "box"}); err == nil {
		t.Fatal("expected Finder to be rejected for remote workspaces")
	}

	// Custom editor safe argv expansion (shell metacharacters remain literal in argv, never interpreted)
	custom := openInTarget{
		ID:   "subl",
		Name: "Sublime",
		Custom: &app.CustomEditor{
			Program: "/usr/local/bin/subl",
			Args:    []string{"{file}:{line}", "{dir}"},
		},
	}
	evilFile := dir + "/a;rm -rf /.go"
	prog, args, err = buildOpenInCommand(custom, openInRequest{Dir: dir, File: evilFile, Line: 7})
	if err != nil || prog != "/usr/local/bin/subl" || len(args) != 2 || args[0] != evilFile+":7" {
		t.Fatalf("unexpected custom editor argv: %q %v %v", prog, args, err)
	}
}
