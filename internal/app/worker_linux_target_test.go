package app

import (
	"shioji/internal/domain"
	"testing"
)

func TestWorkerCandidateMatchesLinuxDevice(t *testing.T) {
	current := domain.WorkerBuild{BuildID: "source", SafeUpdate: true, OS: "linux", Arch: "arm64", BuiltAt: 1}
	for _, tc := range []struct {
		os, arch string
		phase    WorkerUpdatePhase
	}{
		{"darwin", "arm64", WorkerUpdateFailed}, {"linux", "amd64", WorkerUpdateFailed}, {"", "", WorkerUpdateFailed}, {"linux", "arm64", WorkerAvailable},
	} {
		next := domain.WorkerBuild{BuildID: "target", OS: tc.os, Arch: tc.arch, BuiltAt: 2}
		got := newWorkerService(&current, &next)
		if got.Phase != tc.phase || got.Automatic() != (tc.phase == WorkerAvailable) {
			t.Fatal(tc, got)
		}
	}
}
