package plugins

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"shioji/internal/domain"
	"shioji/internal/testutil"
	"strings"
	"testing"
	"time"
)

func put(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}
func fixture(t *testing.T) string {
	dir := t.TempDir()
	put(t, filepath.Join(dir, "plugin.json"), `{"api":1,"id":"summary","name":"摘要","version":"1","entry":"main.mjs","commands":[{"id":"run","name":"生成"}],"events":["turn.completed"],"settings":[{"id":"format","name":"格式","type":"text"}]}`)
	put(t, filepath.Join(dir, "main.mjs"), `export default {commands:{run:({settings})=>({title:"摘要",text:settings.format})},event:()=>({})}`)
	return dir
}
func install(t *testing.T, m *Manager, path string) domain.Plugin {
	t.Helper()
	t.Cleanup(m.Close)
	p, err := Inspect(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := m.Change(t.Context(), domain.PluginRequest{Action: "install", ID: p.ID, Source: path, Digest: p.Digest, Trust: true, Operation: "install", Config: domain.PluginConfig{Workspaces: []string{"a"}}})
	if err != nil {
		t.Fatal(err)
	}
	return got
}
func TestPluginDataIsolation(t *testing.T) {
	m := New(t.TempDir(), nil)
	if strings.EqualFold(m.data("Demo"), m.data("demo")) {
		t.Fatal("conflicting paths on macOS")
	}
}
func TestLifecycle(t *testing.T) {
	testutil.RequireNode(t)
	root, dir := t.TempDir(), fixture(t)
	m := New(root, nil)
	p := install(t, m, dir)
	put(t, filepath.Join(dir, "main.mjs"), "throw Error('original changed')")
	run := Invocation{Kind: "command", ID: "run", Workspace: "a"}
	if _, err := m.Run(t.Context(), p.ID, run); err == nil {
		t.Fatal("implicitly enabled")
	}
	req := domain.PluginRequest{Action: "save", ID: p.ID, Revision: p.Revision, Operation: "config", Config: domain.PluginConfig{Enabled: true, Workspaces: []string{"a"}, Settings: map[string]string{"format": "short"}}}
	p, err := m.Change(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = m.Change(t.Context(), req); err != nil {
		t.Fatal("duplicate", err)
	}
	req.Operation = "stale"
	if _, err = m.Change(t.Context(), req); err == nil {
		t.Fatal("stale overwrite")
	}
	m = New(root, nil)
	out, err := m.Run(t.Context(), p.ID, run)
	if err != nil || out.Text != "short" {
		t.Fatal(out, err)
	}
	run.Workspace = "b"
	if _, err = m.Run(t.Context(), p.ID, run); err == nil {
		t.Fatal("wrong workspace")
	}
	if _, err = m.Run(t.Context(), p.ID, Invocation{Kind: "event", ID: "turn.completed", Workspace: "a"}); err == nil {
		t.Fatal("event not granted")
	}
	req.Revision = p.Revision
	req.Action = "disable"
	req.Operation = "disable"
	if _, err = m.Change(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	run.Workspace = "a"
	if _, err = m.Run(t.Context(), p.ID, run); err == nil {
		t.Fatal("disabled")
	}
}
func TestTrust(t *testing.T) {
	dir := fixture(t)
	m := New(t.TempDir(), nil)
	marker := filepath.Join(t.TempDir(), "executed")
	put(t, filepath.Join(dir, "main.mjs"), "import fs from 'node:fs'; fs.writeFileSync('"+marker+"','bad')")
	p, err := Inspect(dir)
	if err != nil {
		t.Fatal(err)
	}
	req := domain.PluginRequest{Action: "install", Source: dir, ID: p.ID, Digest: p.Digest, Operation: "test"}
	if _, err = m.Change(context.Background(), req); err == nil {
		t.Fatal("missing trust")
	}
	req.Trust = true
	put(t, filepath.Join(dir, "extra"), "after inspection")
	if _, err = m.Change(t.Context(), req); err == nil {
		t.Fatal("changed package")
	}
	if _, err = os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("ran untrusted code")
	}
	if err = os.Symlink(marker, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if _, err = Inspect(dir); err == nil {
		t.Fatal("followed symlink")
	}
}
func TestProvider(t *testing.T) {
	testutil.RequireNode(t)
	dir := t.TempDir()
	put(t, filepath.Join(dir, "package.json"), `{"name":"sample","main":"./main.mjs","version":"1","keywords":["opencode-plugin"]}`)
	put(t, filepath.Join(dir, "main.mjs"), `export default async()=>({config(c){c.provider={demo:{npm:"@ai-sdk/openai",api:"http://invalid"}}},auth:{provider:"demo",usage:async()=>({windows:[{name:"本周期",used:25}]}),methods:[{type:"api",keyless:true,authorize:async()=>({type:"success",key:"private"})}],loader:async()=>({fetch:async(u,x)=>new Response('data: '+JSON.parse(x.body).model+'\\n\\n',{headers:{"content-type":"text/event-stream"}})})},provider:{id:"demo",models:async()=>({m:{id:"m",limit:{context:131072}}})}})`)
	m := New(t.TempDir(), nil)
	p := install(t, m, dir)
	if !p.Provider {
		t.Fatal(p)
	}
	_, err := m.Change(t.Context(), domain.PluginRequest{ID: p.ID, Revision: p.Revision, Operation: "save", Action: "save", Config: domain.PluginConfig{Enabled: true}})
	if err != nil {
		t.Fatal(err)
	}
	got, err := m.Run(t.Context(), p.ID, Invocation{Kind: "models"})
	if err != nil || len(got.Models) != 1 || got.Models[0].ID != "m" || got.Models[0].ContextWindow != 131072 {
		t.Fatal(got, err)
	}
	details, e := m.Run(t.Context(), p.ID, Invocation{Kind: "probe"})
	if e != nil || len(details.Rows) != 1 || details.Rows[0].Name != "已用 25%" {
		t.Fatal(details, e)
	}
	endpoint, key, err := m.Provider(t.Context(), p.ID)
	if err != nil {
		t.Fatal(err)
	}
	conflict := New(m.root, nil)
	conflict.RestoreProviders(t.Context())
	if conflict.ProviderError(p.ID) == nil {
		t.Fatal("port conflict did not block the profile")
	}
	if m.ProviderError(p.ID) != nil {
		t.Fatal("live provider unavailable")
	}
	for _, auth := range []bool{false, true} {
		req, _ := http.NewRequest("GET", endpoint+"/models", nil)
		if auth {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		res, e := http.DefaultClient.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		res.Body.Close()
		if auth != (res.StatusCode == 200) {
			t.Fatal(res.StatusCode)
		}
	}
	release := m.HoldProvider(p.ID)
	list, _ := m.List()
	pending, err := m.Change(t.Context(), domain.PluginRequest{ID: p.ID, Action: "remove", Revision: list[0].Revision, Operation: "remove"})
	if err != nil || pending.Pending != "remove" || m.ProviderError(p.ID) == nil {
		t.Fatal("did not close admission", err)
	}
	var out strings.Builder
	err = m.Stream(t.Context(), p.ID, []byte(`{"model":"m"}`), func(status int, typ string) {
		if status != 200 || typ != "text/event-stream" {
			t.Error(status, typ)
		}
	}, &out)
	if err != nil || !strings.Contains(out.String(), "data: m") {
		t.Fatal(out.String(), err)
	}
	release()
	if err = m.Stream(t.Context(), p.ID, nil, func(int, string) {}, &out); err == nil {
		t.Fatal("removed provider still serving")
	}
}
func TestUpdateAndDrain(t *testing.T) {
	testutil.RequireNode(t)
	m := New(t.TempDir(), nil)
	dir := fixture(t)
	p := install(t, m, dir)
	p, err := m.Change(t.Context(), domain.PluginRequest{Action: "save", Operation: "on", Revision: p.Revision, ID: p.ID, Config: domain.PluginConfig{Enabled: true, Workspaces: []string{"a"}}})
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(dir, "main.mjs"), "export default {}")
	bad, _ := Inspect(dir)
	if _, err = m.Change(t.Context(), domain.PluginRequest{Action: "update", Operation: "up", Revision: p.Revision, ID: p.ID, Trust: true, Source: dir, Digest: bad.Digest}); err == nil {
		t.Fatal("broken update")
	}
	in := Invocation{Kind: "command", ID: "run", Workspace: "a"}
	_, done, err := m.begin(p.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	pending, err := m.Change(t.Context(), domain.PluginRequest{Action: "remove", Operation: "rm", Revision: p.Revision, ID: p.ID})
	if err != nil || pending.Pending != "remove" {
		t.Fatal(pending, err)
	}
	if _, _, err = m.begin(p.ID, in); err == nil {
		t.Fatal("new invocation")
	}
	done(false)
	if list, err := m.List(); err != nil || len(list) > 0 {
		t.Fatal(list, err)
	}
}
func TestPluginExample(t *testing.T) {
	testutil.RequireNode(t)
	dir, err := filepath.Abs("../../examples/plugins/change-summary")
	if err != nil {
		t.Fatal(err)
	}
	m := New(t.TempDir(), nil)
	p := install(t, m, dir)
	p, err = m.Change(t.Context(), domain.PluginRequest{Action: "save", ID: p.ID, Revision: p.Revision, Operation: "configure", Config: domain.PluginConfig{Enabled: true, Workspaces: []string{"a"}, Profiles: []string{"test"}, Events: []string{"turn.completed"}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"tool", "command"} {
		in := Invocation{Workspace: "a", ID: "summary", Kind: kind, Directory: dir}
		if kind == "tool" {
			if _, err = m.Run(t.Context(), p.ID, in); err == nil {
				t.Fatal("missing Profile grant")
			}
			in.Profile = "test"
		}
		out, e := m.Run(t.Context(), p.ID, in)
		if e != nil || out.Text == "" {
			t.Fatal(out, e)
		}
	}
	if _, err = m.Run(t.Context(), p.ID, Invocation{Workspace: "a", Kind: "event", ID: "turn.completed", EventID: "event"}); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(m.data(p.ID), "last-event.json")); err != nil || !strings.Contains(string(b), "event") {
		t.Fatal(string(b), err)
	}
}

func TestPluginInstallReceipt(t *testing.T) {
	testutil.RequireNode(t)
	dir := fixture(t)
	m := New(t.TempDir(), nil)
	marker := filepath.Join(t.TempDir(), "count")
	put(t, filepath.Join(dir, "main.mjs"), "import fs from 'node:fs'; fs.appendFileSync('"+marker+"','x');await new Promise(r=>setTimeout(r,250));export default {commands:{run(){return {}}},event(){}}")
	p, e := Inspect(dir)
	if e != nil {
		t.Fatal(e)
	}
	q := domain.PluginRequest{Action: "install", ID: p.ID, Source: dir, Digest: p.Digest, Operation: "sample", Trust: true}
	done := make(chan error, 1)
	go func() { _, err := m.Change(t.Context(), q); done <- err }()
	for i := 0; i < 200 && m.Receipt(q.Operation) == "unknown"; i++ {
		time.Sleep(time.Millisecond)
	}
	if m.Receipt(q.Operation) != "pending" {
		t.Fatal("missing reservation")
	}
	if _, err := m.Change(t.Context(), q); err == nil {
		t.Fatal("accepted duplicate pending installation")
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if b, e := os.ReadFile(marker); e != nil || string(b) != "x" {
		t.Fatal("duplicate entry")
	}
	if New(m.root, nil).Receipt(q.Operation) != "committed" {
		t.Fatal("lost receipt")
	}
}
