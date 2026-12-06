package attachments

import (
	"bytes"
	"os"
	"testing"

	"shioji/internal/domain"
)

func TestWorkspaceScopedDedupAndResumableStream(t *testing.T) {
	dir := t.TempDir()
	repo := New(dir)

	wsA := domain.NewID()
	wsB := domain.NewID()

	payload := bytes.Repeat([]byte("hello attachment stream payload\n"), 2000)
	first, err := Describe("notes.txt", payload)
	if err != nil {
		t.Fatal(err)
	}

	// Simulate partial upload (first half), then resume second half via PutStream.
	complete, resumeOffset, err := repo.PrepareStreamUpload(wsA, first)
	if err != nil || complete || resumeOffset != 0 {
		t.Fatalf("initial prepare: complete=%v offset=%d err=%v", complete, resumeOffset, err)
	}
	half := len(payload) / 2
	if _, err := repo.PutStream(wsA, first, 0, bytes.NewReader(payload[:half]), 16<<10, nil); err == nil {
		t.Fatal("expected error on truncated stream")
	}

	complete, resumeOffset, err = repo.PrepareStreamUpload(wsA, first)
	if err != nil || complete || resumeOffset != int64(half) {
		t.Fatalf("resume prepare: complete=%v offset=%d want=%d err=%v", complete, resumeOffset, half, err)
	}
	var acks []int64
	receipt, err := repo.PutStream(wsA, first, resumeOffset, bytes.NewReader(payload[half:]), 16<<10, func(n int64) error {
		acks = append(acks, n)
		return nil
	})
	if err != nil || !receipt.Complete || receipt.Offset != first.Size {
		t.Fatalf("resumed PutStream: receipt=%+v err=%v", receipt, err)
	}
	if len(acks) == 0 || acks[len(acks)-1] != first.Size {
		t.Fatalf("unexpected progress acks: %v", acks)
	}

	// Same content in SAME workspace with a new attachment ID must dedup immediately (0 bytes).
	second := first
	second.ID = domain.NewID()
	complete, resumeOffset, err = repo.PrepareStreamUpload(wsA, second)
	if err != nil || !complete || resumeOffset != second.Size {
		t.Fatalf("same-workspace dedup failed: complete=%v offset=%d err=%v", complete, resumeOffset, err)
	}
	p, err := repo.Path(wsA, second)
	if err != nil {
		t.Fatalf("deduped attachment path missing: %v", err)
	}
	gotBytes, err := os.ReadFile(p)
	if err != nil || !bytes.Equal(gotBytes, payload) {
		t.Fatalf("deduped bytes mismatch: err=%v len=%d", err, len(gotBytes))
	}

	// Same content in DIFFERENT workspace must NOT dedup across workspace boundaries.
	otherWS := first
	otherWS.ID = domain.NewID()
	complete, resumeOffset, err = repo.PrepareStreamUpload(wsB, otherWS)
	if err != nil || complete || resumeOffset != 0 {
		t.Fatalf("cross-workspace must not dedup: complete=%v offset=%d err=%v", complete, resumeOffset, err)
	}
}
