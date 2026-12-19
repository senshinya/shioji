package ui

import (
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func TestModelRefreshOpenMenuFollowsReadiness(t *testing.T) {
	m := layoutModel()
	m.SessionID = ""
	m.Readiness.HarnessID = "profile"
	m.Readiness.Models = []domain.Model{{ID: "a", Name: "Alpha", Default: true}}
	controller := app.NewController("")
	v := New(m, controller, "")
	ui := n.NewTester(v.View, 1240, 820)
	defer ui.Close()
	v.Sync()
	ui.Advance(time.Second)
	for _, label := range []string{"运行配置", "模型"} {
		if err := ui.Click(label); err != nil {
			t.Fatal(err)
		}
		ui.Advance(time.Second)
	}
	if !ui.HasText("Alpha") {
		t.Fatal(ui.Texts())
	}
	if err := ui.Focus("Alpha"); err != nil {
		t.Fatal(err)
	}
	m.Readiness.Models = []domain.Model{{ID: "a", Name: "Renamed", Default: true}}
	v.Sync()
	ui.Advance(time.Second)
	if !ui.Focused("Renamed") {
		t.Error("same model lost focus after rename", ui.Texts())
	}
	m.Readiness.Models = []domain.Model{{ID: "b", Name: "Beta", Default: true}}
	v.Sync()
	ui.Advance(time.Second)
	if !ui.HasText("Beta") || ui.HasText("Alpha") || v.runMenu != runMenuModels || m.Config().Model != "a" {
		t.Error("refresh lost open model choices", ui.Texts())
	}
	checkRefreshJob(t, controller, "profile")
}

func checkRefreshJob(t *testing.T, c *app.Controller, id string) {
	t.Helper()
	for len(c.Jobs) > 0 {
		j := <-c.Jobs
		if q, ok := j.Input.(protocol.ReadinessQuery); ok && j.Method == "readiness" && q.RefreshModels == id {
			return
		}
	}
	t.Error("no model freshness request for", id)
}

func TestModelRefreshDevicePage(t *testing.T) {
	m := deviceUIModel()
	state := m.DeviceStates["local"]
	state.WorkerMinor = protocol.Minor
	info := domain.HarnessInfo{ID: "demo", Name: "Demo", State: domain.RuntimeReady, Configured: true, Models: []domain.Model{{ID: "a", Name: "Alpha"}}, ModelRefresh: &domain.ModelRefreshFailure{Message: "读取超时", LastSuccess: time.Date(2026, 12, 19, 9, 20, 0, 0, time.Local).Unix()}}
	state.Readiness.Harnesses = []domain.HarnessInfo{info}
	v := New(m, app.NewController(""), "")
	e := agentEditor(state.Readiness.Harnesses)
	e.edit(info)
	e.tab = "模型"
	ui := n.NewTester(func() { v.deviceAgentPage(n.Current().Theme(), "local", "本机 Mac", state, e, info) }, 920, 680)
	defer ui.Close()
	ui.Advance(time.Second)
	if !ui.HasText("上次成功 09:20") || !ui.HasText("Alpha") {
		t.Error(ui.Texts())
	}
	checkRefreshJob(t, v.Controller, info.ID)
	if err := ui.Click("刷新"); err != nil {
		t.Fatal(err)
	}
	j := welcomeJob(t, v.Controller, "runtime.check")
	if !j.Input.(protocol.RuntimeConfiguration).RefreshModels || j.ConnectionID != "local" {
		t.Fatal("manual model check not scoped")
	}
	j.Apply(m, []byte(`{"harnesses":[{"id":"demo","state":"ready","modelRefresh":{"message":"模型查询超时"}}]}`), nil)
	ui.Advance(time.Second)
	if !ui.HasText("模型查询超时") {
		t.Error("manual failure hidden", ui.Texts())
	}
}
