//go:build ios || android

package main

import (
	"encoding/json"
	"testing"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func TestMobileArtideckPreviewRefreshesMountedCard(t *testing.T) {
	a := &mobileApp{mobileShared: newMobileShared(), model: app.NewModel(), controller: app.NewController("")}
	a.model.Connected = true
	a.model.ActiveConnection = "remote"
	a.model.ConnectionEpoch = "first"
	a.model.WorkerMinor = protocol.ArtideckCardMinor
	session := domain.Session{ID: "s", WorkspaceID: "w"}
	lk := app.ArtideckLinkMatch{Kind: "artboard", ArtifactID: "PAD", Path: "/artboard/PAD"}
	request := func(preview bool) app.Job {
		t.Helper()
		a.resolveMobileArtideckCardData(session, lk, false)
		select {
		case j := <-a.controller.Jobs:
			q, ok := j.Input.(protocol.ArtideckCardQuery)
			if !ok || q.IncludePreview != preview || j.ConnectionID != "remote" || q.Path != lk.Path {
				t.Fatalf("unexpected job %s %+v", j.Method, j.Input)
			}
			return j
		default:
			t.Fatal("no card request")
			return app.Job{}
		}
	}
	apply := func(j app.Job, count int) {
		t.Helper()
		rev := a.signals().artideckRev.Peek()
		result := protocol.ArtideckCardResult{Meta: &protocol.ArtideckArtifact{Type: "artboard", ArtifactID: "PAD", Path: lk.Path, BoardCount: count}}
		if j.Input.(protocol.ArtideckCardQuery).IncludePreview {
			result.PreviewJPEG = "preview"
		}
		body, _ := json.Marshal(result)
		j.Apply(a.model, body, nil)
		if rev == a.signals().artideckRev.Peek() {
			t.Fatal("card data changed without notifying mounted card")
		}
	}
	apply(request(false), 16)
	apply(request(true), 16)
	a.model.ConnectionEpoch = "second"
	apply(request(false), 400)
	if got := a.artideckState().cards["remote|w|s|/artboard/PAD"]; got.Meta.BoardCount != 400 || got.LightJPEG != "" {
		t.Fatal("old preview survived reconnect")
	}
	apply(request(true), 400)
}
