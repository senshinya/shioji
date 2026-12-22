package domain

type PluginAction struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type PluginField struct {
	PluginAction
	Type string `json:"type"`
}
type PluginManifest struct {
	API      int            `json:"api"`
	ID       string         `json:"id"`
	Name     string         `json:"name"`
	Version  string         `json:"version"`
	Entry    string         `json:"entry"`
	Commands []PluginAction `json:"commands,omitempty"`
	Tools    []PluginAction `json:"tools,omitempty"`
	Events   []string       `json:"events,omitempty"`
	Settings []PluginField  `json:"settings,omitempty"`
}
type PluginConfig struct {
	Directories                  map[string]string `json:",omitempty"`
	Enabled                      bool
	Workspaces, Profiles, Events []string
	Settings                     map[string]string
}
type PluginRun struct {
	At       int64
	Millis   int64
	Kind, ID string
	Failed   bool
}
type Plugin struct {
	PluginManifest
	Provider       bool
	HasUsage       bool `json:",omitempty"`
	Pending        string
	Source, Digest string
	Config         PluginConfig
	Revision       int64
	History        []PluginRun
	Active         int
}
type PluginRequest struct {
	Action, ID, Source, Digest, Operation string
	Revision                              int64
	Trust, Clean                          bool
	Config                                PluginConfig
	CommandID, SessionID, WorkspaceID     string
}
type PluginPanel struct {
	HasUsage    bool           `json:",omitempty"`
	Quota       *QuotaSnapshot `json:",omitempty"`
	Title, Text string
	Rows        []PluginAction
	Models      []Model
}
type PluginResult struct {
	Receipt string
	Plugins []Plugin
	Preview *Plugin
	Panel   *PluginPanel
}

func (p Plugin) Allows(workspace string) bool {
	if p.Config.Enabled {
		for _, id := range p.Config.Workspaces {
			if workspace == id {
				return true
			}
		}
	}
	return false
}
