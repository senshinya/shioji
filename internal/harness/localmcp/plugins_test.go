package localmcp

import (
	"context"
	"shioji/internal/harness"
	"testing"
)

func TestPluginTools(t *testing.T) {
	called := 0
	srv, err := StartPluginServer([]harness.PluginTool{{Name: "review", Call: func(_ context.Context, input string) (string, error) { called++; return input, nil }}})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	if IsHistoryTool(srv.specs[0].Name) {
		t.Fatal("history bypass")
	}
	if _, _, e := srv.dispatch(t.Context(), "review", []byte(`{"path":"/"}`)); e == nil {
		t.Fatal("undeclared input")
	}
	text, found, err := srv.dispatch(t.Context(), "review", []byte(`{"input":"diff"}`))
	if !found || err != nil || text != "diff" || called != 1 {
		t.Fatal(text, found, err, called)
	}
}
