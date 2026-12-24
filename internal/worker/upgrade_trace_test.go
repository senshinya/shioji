package worker

import (
	"os"
	"path/filepath"
	"shioji/internal/domain"
	"shioji/internal/supervisor"
	"strings"
	"testing"
)

func TestShutdownDiagnosticSeparatesProducers(t *testing.T) {
	s, _ := memoryWorker(t, memoryHarness{id: "private-profile-name"})
	s.config.ServiceInstance = "current"
	ready, err := s.DrainService(supervisor.Control{Instance: "current", OperationID: "trace", Replacement: domain.WorkerReplacement{Policy: "when-idle"}})
	if err != nil || !ready.Ready {
		t.Fatal(ready, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(s.Directory(), "supervisor", "timings", "trace.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"producers", "sessions", "catalogs", "titles", "storage", "owner-release", "ticketReads"} {
		if !strings.Contains(string(data), key) {
			t.Error("missing", key)
		}
	}
	if strings.Contains(string(data), s.Directory()) || strings.Contains(string(data), "private-profile-name") {
		t.Fatal("leaked private data")
	}
}
