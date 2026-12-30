package mobileclient

import (
	"context"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func TestDevicePreviewReadsWholeWindowFromOwningWorkspace(t *testing.T) {
	for _, workspace := range []string{"project", "other"} {
		t.Run(workspace, func(t *testing.T) {
			signer := testSigner(t)
			endpoint, done := deviceCatalogSSHFixture(t, signer, func(_ ssh.Channel, codec *protocol.Codec, epoch string) error {
				page := domain.SessionDetail{Session: domain.Session{ID: "s", WorkspaceID: "project", ThreadID: "thread"}, Sequence: 8,
					History: &domain.HistoryWindow{First: 1, Last: 1, WindowFirst: 1, WindowLast: 2},
					Items:   []domain.Item{{ID: "question", Order: 1, Kind: "user"}}}
				if err := writeSearchFixture(codec, epoch, "session.history", page); err != nil {
					return err
				}
				page.Session.WorkspaceID = workspace
				page.History.First, page.History.Last = 2, 2
				page.Items = []domain.Item{{ID: "reply", Order: 2, Kind: "assistant"}}
				return writeSearchFixture(codec, epoch, "session.history", page)
			})
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			location := app.SessionLocation{DeviceID: "worker", WorkspaceID: "project", SessionID: "s"}
			got, err := ReadDeviceSessionHistory(ctx, SavedDevice{Endpoint: endpoint}, signer, nil, location, domain.HistoryQuery{SessionID: "s", ThreadID: "thread", Rounds: 3})
			if workspace == "project" {
				if err != nil || len(got.Items) != 2 || got.Items[1].ID != "reply" {
					t.Fatalf("missing latest reply, items=%d err=%v", len(got.Items), err)
				}
			} else if err == nil {
				t.Fatal("accepted a continuation from another workspace")
			}
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
		})
	}
}
