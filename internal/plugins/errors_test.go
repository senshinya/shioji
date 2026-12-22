package plugins

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"shioji/internal/domain"
	"shioji/internal/harness/modelapi"
	"shioji/internal/testutil"
)

func errorProvider(t *testing.T, override string) (*Manager, domain.Plugin) {
	t.Helper()
	testutil.RequireNode(t)
	dir := t.TempDir()
	put(t, filepath.Join(dir, "package.json"), `{"name":"demo","main":"main.mjs","version":"1","keywords":["opencode-plugin"]}`)
	put(t, filepath.Join(dir, "main.mjs"), `
export default async () => {
  const auth = {
    provider:"demo",
    methods:[{type:"api",keyless:true,authorize:async()=>({type:"success",key:"auth-private"})}],
    loader:async()=>({apiKey:"fetch-private"})
  }
  const provider = {id:"demo",models:async()=>({one:{id:"one"}})}
  `+override+`
  return {auth,provider,config(c){c.provider={demo:{npm:"@ai-sdk/openai",api:"http://invalid"}}}}
}`)
	m := New(t.TempDir(), append(os.Environ(), "DEMO_TOKEN=env-private"))
	p := install(t, m, dir)
	p, err := m.Change(t.Context(), domain.PluginRequest{Action: "save", ID: p.ID, Revision: p.Revision, Operation: "enable", Config: domain.PluginConfig{Enabled: true}})
	if err != nil {
		t.Fatal(err)
	}
	return m, p
}

func TestPluginErrors(t *testing.T) {
	for _, tc := range []struct{ name, code, want string }{
		{"login", `auth.methods[0].authorize=()=>({type:"failed",error:"No session. Run demo auth login --host https://login.example.test"})`, "demo auth login --host https://login.example.test"},
		{"hint", `auth.methods[0].authorize=()=>({type:"failed",error:{message:"席位无效",hint:"请联系管理员"}})`, "请联系管理员"},
		{"models", `provider.models=()=>{console.error("stderr-private"); throw Error("模型目录不可用 auth-private fetch-private env-private\n    at /private/module.mjs:1") }`, "模型目录不可用"},
		{"loader", `auth.loader=()=>({error:"登录已失效",hint:"请重新授权"})`, "请重新授权"},
		{"malformed", `provider.models=()=>JSON.parse("private")`, failed.Error()},
		{"empty", `auth.methods[0].authorize=()=>({type:"failed"})`, failed.Error()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, p := errorProvider(t, tc.code)
			_, err := m.Run(t.Context(), p.ID, Invocation{Kind: "models"})
			if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "private") {
				t.Fatalf("unexpected error: %v", err)
			}
			b, readErr := os.ReadFile(filepath.Join(m.root, "catalog.json"))
			if readErr != nil {
				t.Fatal(readErr)
			}
			if strings.Contains(string(b), tc.want) {
				t.Fatal("persisted plugin error text")
			}
		})
	}
}

func TestUsageWarningKeepsModels(t *testing.T) {
	for _, code := range []string{`auth.usage=()=>({error:"余额暂不可用 token=private"})`, `auth.usage=()=>{throw Error("余额暂不可用 Bearer private")}`} {
		m, p := errorProvider(t, code)
		got, err := m.Run(t.Context(), p.ID, Invocation{Kind: "probe"})
		if err != nil || len(got.Models) != 1 || len(got.Rows) != 1 || !strings.Contains(got.Rows[0].Name, "余额暂不可用") || strings.Contains(got.Rows[0].Name, "private") {
			t.Fatal(got, err)
		}
	}
}

func TestProviderHTTPError(t *testing.T) {
	m, p := errorProvider(t, `auth.loader=()=>({fetch:()=>new Response(JSON.stringify({error:{message:"配额不足",hint:"稍后重试",stack:"private"},extra:"private"}),{status:429,headers:{"content-type":"application/json"}})})`)
	url, key, err := m.Provider(t.Context(), p.ID)
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest("POST", url+"/responses", strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != 429 || !json.Valid(b) || strings.Contains(string(b), "private") || !strings.Contains(string(b), "配额不足") {
		t.Fatal(resp.StatusCode, string(b), err)
	}
	api := domain.APIConfiguration{Endpoint: url, Credential: key, Model: "one", PluginID: p.ID}
	err = modelapi.Verify(t.Context(), domain.AgentResponses, api)
	if err == nil || !strings.Contains(err.Error(), "稍后重试") {
		t.Fatal(err)
	}
	api.PluginID = ""
	err = modelapi.Verify(t.Context(), domain.AgentResponses, api)
	if err == nil || strings.Contains(err.Error(), "配额不足") {
		t.Fatal("untrusted direct endpoint", err)
	}
}

func TestCommandError(t *testing.T) {
	testutil.RequireNode(t)
	dir := fixture(t)
	put(t, filepath.Join(dir, "main.mjs"), `export default {commands:{run(){return {error:{message:"工作目录已变更",hint:"请重新选择目录"},text:"private"}}},event(){}}`)
	m := New(t.TempDir(), nil)
	p := install(t, m, dir)
	_, err := m.Change(t.Context(), domain.PluginRequest{Action: "save", ID: p.ID, Revision: p.Revision, Operation: "enable", Config: domain.PluginConfig{Enabled: true, Workspaces: []string{"a"}}})
	if err != nil {
		t.Fatal(err)
	}
	out, err := m.Run(t.Context(), p.ID, Invocation{Kind: "command", ID: "run", Workspace: "a"})
	if err == nil || !strings.Contains(err.Error(), "请重新选择目录") || out.Text != "" {
		t.Fatal(out, err)
	}
}

func TestDiagnosticRedaction(t *testing.T) {
	m := &Manager{env: []string{"ACCESS_TOKEN=env-private"}}
	for _, msg := range []string{
		"失效 https://me:private@example.test/login?session=private#private",
		"失效 Authorization: Bearer private",
		"失效 Demo_API_KEY=private",
		"失效 X-JWT-Token: private",
		"失效 eyJprivate.eyJprivate.private",
		"失效 sk-abcdefghprivate",
		"失效 --token 'quoted private'",
		"失效 env-private",
		"失效\n at run (/private/plugin.mjs:1:1)",
	} {
		if got := m.displayText(msg); !strings.HasPrefix(got, "失效") || strings.Contains(got, "private") {
			t.Errorf("redaction: %q", got)
		}
	}
	if got := m.displayText(strings.Repeat("错", 700)); len([]rune(got)) != 512 {
		t.Fatal("unbounded message")
	}
	for _, msg := range []string{"", "  ", "Bearer private", "at private:3", "<html>private", "{\"secret\":\"private\"}", "-----BEGIN PRIVATE KEY-----"} {
		if got := m.diagnosticText(diagnostic{Message: msg}, "fallback"); got != "fallback" {
			t.Errorf("unsafe fallback: %q", got)
		}
	}
}

func TestProviderRejectsRawErrorPayloads(t *testing.T) {
	m, p := errorProvider(t, `auth.loader=()=>({fetch:async(_,request)=>new Response(request.body,{status:403,headers:{"content-type":"application/json"}})})`)
	for _, body := range []string{`"private"`, `{"debug":"private"}`, `{"error":{"message":"private"},"extra":"` + strings.Repeat("a", 16384) + `"}`} {
		var out strings.Builder
		err := m.Stream(t.Context(), p.ID, []byte(body), func(int, string) { t.Fatal("started success stream") }, &out)
		if err == nil || err.Error() != failed.Error() || out.Len() != 0 {
			t.Fatal(err, out.String())
		}
	}
}
