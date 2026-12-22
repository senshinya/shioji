package claudecode

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"shioji/internal/domain"
	"shioji/internal/harness"
	"shioji/internal/managedexec"
)

func TestMain(m *testing.M) {
	if handled, err := managedexec.ChildMain(os.Args[1:]); handled {
		if err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestAPITitleReusesCatalogAndRetriesOnlyRejectedModel(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("requires Node")
	}
	var lists atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != "GET" || req.URL.Path != "/v1/models" || req.Header.Get("x-api-key") != "fixture" {
			t.Errorf("unexpected request %s", req.URL.Path)
		}
		lists.Add(1)
		fmt.Fprint(w, `{"data":[{"id":"claude-haiku"},{"id":"claude-opus","supported_reasoning_levels":["high","low"]}]}`)
	}))
	defer server.Close()
	dir := t.TempDir()
	sdk := filepath.Join(dir, "sdk.mjs")
	log := filepath.Join(dir, "models")
	fixture := fmt.Sprintf(`
import {appendFileSync} from 'node:fs';
export function query({prompt,options}){
  return {
    async initializationResult(){return {}},
    async *[Symbol.asyncIterator](){
      for await (const message of prompt) {
        appendFileSync(%q, options.model + ":" + (options.settings.effortLevel || "") + "\n");
        if (options.model === "claude-haiku") {
          yield {type:"assistant",error:"model_not_found",message:{id:"bad",content:[]}};
          yield {type:"result",uuid:message.uuid,subtype:"error_during_execution",is_error:true,api_error_status:404};
        } else {
          yield {type:"assistant",message:{id:"ok",content:[{type:"text",text:"命名成功"}]}};
          yield {type:"result",uuid:message.uuid,subtype:"success"};
        }
      }
    },
    close(){}
  };
}`, log)
	if err = os.WriteFile(sdk, []byte(fixture), 0600); err != nil {
		t.Fatal(err)
	}
	r := runtime{binary: "/fixture/claude", node: node, sdk: sdk, config: configuration{Endpoint: server.URL, Key: "fixture", Model: "claude-opus"}, ready: domain.Readiness{Models: []domain.Model{{ID: "claude-opus"}}}}
	manager, err := managedexec.New(t.TempDir(), os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	for i := range 2 {
		scope, err := manager.Begin(fmt.Sprintf("title-%d", i))
		if err != nil {
			t.Fatal(err)
		}
		defer scope.Stop(context.Background())
		if err = scope.Bind("worker", os.Getpid()); err != nil {
			t.Fatal(err)
		}
		title, err := r.GenerateTitle(ctx, harness.TitleInput{Scope: scope, Prompt: "测试"})
		if err != nil || title != "命名成功" {
			t.Fatalf("title %q, err %v", title, err)
		}
	}
	raw, err := os.ReadFile(log)
	if err != nil || strings.TrimSpace(string(raw)) != "claude-haiku:\nclaude-opus:low\nclaude-opus:low" || lists.Load() != 1 {
		t.Fatalf("models %q, lists %d, error %v", raw, lists.Load(), err)
	}
	if r.config.Model != "claude-opus" || r.Validate(domain.RunConfig{Model: "claude-haiku"}) == nil {
		t.Fatal("title changed the chat model scope")
	}
}
