package worker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"shioji/internal/protocol"
)

func TestCleanWorkspaceRelPathRejectsTraversal(t *testing.T) {
	bad := []string{"../secret", "/etc/passwd", "a/../../b", "bad\x00name", `win\path`}
	for _, p := range bad {
		if _, err := cleanWorkspaceRelPath(p); err == nil {
			t.Fatalf("expected path %q to be rejected", p)
		}
	}
	if got, err := cleanWorkspaceRelPath("src/./main.go"); err != nil || got != "src/main.go" {
		t.Fatalf("unexpected cleaned path: %q %v", got, err)
	}
}

func TestReadWorkspaceFileBinaryAndUTF8ReadOnly(t *testing.T) {
	s, ws := memoryWorker(t, memoryHarness{id: "alpha"})
	dir := ws.Folders[0]
	if err := os.WriteFile(filepath.Join(dir, "hello.go"), []byte("package main\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bin.dat"), []byte{0x00, 0x01, 0x02, 0xff}, 0o644); err != nil {
		t.Fatal(err)
	}

	list, err := s.listWorkspaceFiles(protocol.WorkspaceFilesQuery{WorkspaceID: ws.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Entries) != 2 {
		t.Fatalf("expected 2 entries, got %+v", list.Entries)
	}

	txt, err := s.readWorkspaceFile(protocol.WorkspaceFileReadQuery{WorkspaceID: ws.ID, Path: "hello.go"})
	if err != nil || txt.Binary || !strings.Contains(txt.Content, "package main") {
		t.Fatalf("unexpected text file read: %+v err=%v", txt, err)
	}

	bin, err := s.readWorkspaceFile(protocol.WorkspaceFileReadQuery{WorkspaceID: ws.ID, Path: "bin.dat"})
	if err != nil || !bin.Binary || bin.Content != "" {
		t.Fatalf("expected binary detection without content, got %+v err=%v", bin, err)
	}
}
