package ui

import "testing"

func TestSparseCommandOutputs(t *testing.T) {
	v := New(layoutModel(), nil, "")
	key := v.commandOutputKey("a", "")
	v.Model.Collapsed[key] = false
	var latest string
	v.syncCommandOutputs([]string{"a"}, &latest, "")
	if v.Model.Collapsed[key] {
		t.Fatal("lost manual open on restore")
	}
	v.syncCommandOutputs([]string{"a", "b"}, &latest, "")
	if len(v.Model.Collapsed) != 0 {
		t.Fatal("stored folded defaults")
	}
}

func TestTranscriptFingerprintBoundedAllocations(t *testing.T) {
	v := largeToolDisclosureModel(2000)
	d := v.Model.Details["s"]
	if n := testing.AllocsPerRun(3, func() { v.transcriptFingerprint("s", &d) }); n > 150 {
		t.Fatalf("fingerprint allocated %.0f objects", n)
	}
}
