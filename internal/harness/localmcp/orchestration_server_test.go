package localmcp

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"shioji/internal/domain"
)

type fakeOrchController struct {
	lastCaller  string
	lastInspect domain.OrchestrationInspectQuery
	lastInput   domain.OrchestrationDelegateInput
}

func (f *fakeOrchController) ListDevices(_ context.Context, caller string) ([]domain.OrchestrationDeviceSummary, error) {
	f.lastCaller = caller
	return []domain.OrchestrationDeviceSummary{{DeviceID: "dev-1", Name: "Mac Studio", Local: true, Reachable: true}}, nil
}
func (f *fakeOrchController) ListRuntimes(_ context.Context, caller, _ string) ([]domain.OrchestrationRuntimeSummary, error) {
	f.lastCaller = caller
	return []domain.OrchestrationRuntimeSummary{{DeviceID: "dev-1", HarnessID: "codex", Name: "Codex", Ready: true, UsageNotes: "Go backend"}}, nil
}
func (f *fakeOrchController) Delegate(_ context.Context, caller string, in domain.OrchestrationDelegateInput) (domain.OrchestrationDelegateResult, error) {
	f.lastCaller = caller
	f.lastInput = in
	return domain.OrchestrationDelegateResult{Child: domain.DelegatedChild{SessionID: "ses-child", ParentSessionID: caller, Title: in.Title}}, nil
}
func (f *fakeOrchController) Send(_ context.Context, caller string, in domain.OrchestrationSendInput) (domain.OrchestrationSendResult, error) {
	f.lastCaller = caller
	return domain.OrchestrationSendResult{OK: true, ChildSessionID: in.ChildSessionID, OperationID: "followup", Delivery: "queued", ReadStatus: "notSent"}, nil
}
func (f *fakeOrchController) Inspect(_ context.Context, caller string, q domain.OrchestrationInspectQuery) (domain.OrchestrationInspectResult, error) {
	f.lastCaller = caller
	f.lastInspect = q
	return domain.OrchestrationInspectResult{}, nil
}
func (f *fakeOrchController) Stop(_ context.Context, caller string, _ domain.OrchestrationStopInput) (domain.OrchestrationStopResult, error) {
	f.lastCaller = caller
	return domain.OrchestrationStopResult{Stopped: []string{"ses-child"}}, nil
}
func (f *fakeOrchController) Report(_ context.Context, caller string, _ domain.OrchestrationReportInput) error {
	f.lastCaller = caller
	return nil
}

func TestOrchestrationServerBindsCallerIdentityAndAuth(t *testing.T) {
	ctrl := &fakeOrchController{}
	srv, err := StartOrchestrationServer("ses-parent-real", ctrl)
	if err != nil {
		t.Fatalf("start server: %v", err)
	}
	defer srv.Close()

	// Unauthenticated request rejected
	resp, err := http.Post(srv.URL, "application/json", bytes.NewBufferString(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	if err != nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got resp=%v err=%v", resp, err)
	}
	resp.Body.Close()

	// Spoofed parentSessionId in args is overwritten by server-side callerSessionID
	reqBody := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"orch_delegate","arguments":{"parentSessionId":"spoofed","title":"Auth","prompt":"do work"}}}`
	req, _ := http.NewRequest(http.MethodPost, srv.URL, bytes.NewBufferString(reqBody))
	req.Header.Set("Authorization", srv.AuthHeader())
	req.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("call failed: resp=%v err=%v", resp, err)
	}
	defer resp.Body.Close()

	var rpcResp struct {
		Result struct {
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rpcResp); err != nil || rpcResp.Result.IsError {
		t.Fatalf("unexpected rpc response: %+v err=%v", rpcResp, err)
	}
	if ctrl.lastCaller != "ses-parent-real" || ctrl.lastInput.ParentSessionID != "ses-parent-real" {
		t.Fatalf("caller identity was not enforced server-side: caller=%q inputParent=%q", ctrl.lastCaller, ctrl.lastInput.ParentSessionID)
	}
	if !IsOrchestrationTool("mcp__shioji_orch__orch_delegate") || IsOrchestrationTool("orch_detach") {
		t.Fatal("IsOrchestrationTool classification mismatch")
	}
}

func TestOrchestrationSendAndActivity(t *testing.T) {
	ctrl := &fakeOrchController{}
	raw, handled, err := DispatchOrchestrationTool(t.Context(), ctrl, "parent", ToolOrchSend, json.RawMessage(`{"childSessionId":"child","text":"continue"}`))
	var receipt domain.OrchestrationSendResult
	if err != nil || !handled || json.Unmarshal([]byte(raw), &receipt) != nil || !receipt.OK || receipt.Delivery != "queued" || receipt.ChildSessionID != "child" || receipt.OperationID != "followup" {
		t.Fatal(raw, err)
	}
	_, _, err = DispatchOrchestrationTool(t.Context(), ctrl, "parent", ToolOrchInspect, json.RawMessage(`{"childSessionId":"child","activity":true}`))
	if err != nil || !ctrl.lastInspect.Activity || ctrl.lastInspect.ParentSessionID != "parent" {
		t.Fatal(ctrl, err)
	}
}

func TestOrchestrationInspectCursor(t *testing.T) {
	ctrl := &fakeOrchController{}
	args := json.RawMessage(`{"childSessionId":"child","deviceId":"device","resultRef":"result","cursor":"page2","maxBytes":8192}`)
	_, handled, err := DispatchOrchestrationTool(t.Context(), ctrl, "parent", ToolOrchInspect, args)
	want := domain.OrchestrationInspectQuery{ParentSessionID: "parent", ChildSessionID: "child", DeviceID: "device", ResultRef: "result", Cursor: "page2", MaxBytes: 8192}
	if err != nil || !handled || ctrl.lastInspect != want {
		t.Fatal(ctrl.lastInspect, err)
	}
	for _, spec := range OrchestrationToolSpecs() {
		if spec.Name == ToolOrchInspect && spec.InputSchema["properties"].(map[string]any)["cursor"] != nil {
			return
		}
	}
	t.Fatal("cursor missing from inspect schema")
}

func TestInteractiveGuide(t *testing.T) {
	ctrl := &fakeOrchController{}
	for source, want := range map[string]string{"": "shioji-ui v1", "root = Column([x])\nx = Text(\"OK\")": "valid", "root = Column([x])\nx = Execute(\"secret\")": "invalid arguments"} {
		args, _ := json.Marshal(map[string]string{"source": source})
		got, ok, err := DispatchOrchestrationTool(t.Context(), ctrl, "sid", ToolUIGuide, args)
		if !ok || err != nil || !bytes.Contains([]byte(got), []byte(want)) || bytes.Contains([]byte(got), []byte("secret")) {
			t.Fatal(got, err)
		}
	}
}
