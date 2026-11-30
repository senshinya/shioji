package claudecode

import "testing"

func TestSDKToolPresentation(t *testing.T) {
	cases := map[string]string{
		"Bash":                  "command",
		"Read":                  "file-read",
		"Edit":                  "file-edit",
		"Write":                 "file-edit",
		"MultiEdit":             "file-edit",
		"NotebookEdit":          "file-edit",
		"Grep":                  "search",
		"Glob":                  "search",
		"ToolSearch":            "search",
		"WebSearch":             "web",
		"WebFetch":              "web",
		"Agent":                 "agents",
		"Task":                  "agents",
		"Skill":                 "skill",
		"Monitor":               "wait",
		"EnterPlanMode":         "review",
		"ExitPlanMode":          "review",
		"TodoWrite":             "tasks",
		"TaskCreate":            "tasks",
		"TaskUpdate":            "tasks",
		"TaskList":              "tasks",
		"TaskGet":               "tasks",
		"TaskOutput":            "tasks",
		"TaskStop":              "tasks",
		"mcp__github__list_prs": "mcp",
		"CustomTool":            "result",
	}
	for name, want := range cases {
		if got := sdkToolPresentation(name); got != want {
			t.Errorf("sdkToolPresentation(%q) = %q, want %q", name, got, want)
		}
	}
}
