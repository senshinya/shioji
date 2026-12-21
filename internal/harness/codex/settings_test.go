package codex

import (
	"strings"
	"testing"

	"shioji/internal/domain"
	"shioji/internal/harness"
	"shioji/internal/harness/localmcp"
)

func TestLiveThreadSelectionFollowsOwnership(t *testing.T) {
	n := NewNormalizer()
	settings := `{"method":"thread/settings/updated","params":{"threadId":"root","threadSettings":{"model":"model-b","effort":"high","serviceTier":"fast"}}}`
	child := strings.Replace(settings, "root", "child", 1)
	if len(workFeed(t, n, settings))+len(workFeed(t, n, child)) != 0 {
		t.Fatal("unbound notification published")
	}
	n.Bind("root", "s", false)
	e := workFeed(t, n, `{"method":"turn/started","params":{"threadId":"root","turn":{"id":"t","status":"inProgress"}}}`)
	if got := e[0].Turn; got.Model != "model-b" || got.Effort != "high" || got.ServiceTier != "fast" {
		t.Fatal(got)
	}
	es := workFeed(t, n, `{"method":"item/started","params":{"threadId":"root","turnId":"t","item":{"type":"subAgentActivity","id":"spawn","agentThreadId":"child","agentPath":"/root/check","kind":"started","model":"stale"}}}`)
	var w *domain.WorkActivity
	for _, e := range es {
		if e.Work != nil {
			w = e.Work
		}
	}
	if w == nil || w.Model != "model-b" || w.Effort != "high" || w.ServiceTier != "fast" {
		t.Fatal(w)
	}
	if len(workFeed(t, n, child)) != 0 {
		t.Fatal("duplicate")
	}
	update := `{"method":"thread/settings/updated","params":{"threadId":"child","threadSettings":{"model":"model-c","effort":null,"serviceTier":null}}}`
	got := workFeed(t, n, update)
	if len(got) != 1 || got[0].Work.ID != w.ID || got[0].Work.Model != "model-c" || got[0].Work.ServiceTier != "" || got[0].Work.Effort != "" {
		t.Fatal(got)
	}
	workFeed(t, n, `{"method":"turn/started","params":{"threadId":"child","turn":{"id":"c","status":"inProgress"}}}`)
	got = workFeed(t, n, `{"method":"model/rerouted","params":{"threadId":"child","turnId":"c","fromModel":"model-c","toModel":"actual"}}`)
	if len(got) != 1 || got[0].Work.Model != "actual" {
		t.Fatal(got)
	}
	n.registerAgent("root", "t", "spawn", "child", "", "", "stale", "")
	if n.work.works[w.ID].Model != "actual" {
		t.Fatal("late spawn reset rerouted model")
	}
	got = workFeed(t, n, strings.Replace(update, "child", "root", 1))
	if len(got) != 1 || got[0].Turn.Model != "model-c" || got[0].Turn.ID != "t" {
		t.Fatal(got)
	}
}

func TestMCPStartupStaysQuietAcrossTurnStart(t *testing.T) {
	n := NewNormalizer()
	start := `{"method":"mcpServer/startupStatus/updated","params":{"threadId":"main","name":"codex_apps","status":"starting"}}`
	workFeed(t, n, start)
	n.Bind("main", "s", true)
	if es := workFeed(t, n, `{"method":"turn/started","params":{"threadId":"main","turn":{"id":"t","status":"inProgress"}}}`); len(es) != 1 || es[0].Turn == nil {
		t.Fatalf("startup entered the first turn: %+v", es)
	}
	for _, status := range []string{"ready", "starting", "cancelled", "starting", "ready"} {
		if es := workFeed(t, n, strings.Replace(start, "starting", status, 1)); len(es) != 0 {
			t.Fatalf("%s created a transcript event: %+v", status, es)
		}
	}
}

func TestLiveMCPStartupIsScopedAndRecoversInPlace(t *testing.T) {
	n := NewNormalizer()
	failed := `{"method":"mcpServer/startupStatus/updated","params":{"threadId":"main","name":"docs","status":"failed","failureReason":"reauthenticationRequired","error":"private diagnostic"}}`
	if len(workFeed(t, n, failed)) != 0 {
		t.Fatal("unbound")
	}
	n.Bind("main", "s", true)
	es := workFeed(t, n, `{"method":"turn/started","params":{"threadId":"main","turn":{"id":"t","status":"inProgress"}}}`)
	if len(es) != 2 || es[1].Item.Status != "failed" || !strings.Contains(es[1].Item.Name, "重新登录") || es[1].Item.SystemNotice.Detail != "" {
		t.Fatal(es)
	}
	if len(workFeed(t, n, failed)) != 0 {
		t.Fatal("duplicate failure")
	}
	if domain.HistorySpacer(*es[1].Item) {
		t.Fatal("login warning hidden")
	}
	if got := workFeed(t, n, strings.Replace(failed, "failed", "starting", 1)); len(got) != 0 {
		t.Fatal("retry published a startup row")
	}
	got := workFeed(t, n, strings.Replace(failed, "failed", "ready", 1))
	if len(got) != 1 || got[0].Item.ID != es[1].Item.ID || !got[0].Item.Final || !domain.HistorySpacer(*got[0].Item) {
		t.Fatalf("recovery did not clear the original warning: %+v", got)
	}
	got = workFeed(t, n, strings.Replace(failed, "reauthenticationRequired", "other", 1))
	if len(got) != 1 || got[0].Item.Name != "MCP · docs 启动失败" || domain.HistorySpacer(*got[0].Item) {
		t.Fatal("startup failure missing")
	}
	cancel := workFeed(t, n, strings.Replace(failed, "failed", "cancelled", 1))
	if len(cancel) != 1 || cancel[0].Item.ID != got[0].Item.ID || !domain.HistorySpacer(*cancel[0].Item) {
		t.Fatal("cancellation did not clear the warning")
	}
	if len(workFeed(t, n, strings.Replace(failed, "docs", localmcp.OrchestrationServiceName, 1))) != 0 {
		t.Fatal("internal service")
	}
}

func TestOnlyLongForwardedMessagesUseReferences(t *testing.T) {
	r := &adapterRuntime{Runtime: &Runtime{normalizer: NewNormalizer(), orchServer: &localmcp.OrchestrationServer{}}}
	in := harness.TurnInput{Text: strings.Repeat("long body", 200), Origin: domain.InputFollowup}
	s := domain.Session{ThreadID: "root"}
	for _, permission := range []string{"read-only", "auto-approve", "default"} {
		s.Config.Permission = permission
		if r.messageText(s, "op", in) != in.Text {
			t.Errorf("%s follow-up depends on an MCP approval", permission)
		}
	}
	s.Config.Permission = "yolo"
	ref := r.messageText(s, "op", in)
	if strings.Contains(ref, "long body") || !strings.Contains(ref, `"messageRef":"op"`) {
		t.Fatal(ref)
	}
	for _, origin := range []domain.InputOrigin{"", domain.InputAgent, domain.InputAutomation} {
		in.Origin = origin
		if got := r.messageText(s, "op", in); got != in.Text {
			t.Fatal(got)
		}
	}
	in.Origin = domain.InputFollowup
	for _, text := range []string{"short", "/skill " + in.Text, "$skill " + in.Text} {
		in.Text = text
		if got := r.messageText(s, "op", in); got != text {
			t.Fatal(got)
		}
	}
	in.Text = strings.Repeat("plain", 500)
	failed := `{"method":"mcpServer/startupStatus/updated","params":{"threadId":"root","name":"` + localmcp.OrchestrationServiceName + `","status":"failed"}}`
	workFeed(t, r.normalizer, failed)
	other := s
	other.ThreadID = "other"
	if r.messageText(s, "op", in) != in.Text || r.messageText(other, "op", in) == in.Text {
		t.Fatal("reader failure not scoped")
	}
	workFeed(t, r.normalizer, strings.Replace(failed, "failed", "ready", 1))
	if r.messageText(s, "op", in) == in.Text {
		t.Fatal("reader did not recover")
	}
	r.orchServer = nil
	if r.messageText(s, "op", in) != in.Text {
		t.Fatal("reference without reader")
	}
}
