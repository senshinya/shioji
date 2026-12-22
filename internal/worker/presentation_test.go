package worker_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"shioji/internal/attachments"
	"shioji/internal/domain"
	"shioji/internal/protocol"
	"shioji/internal/worker"
)

func TestPresentationScopedToOriginalTurn(t *testing.T) {
	_, c, provider := startServer(t)
	var w domain.Workspace
	call(t, c, "workspace.create", worker.WorkspaceInput{Name: "Data", Folders: []string{t.TempDir()}}, &w)
	data := []byte("id,cost\na,42\n")
	a, err := attachments.Describe("build.csv", data)
	if err != nil {
		t.Fatal(err)
	}
	var receipt attachments.Receipt
	call(t, c, "attachment.put", map[string]any{"workspaceId": w.ID, "attachment": a, "data": data}, &receipt)
	var ready domain.Readiness
	call(t, c, "readiness", nil, &ready)
	in := domain.Submission{OperationID: "presentation", Text: "SHIOJI_INTERACTIVE_FIXTURE", WorkspaceID: w.ID, Attachments: []domain.Attachment{a}, Config: domain.RunConfig{Model: ready.Models[0].ID, Permission: "read-only"}}
	var op domain.Operation
	call(t, c, "session.submit", in, &op)
	var d domain.SessionDetail
	wait(t, func() bool {
		call(t, c, "session", worker.SessionQuery{ID: op.SessionID}, &d)
		return d.Session.Status == domain.ExecutionCompleted
	})
	q := protocol.PresentationQuery{SessionID: op.SessionID, WorkspaceID: w.ID, Revision: a.SHA256}
	for _, i := range d.Items {
		if i.Kind == "user" {
			q.SourceID = i.ID
		}
		if i.Kind == "assistant" && strings.Contains(i.Text, "shioji-ui v1") {
			q.ItemID = i.ID
		}
	}
	if q.ItemID == "" || q.SourceID == "" {
		t.Fatalf("missing items: %+v", d.Items)
	}
	var page protocol.PresentationPage
	if err := c.Call(t.Context(), "presentation.read", q, &page); err != nil || !page.CSV || !bytes.Equal(data, page.Data) {
		t.Fatalf("%v, %+v, %+v", err, page, d.Items)
	}
	for _, edit := range []func(*protocol.PresentationQuery){
		func(q *protocol.PresentationQuery) { q.WorkspaceID = "other" },
		func(q *protocol.PresentationQuery) { q.SessionID = "other" },
		func(q *protocol.PresentationQuery) { q.Revision = "wrong" },
		func(q *protocol.PresentationQuery) { q.ItemID = q.SourceID },
		func(q *protocol.PresentationQuery) { q.SourceID = q.ItemID },
		func(q *protocol.PresentationQuery) { q.Offset = len(data) },
	} {
		wrong := q
		edit(&wrong)
		if c.Call(t.Context(), "presentation.read", wrong, &page) == nil {
			t.Fatalf("unexpected access %+v", wrong)
		}
	}
	if !strings.Contains(strings.Join(provider.Inputs(), " "), "shioji_ui_guide") {
		t.Error("guide missing from actual model request")
	}
}

func TestPresentationModelContext(t *testing.T) {
	_, c, provider := startServer(t)
	var w domain.Workspace
	call(t, c, "workspace.create", worker.WorkspaceInput{Name: "Presentation", Folders: []string{t.TempDir()}}, &w)
	var ready domain.Readiness
	call(t, c, "readiness", nil, &ready)
	first := "Summarize the sample"
	stream := make(chan string, 1)
	stream <- "Result\n\n```shioji-ui v1\nroot = Column([bad])\nbad = Unknown(\"private sample\")\n```"
	close(stream)
	provider.StreamMessage(stream, "Report")
	in := domain.Submission{OperationID: "guide-1", Text: first, WorkspaceID: w.ID, Config: domain.RunConfig{Model: ready.Models[0].ID, Permission: "read-only"}}
	submit := func(n int) domain.SessionDetail {
		t.Helper()
		var op domain.Operation
		call(t, c, "session.submit", in, &op)
		in.SessionID = op.SessionID
		var d domain.SessionDetail
		wait(t, func() bool {
			call(t, c, "session", worker.SessionQuery{ID: op.SessionID}, &d)
			return len(d.Turns) == n && d.Session.Status == domain.ExecutionCompleted
		})
		return d
	}
	d := submit(1)
	check := func(n int, want string, issue bool) {
		t.Helper()
		var body struct {
			Input []struct {
				Role    string
				Content []struct{ Text string }
			}
		}
		if err := json.Unmarshal([]byte(provider.Inputs()[n-1]), &body); err != nil {
			t.Fatal(err)
		}
		var dev string
		var last string
		for _, entry := range body.Input {
			for _, content := range entry.Content {
				switch entry.Role {
				case "developer":
					if strings.Contains(content.Text, "Shioji can render") {
						dev = content.Text
					}
				case "user":
					last = content.Text
				}
			}
		}
		if dev == "" && n == 1 {
			// An older app-server may legitimately have only the MCP route.
			dir := t.TempDir()
			if err := exec.CommandContext(t.Context(), "codex", "app-server", "generate-json-schema", "--experimental", "--out", dir).Run(); err != nil {
				t.Fatal(err)
			}
			spec, err := os.ReadFile(filepath.Join(dir, "ClientRequest.json"))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Contains(spec, []byte(`"additionalContext"`)) || !bytes.Contains(spec, []byte(`"application"`)) {
				t.Skip("installed app-server lacks application context")
			}
		}
		if last != want || dev == "" || strings.Contains(dev, "private sample") || strings.Contains(dev, "Shioji renderer:") != issue {
			t.Fatalf("turn %d user matches=%t guide=%t expected feedback=%t got=%t", n, last == want, dev != "", issue, strings.Contains(dev, "Shioji renderer:"))
		}
	}
	check(1, first, false)
	for _, it := range d.Items {
		if it.Kind == "assistant" && strings.Contains(it.Text, "shioji-ui v1") {
			in.PresentationFeedback = &domain.PresentationFeedback{ItemID: it.ID, TurnID: it.TurnID, Revision: fmt.Sprintf("%x", sha256.Sum256([]byte(it.Text))), Issue: domain.PresentationSyntax}
		}
	}
	if in.PresentationFeedback == nil {
		t.Fatal("missing final block")
	}
	for n := 2; n <= 3; n++ {
		next := make(chan string, 1)
		next <- "OK"
		close(next)
		provider.StreamMessage(next, "Report")
		in.OperationID = fmt.Sprintf("guide-%d", n)
		in.Text = fmt.Sprintf("Follow up %d", n)
		submit(n)
		check(n, in.Text, n == 2) // old report replayed on turn 3 must be ignored.
	}
}
