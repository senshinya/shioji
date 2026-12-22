package worker

import (
	"os"
	"path/filepath"
	"testing"

	"shioji/internal/domain"
	"shioji/internal/harness"
	"shioji/internal/plugins"
	"shioji/internal/protocol"
	"shioji/internal/testutil"
)

func TestWorkerPluginQuotaUsesProfileBinding(t *testing.T) {
	testutil.RequireNode(t)
	dir := t.TempDir()
	for file, body := range map[string]string{
		"package.json": `{"name":"fixture","main":"main.mjs","version":"1","keywords":["opencode-plugin"]}`,
		"main.mjs": `export default async()=>({
 config(c){c.provider={demo:{npm:"@ai-sdk/openai"}}},
 auth:{provider:"demo",loader:()=>({}),methods:[{type:"api",keyless:true,authorize:()=>({type:"success",key:"key"})}],
 usage:()=>({plan:"Pro",windows:[{name:"本周期",used:20,amount:2,limit:10,unit:"USD",span:604800,resetsAt:1893456000000},{name:"加量包",balance:0,unit:"USD"}]})},
 provider:{id:"demo",models:()=>{throw Error("usage must not refresh models")}}
 })`,
	} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	m := plugins.New(t.TempDir(), nil)
	t.Cleanup(m.Close)
	p, err := plugins.Inspect(dir)
	if err != nil {
		t.Fatal(err)
	}
	p, err = m.Change(t.Context(), domain.PluginRequest{Action: "install", ID: p.ID, Operation: "install", Trust: true, Source: dir, Digest: p.Digest})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Change(t.Context(), domain.PluginRequest{Action: "save", ID: p.ID, Revision: p.Revision, Operation: "enable", Config: domain.PluginConfig{Enabled: true}})
	if err != nil {
		t.Fatal(err)
	}
	profile := domain.AgentProfile{ID: "profile", HarnessID: domain.AgentResponses, PluginID: p.ID, Mode: domain.AgentProfileAPI, Authorized: true}
	s := &Server{ctx: t.Context(), plugins: m, adapters: map[string]harness.Adapter{"profile": quotaTestAdapter{id: "profile"}}, agentProfiles: map[string]domain.AgentProfile{"profile": profile}}
	s.initQuotaState()
	got, err := s.readQuota(protocol.QuotaQuery{HarnessID: profile.ID})
	snap := got.Snapshot
	if err != nil || snap == nil || snap.Kind != domain.QuotaKindPlugin || snap.HarnessID != profile.ID || snap.PlanType != "Pro" || len(snap.Windows) != 2 {
		t.Fatal(err, got)
	}
	w := snap.Windows[0]
	if w.AmountDetail() != "已用 2 / 10 USD · 7d" || w.UsedPercent == nil || *w.UsedPercent != 20 || w.ResetAt == nil || w.ResetAt.Unix() != 1893456000 || snap.Windows[1].AmountDetail() != "余额 0 USD" {
		t.Fatal(snap)
	}
	profile.Disabled = true
	s.agentProfiles[profile.ID] = profile
	if res, _ := s.readQuota(protocol.QuotaQuery{HarnessID: profile.ID}); !res.Unsupported || res.Snapshot != nil {
		t.Fatal("disabled profile read cached quota")
	}
}
