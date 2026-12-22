package localmcp

import (
	"context"
	"encoding/json"
	"errors"
	"shioji/internal/harness"
)

const PluginServiceName = "shioji_plugins"

// Plugin tools share the loopback transport, never the read-only history allowlist.
func StartPluginServer(tools []harness.PluginTool) (*HistoryServer, error) {
	var specs []ToolSpec
	for _, tool := range tools {
		specs = append(specs, ToolSpec{Name: tool.Name, Description: tool.Description, InputSchema: map[string]any{"type": "object", "properties": map[string]any{"input": map[string]string{"type": "string"}}, "additionalProperties": false}})
	}
	return startServer(PluginServiceName, specs, func(ctx context.Context, name string, args json.RawMessage) (string, bool, error) {
		for _, tool := range tools {
			if name != tool.Name {
				continue
			}
			var a map[string]string
			if len(args) > 0 && json.Unmarshal(args, &a) != nil || len(a["input"]) > 16384 {
				return "", true, errors.New("插件工具参数无效")
			}
			for k := range a {
				if k != "input" {
					return "", true, errors.New("插件工具参数无效")
				}
			}
			text, err := tool.Call(ctx, a["input"])
			return text, true, err
		}
		return "", false, nil
	})
}
