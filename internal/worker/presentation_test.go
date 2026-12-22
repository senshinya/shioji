package worker_test

import (
	"bytes"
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
