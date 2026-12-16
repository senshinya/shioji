//go:build ios || android

package main

import (
	"shioji/internal/app"
	"shioji/internal/domain"
)

func newAlignmentTestApp(session domain.Session, detail domain.SessionDetail) *mobileApp {
	m := app.NewModel()
	m.Connected = true
	m.ConnectionEpoch = "epoch-1"
	m.ConnectionPhase = app.ConnectionIdle
	m.SessionID = session.ID
	m.Snapshot = domain.Snapshot{
		DeviceID:   "dev-1",
		Generation: "gen-1",
		Sequence:   max(int64(1), detail.Sequence),
		Sessions:   []domain.Session{session},
	}
	m.Details[session.ID] = detail
	return &mobileApp{
		mobileShared: newMobileShared(),
		model:        m,
		history:      make(map[string]*mobileTranscriptList),
	}
}
