package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSparseLayoutMigration(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(p, []byte(`{"collapsed":{"command-output:old":true,"command-output:open":false,"group:prose":true,"other":false},"drafts":{"home":"keep"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	m := NewModel()
	if err := m.Load(p); err != nil {
		t.Fatal(err)
	}
	if len(m.Collapsed) != 3 || !m.Collapsed["group:prose"] {
		t.Fatal(m.Collapsed)
	}
	if err := m.SeparateLayout(p); err != nil {
		t.Fatal(err)
	}
	other := *m
	other.SetCollapsed("other", true)
	b, err := m.EncodeState()
	if err != nil || strings.Contains(string(b), "command-output:") {
		t.Fatal("layout leaked into draft state", err)
	}
	if err = WriteState(p, b); err != nil {
		t.Fatal(err)
	}
	m.CloseLayout()
	r := NewModel()
	if err = r.Load(p); err != nil {
		t.Fatal(err)
	}
	if x, ok := r.Collapsed["command-output:open"]; !ok || x || !r.Collapsed["other"] || r.Drafts["home"] != "keep" {
		t.Fatal(r.Collapsed)
	}
	if err = os.WriteFile(p+".layout", []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	r = NewModel()
	if err = r.Load(p); err != nil || r.Drafts["home"] != "keep" {
		t.Fatal("layout damage blocked drafts", err)
	}
}

func TestLayoutWriteFailureFallsBackToInline(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.json")
	m := NewModel()
	if err := m.SeparateLayout(p); err != nil {
		t.Fatal(err)
	}
	defer m.CloseLayout()
	if err := os.Remove(p + ".layout"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(p+".layout", 0700); err != nil {
		t.Fatal(err)
	}
	m.SetCollapsed("choice", true)
	m.Drafts["home"] = "keep"
	if _, err := m.EncodeState(); err != nil {
		t.Fatal(err)
	}
	if err := m.layout.writer.FlushLatest(); err == nil {
		t.Fatal("fixture must fail to replace a directory")
	}
	if err := m.Save(p); err != nil {
		t.Fatal(err)
	}
	restored := NewModel()
	if err := restored.Load(p); err != nil || !restored.Collapsed["choice"] || restored.Drafts["home"] != "keep" {
		t.Fatal("missing inline fallback", err)
	}
}
