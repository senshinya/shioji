//go:build ios || android

package main

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
)

func TestMobileReplyRemountPreservesVisibleText(t *testing.T) {
	for _, event := range []string{"part", "partAndFinal", "partThenFinal", "question", "questionAndFinal", "truncated", "correctedPrefix"} {
		t.Run(event, func(t *testing.T) {
			session := domain.Session{ID: "s", ThreadID: "thread", Status: domain.ExecutionRunning}
			d := domain.SessionDetail{Session: session, HistoryLoaded: true, Turns: []domain.Turn{{ID: "t", Status: "running"}}, Items: []domain.Item{
				{ID: "user", TurnID: "t", Order: 1, Kind: "user", Text: "检查", Final: true},
				{ID: "reply", TurnID: "t", Order: 2, Kind: "assistant", Status: "running", Text: "Prefix."},
			}}
			m := app.NewModel()
			m.Connected = true
			m.SessionID = session.ID
			m.Snapshot = domain.Snapshot{DeviceID: "dev", Generation: "gen", Sessions: []domain.Session{session}}
			a := &mobileApp{mobileShared: newMobileShared(), model: m, history: make(map[string]*mobileTranscriptList)}
			sync := func() { m.Details["s"] = d; m.Sequence++; a.Sync() }
			sync()
			tt := ui.NewTester(func() {
				a.renderTranscript(nil, session, m.Details["s"], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
			}, 394, 700)
			defer tt.Close()
			tt.Frame()
			tt.Advance(300 * time.Millisecond)
			count := func() int { return strings.Count(strings.Join(tt.Texts(), ""), "正文") }
			for range 6 {
				d.Items = slices.Clone(d.Items)
				d.Items[1].Text += strings.Repeat("正文", 10)
				sync()
				for range 3 {
					tt.Frame()
				}
			}
			shown := count()
			if shown <= 0 || shown >= 60 {
				t.Fatalf("missing in-flight text, got %d", shown)
			}
			d.Items = slices.Clone(d.Items)
			reply := &d.Items[1]
			switch event {
			case "part", "partAndFinal", "partThenFinal":
				reply.Parts = []domain.ContentPart{{Kind: "text", Text: "补充记录"}}
			case "question", "questionAndFinal":
				reply.Text += "\n\n是否继续？"
				reply.Questions = []domain.Question{{ID: "q", Text: "是否继续？", Custom: true}}
			case "truncated":
				reply.Truncated = true
			case "correctedPrefix":
				reply.Text = "Pre"
			}
			if event == "partAndFinal" || event == "questionAndFinal" || event == "correctedPrefix" {
				reply.Final = true
				reply.Status = "completed"
			}
			sync()
			if event == "correctedPrefix" {
				tt.Advance(time.Second)
				if !tt.HasText("Pre") || tt.HasText("Prefix.") {
					t.Fatalf("stale reply after correction: %v", tt.Texts())
				}
				return
			}
			for frame := range 60 {
				if event == "partThenFinal" && frame == 1 {
					d.Items = slices.Clone(d.Items)
					d.Items[1].Final = true
					d.Items[1].Status = "completed"
					sync()
				}
				tt.Frame()
				next := count()
				if next < shown || next > shown+6 {
					t.Fatalf("frame %d text jumped %d -> %d", frame, shown, next)
				}
				shown = next
			}
			if shown != 60 {
				t.Fatalf("unfinished reply, got %d", shown)
			}
		})
	}
}

func TestRemoteToolInsertionRevealsOnce(t *testing.T) {
	session := domain.Session{ID: "s", ThreadID: "thread", Status: domain.ExecutionRunning}
	now := time.Now()
	d := domain.SessionDetail{Session: session, HistoryLoaded: true, Turns: []domain.Turn{{ID: "t", Status: "running", StartedAt: &now}}, Items: []domain.Item{
		{ID: "prompt", Kind: "user", Order: 1, TurnID: "t", Text: "检查", Status: "sent", Final: true},
		{ID: "tool", Kind: "tool", Order: 2, TurnID: "t", Name: "go test", Presentation: "command", Status: "running"},
	}}
	m := app.NewModel()
	m.Connected = true
	m.SessionID = session.ID
	m.ConnectionEpoch = "online"
	m.Snapshot = domain.Snapshot{DeviceID: "dev", Generation: "gen", Sessions: []domain.Session{session}}
	a := &mobileApp{mobileShared: newMobileShared(), model: m, history: make(map[string]*mobileTranscriptList)}
	sync := func() { m.Details["s"] = d; m.Sequence++; a.Sync() }
	sync()
	tt := ui.NewTester(func() {
		a.renderTranscript(nil, session, m.Details["s"], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
	}, 394, 700)
	defer tt.Close()
	tt.Frame()
	tt.Advance(time.Second)
	rt := a.transcriptRuntimeFor("s")
	d.Items = append(slices.Clone(d.Items), domain.Item{ID: "input:remote", TurnID: "t", Order: 3, Kind: "user", Text: "远端追加", Status: "sent", SentAt: &now, Final: true})
	sync()
	tt.Frame()
	start := rt.tail.arrivals["input:remote"]
	if start.IsZero() {
		t.Fatalf("no remote insertion reveal: steer=%+v", rt.steer)
	}
	tt.Frame()
	sync()
	tt.Frame()
	if rt.tail.arrivals["input:remote"] != start {
		t.Fatal("repeated sync interrupted reveal")
	}
	tt.Advance(time.Second)
	if !rt.tail.arrivals["input:remote"].IsZero() || !tt.HasText("远端追加") {
		t.Fatal("remote bubble did not settle")
	}
}
