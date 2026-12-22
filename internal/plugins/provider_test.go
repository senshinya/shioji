package plugins

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"shioji/internal/domain"
	"shioji/internal/harness/modelapi"
	"shioji/internal/testutil"
)

func TestProviderVariantsAcrossDiscoveryAndLoopback(t *testing.T) {
	testutil.RequireNode(t)
	dir := t.TempDir()
	put(t, dir+"/package.json", `{"name":"catalog","main":"./main.mjs","version":"1","keywords":["opencode-plugin"]}`)
	put(t, dir+"/main.mjs", `export default async () => ({
		config(c) { c.provider = {demo:{npm:"@ai-sdk/openai"}} },
		auth: {
			provider:"demo", loader:async()=>({}),
			methods:[{type:"api",keyless:true,authorize:async()=>({type:"success",key:"private"})}]
		},
		provider: {id:"demo", models:async()=>({
			custom:{capabilities:{reasoning:true,input:{image:true},toolcall:false},variants:{low:{},high:{},max:{},none:{}},defaultEffort:"high",limit:{context:1048576,input:200000,output:16384},serviceTiers:[{id:"priority"}]},
			legacy:{id:"legacy",capabilities:{reasoning:true},efforts:["ultra"]},
			off:{capabilities:{reasoning:false},variants:{},defaultEffort:"low"},
			limited:{reasoning:true,variants:{medium:{},low:{disabled:true},"bad value":{},high:{}},defaultEffort:"ultra"},
			old:{status:"deprecated"},tts:{capabilities:{output:{text:false}}}
		})}
	})`)
	m := New(t.TempDir(), nil)
	p := install(t, m, dir)
	_, err := m.Change(t.Context(), domain.PluginRequest{ID: p.ID, Revision: p.Revision, Operation: "save", Action: "save", Config: domain.PluginConfig{Enabled: true}})
	if err != nil {
		t.Fatal(err)
	}
	yes, no := true, false
	want := []domain.Model{
		{ID: "custom", Name: "custom", Efforts: []string{"low", "high", "max", "none"}, DefaultEffort: "high", ContextWindow: 200000, Fast: true, ModelFeatures: domain.ModelFeatures{MaxInputTokens: 200000, MaxOutputTokens: 16384, ImageInput: &yes, ToolCalls: &no}},
		{ID: "legacy", Name: "legacy"},
		{ID: "off", Name: "off", Efforts: []string{}},
		{ID: "limited", Name: "limited", Efforts: []string{"medium", "high"}},
	}
	for _, kind := range []string{"models", "probe"} {
		panel, err := m.Run(t.Context(), p.ID, Invocation{Kind: kind})
		if err != nil || !reflect.DeepEqual(panel.Models, want) {
			t.Fatalf("%s: %#v, %v", kind, panel.Models, err)
		}
	}
	endpoint, key, err := m.Provider(t.Context(), p.ID)
	if err != nil {
		t.Fatal(err)
	}
	models, err := modelapi.Models(t.Context(), domain.AgentResponses, domain.APIConfiguration{Endpoint: endpoint, Credential: key})
	if err != nil || !reflect.DeepEqual(models, want) {
		t.Fatalf("loopback: %#v, %v", models, err)
	}
}

func TestSharedProviderLoginAndIndependentStreams(t *testing.T) {
	m, p := errorProvider(t, `
 let signins=0, loads=0, lists=0
 auth.methods[0].authorize=async()=>{signins++; await new Promise(r=>setTimeout(r,50));return {type:"success",key:"credential"}}
 provider.models=async()=>{lists++;return {one:{id:"one"}}}
 auth.loader=()=>{loads++;return {fetch:async(url,init)=>{
   if(JSON.parse(init.body).stream) return new Response(new ReadableStream({
     start(c){c.enqueue(new TextEncoder().encode("data: opened\\n\\n"));init.signal.addEventListener("abort",()=>c.error(Error("cancelled")))}
   }),{headers:{"content-type":"text/event-stream"}})
   return new Response([signins,loads,lists].join("/"))
 }}}
 `)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	started := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- m.Stream(ctx, p.ID, []byte(`{"model":"one","stream":true}`), func(int, string) { close(started) }, io.Discard)
	}()
	check := func() {
		t.Helper()
		var got strings.Builder
		if err := m.Stream(ctx, p.ID, []byte(`{"model":"one"}`), func(int, string) {}, &got); err != nil || got.String() != "1/1/1" {
			t.Fatalf("shared calls %q: %v", got.String(), err)
		}
	}
	check()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	check()
	cancel()
	if err := <-done; err == nil {
		t.Fatal("cancelled stream completed normally")
	}
	var got strings.Builder
	if err := m.Stream(t.Context(), p.ID, []byte(`{"model":"one"}`), func(int, string) {}, &got); err != nil || got.String() != "1/1/1" {
		t.Fatal(got.String(), err)
	}
	if _, err := m.Change(t.Context(), domain.PluginRequest{Action: "disable", ID: p.ID, Revision: p.Revision, Operation: "off"}); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.hosts[p.ID] != nil {
		t.Fatal("disabled host retained credentials")
	}
}

func TestStandardFetchUsesModelRouteAndHeaderHook(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var body struct {
			Model     string
			Tier      string `json:"service_tier"`
			Reasoning struct{ Effort string }
		}
		if r.URL.Path != "/custom/responses" || r.Header.Get("Authorization") != "Bearer fetch-private" || r.Header.Get("X-Source") != "alias" || r.Header.Get("X-Loader") != "yes" ||
			json.NewDecoder(r.Body).Decode(&body) != nil || body.Model != "upstream" || body.Tier != "fast" || body.Reasoning.Effort != "high" {
			t.Error("wrong route, request headers or request body")
		}
		io.WriteString(w, `{"ok":true}`)
	}))
	defer upstream.Close()
	m, p := errorProvider(t, `
 provider.models=()=>({alias:{serviceTiers:["fast"],api:{id:"upstream",url:"`+upstream.URL+`/custom"}}})
 auth.loader=()=>({apiKey:"fetch-private",headers:{"x-loader":"yes","x-source":"loader"}})
 return {auth,provider,config(c){c.provider={demo:{npm:"@ai-sdk/openai"}}},
  "chat.headers":({model},out)=>{out.headers["x-source"]=model.id}}
 `)
	var out strings.Builder
	err := m.Stream(t.Context(), p.ID, []byte(`{"model":"alias","service_tier":"priority","reasoning":{"effort":"high"}}`), func(int, string) {}, &out)
	if err != nil || calls.Load() != 1 || out.String() != `{"ok":true}` {
		t.Fatal(err, out.String(), calls.Load())
	}
}

func TestProviderReauthDoesNotReplayInput(t *testing.T) {
	m, p := errorProvider(t, `
 let signins=0,requests=0
 auth.methods[0].authorize=()=>({type:"success",key:String(++signins)})
 auth.loader=async(getAuth)=>{
  const {key}=await getAuth()
  return {fetch:()=>new Response(key+"/"+(++requests),{status:key==="1"?401:200})}
 }
 `)
	var out strings.Builder
	call := func() error {
		return m.Stream(t.Context(), p.ID, []byte(`{"model":"one"}`), func(int, string) {}, &out)
	}
	if call() == nil || out.Len() != 0 {
		t.Fatal("replayed expired request")
	}
	if err := call(); err != nil || out.String() != "2/2" {
		t.Fatal(err, out.String())
	}
}

func TestProviderRejectsUnsupportedRequestsBeforeFetch(t *testing.T) {
	m, p := errorProvider(t, `
 provider.models=()=>({one:{capabilities:{input:{image:false},toolcall:false},limit:{output:64}}})
 auth.loader=()=>({fetch:()=>new Response("unexpected upstream call")})
 `)
	for request, reason := range map[string]string{
		`{"model":"one","tools":[{}]}`:                                   "工具",
		`{"model":"one","input":[{"content":[{"type":"input_image"}]}]}`: "图片",
		`{"model":"one","max_output_tokens":65}`:                         "输出上限",
		`{"model":"one","service_tier":"priority"}`:                      "Fast",
		`{"model":"missing"}`:                                            "未列出",
	} {
		err := m.Stream(t.Context(), p.ID, []byte(request), func(int, string) { t.Error("started upstream response") }, io.Discard)
		if err == nil || !strings.Contains(err.Error(), reason) {
			t.Errorf("request %s: %v", request, err)
		}
	}
}
