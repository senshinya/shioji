package worker_test

import (
	"os"
	"path/filepath"
	"shioji/internal/domain"
	"shioji/internal/worker"
	"testing"
)

func TestPluginDevice(t *testing.T) {
	_, c, _ := startServer(t)
	dir := t.TempDir()
	for file, src := range map[string]string{
		"plugin.json": `{"id":"demo","name":"Demo","version":"1","api":1,"entry":"main.mjs","commands":[{"id":"run","name":"Run"}]}`,
		"main.mjs":    `export default {commands:{run:({directory})=>({text:directory})}}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var w domain.Workspace
	call(t, c, "workspace.create", worker.WorkspaceInput{Name: "test", Folders: []string{dir}}, &w)
	rpc := func(req domain.PluginRequest) domain.PluginResult {
		var out domain.PluginResult
		call(t, c, "plugins.manage", req, &out)
		return out
	}
	p := rpc(domain.PluginRequest{Action: "inspect", Source: dir}).Preview
	installed := rpc(domain.PluginRequest{Action: "install", Source: dir, ID: p.ID, Digest: p.Digest, Trust: true, Operation: "install"}).Plugins[0]
	req := domain.PluginRequest{Action: "save", ID: p.ID, Revision: installed.Revision, Operation: "scope", Config: domain.PluginConfig{Enabled: true, Workspaces: []string{"missing"}}}
	if err := c.Call(t.Context(), "plugins.manage", req, nil); err == nil {
		t.Fatal("invalid workspace")
	}
	req.Config.Workspaces = []string{w.ID}
	rpc(req)
	result := rpc(domain.PluginRequest{Action: "command", ID: p.ID, CommandID: "run", WorkspaceID: w.ID})
	if result.Panel == nil || result.Panel.Text != w.Folders[0] {
		t.Fatal(result.Panel)
	}
}
