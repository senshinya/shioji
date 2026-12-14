package ui

import (
	"encoding/json"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func TestArtideckRemoteCardRechecksNewReplyAndReconnect(t *testing.T) {
	m := layoutModel()
	m.LocalDeviceID = "viewer"
	m.ActiveConnection = "remote"
	m.Connections = []app.DeviceConnection{{ID: "remote", DeviceID: "owner"}}
	m.Snapshot.Workspaces[0].DeviceID = "owner"
	m.WorkerMinor = protocol.ArtideckCardMinor
	ds := &app.DeviceState{Connected: true, ConnectionEpoch: "first", WorkerMinor: protocol.ArtideckCardMinor}
	m.DeviceStates = map[string]*app.DeviceState{"remote": ds}
	c := app.NewController("")
	v := New(m, c, "")
	ad := v.artideckDeviceFor("remote")
	ad.loaded = true
	ad.status = protocol.ArtideckStatus{Installed: true, HubRunning: true, HubPort: 27319}
	d := m.Details["s"]
	msg := domain.Item{ID: "first", Kind: "assistant", Final: true, Text: "[横屏布局](http://127.0.0.1:27319/artboard/PAD?key=demo)"}
	d.Items = []domain.Item{msg}
	m.Details["s"] = d
	ui := n.NewTester(v.View, 1280, 920)
	v.Sync()
	ui.Frame()
	take := func(preview bool) app.Job {
		t.Helper()
		j := welcomeJob(t, c, "artideck.card")
		q := j.Input.(protocol.ArtideckCardQuery)
		if j.ConnectionID != "remote" || q.IncludePreview != preview || q.Path != "/artboard/PAD" {
			t.Fatalf("wrong request: %+v", q)
		}
		return j
	}
	apply := func(j app.Job, pages int, boards int) {
		t.Helper()
		q := j.Input.(protocol.ArtideckCardQuery)
		res := protocol.ArtideckCardResult{Meta: &protocol.ArtideckArtifact{Title: "横屏布局", Type: "artboard", Artifact: "artboard/pad", ArtifactID: "PAD", Path: q.Path, BoardCount: boards, Pages: make([]protocol.ArtideckPageRef, pages)}}
		if q.IncludePreview {
			res.PreviewJPEG = makeArtideckDemoPreviewJPEG(t, boards == 16)
		}
		body, _ := json.Marshal(res)
		j.Apply(m, body, nil)
		v.Sync()
		ui.Frame()
		ui.Advance(time.Second)
	}
	apply(take(false), 4, 16)
	oldPreview := take(true)
	msg.ID = "next"
	d.Items = append(d.Items, msg)
	m.Details["s"] = d
	v.Sync()
	ui.Frame()
	apply(take(false), 47, 400)
	apply(oldPreview, 4, 16)
	apply(take(true), 47, 400)
	if !ui.HasText("画板 · 47 页 · 400 项") {
		t.Fatalf("new revision missing: %v", ui.Texts())
	}
	for len(c.Jobs) > 0 {
		if (<-c.Jobs).Method == "artideck.card" {
			t.Fatal("repeated link caused a request loop")
		}
	}
	ds.ConnectionEpoch = "second"
	v.Sync()
	ui.Frame()
	apply(take(false), 48, 410)
	apply(take(true), 48, 410)
	if !ui.HasText("画板 · 48 页 · 410 项") {
		t.Fatal("stale metadata after reconnect")
	}
}
