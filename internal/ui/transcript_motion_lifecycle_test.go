package ui

import (
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
)

func TestReplyArrivalRetiresWhenStoppedDuringFirstLine(t *testing.T) {
	for _, mode := range app.ProcessModes {
		t.Run(string(mode), func(t *testing.T) {
			m := layoutModel()
			m.Preferences.ProcessMode = mode
			m.Readiness.Capabilities.Interrupt = true
			d := m.Details["s"]
			d.Session.Status = domain.ExecutionRunning
			d.Turns = []domain.Turn{{ID: "t", Status: domain.ExecutionRunning}}
			d.Items = []domain.Item{{ID: "prompt", TurnID: "t", Kind: "user", Text: "看一下", Final: true}}
			m.Details["s"], m.Snapshot.Sessions[0] = d, d.Session
			v := New(m, app.NewController(""), "")
			ui := n.NewTester(v.View, 1280, 800)
			defer ui.Close()
			v.Sync()
			ui.Advance(time.Second)
			addProcessAnswer(v, ui)
			ui.Advance(96 * time.Millisecond)
			if v.toolArrivals.motions["answer"] == nil {
				t.Fatal("expected a live first-line reveal")
			}
			if err := ui.Click("停止当前轮"); err != nil {
				t.Fatal(err)
			}
			historyJob(t, v, "turn.interrupt").Apply(m, nil, nil)
			d = m.Details["s"]
			d.Session.Status, d.Turns[0].Status = domain.ExecutionInterrupted, domain.ExecutionInterrupted
			d.Items[1].Final = true
			m.Details["s"], m.Snapshot.Sessions[0] = d, d.Session
			m.Sequence++
			v.Sync()
			ui.Frame()
			if v.toolArrivals.motions["answer"] != nil {
				t.Fatal("stopped reply still owns an arrival")
			}
			ui.Advance(time.Second)
			rev := v.transcriptRev("s").Peek()
			ui.Advance(time.Second)
			if v.hasActiveTranscriptMotion() || v.transcriptRev("s").Peek() != rev {
				t.Fatal("stopped transcript still requests frames")
			}
		})
	}
}

func TestProcessPresentationDoesNotReplayHistory(t *testing.T) {
	for _, action := range []string{"find", "mode", "fork", "edit"} {
		t.Run(action, func(t *testing.T) {
			v, ui := completedFocusFixture(2000)
			defer ui.Close()
			ui.Advance(time.Second)
			switch action {
			case "find":
				v.openConversationFind()
			case "mode":
				v.Model.Preferences.ProcessMode = app.ProcessFull
				v.Sync()
			case "fork", "edit":
				v.beginHistoryMotion(domain.HistoryChange{
					SessionID: "s", TurnID: "t", ItemID: "question", Restart: action == "edit", Text: "再检查",
				})
			}
			ui.Frame()
			if v.lists["s"].process.Mode() != app.ProcessFull {
				t.Fatal("expected full transcript")
			}
			if n := len(v.toolArrivals.motions); n != 0 {
				t.Fatalf("replayed %d historical arrivals", n)
			}
		})
	}
}

func TestHistoryBaselineStillAnimatesNextNewTool(t *testing.T) {
	v := New(layoutModel(), nil, "")
	v.Model.Preferences.CollapseLatestTools = true
	v.transcriptRows(nil)
	loaded := []domain.Item{{ID: "old", Kind: "tool", Final: true, Status: "completed"}}
	v.historyBaseline = true
	v.transcriptRows(loaded)
	if len(v.toolArrivals.motions) != 0 || v.historyBaseline {
		t.Fatal("history must seed arrivals once")
	}
	rows := v.transcriptRows(append(loaded, domain.Item{ID: "next", TurnID: "next", Kind: "tool", Status: "running"}))
	if len(v.toolArrivals.motions) == 0 || rows[len(rows)-1].opacity != 0 {
		t.Fatal("live tool lost its entry animation")
	}
}

func TestChildGroupReplacementRetiresOnlyMissingMotion(t *testing.T) {
	v, ui := sessionWorkFixture(t)
	defer ui.Close()
	d := v.Model.Details["s"]
	d.Works[0].State = "completed"
	v.Model.Details["s"] = d
	key := v.Model.WorkKey("s", "agent-a")
	child := v.Model.WorkDetails[key]
	child.Work = d.Works[0]
	child.Items = []domain.WorkItem{
		{Item: domain.Item{ID: "first", Kind: "tool", Presentation: "command", Name: "pwd", Final: true}},
		{Item: domain.Item{ID: "second", Kind: "tool", Presentation: "command", Name: "ls", Final: true}},
		{Item: domain.Item{ID: "reply", Kind: "assistant", Text: "完成", Final: true}},
	}
	v.Model.WorkDetails[key] = child
	v.Sync()
	ui.Frame()
	if err := ui.Click("查看子 Agent：检查边界条件"); err != nil {
		t.Fatal(err)
	}
	ui.Advance(time.Second)
	if err := ui.Click("2 次工具调用"); err != nil {
		t.Fatal(err)
	}
	ui.Frame()
	u := v.workPanel("agents").detail("agent-a")
	if len(u.toolMotions) != 1 {
		t.Fatal("expected an opening group")
	}
	child.Items = child.Items[1:]
	child.Sequence++
	v.Model.WorkDetails[key] = child
	v.bump(v.signals().orchestrationRev)
	v.Sync()
	ui.Frame()
	if len(u.toolMotions) != 0 {
		t.Fatal("removed heading still drives the work panel")
	}
	ui.Advance(time.Second)
	rev := v.signals().orchestrationRev.Peek()
	ui.Advance(time.Second)
	if rev != v.signals().orchestrationRev.Peek() {
		t.Fatal("work panel did not settle")
	}
}
