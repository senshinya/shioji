package app

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"

	"shioji/internal/domain"
)

const (
	DefaultMobileMaxConnections = 5
	MinMobileMaxConnections     = 1
	MaxMobileMaxConnections     = 20

	DefaultTerminalFontSize = 13
	MinTerminalFontSize     = 10
	MaxTerminalFontSize     = 24
)

// ClientPreferences are local presentation and input choices, never worker policy.
type ClientPreferences struct {
	DisablePromptSuggestions bool `json:"disablePromptSuggestions,omitempty"`

	ProcessMode             ProcessMode              `json:"processMode,omitempty"`
	Appearance              string                   `json:"appearance"`
	InterfaceFont           string                   `json:"interfaceFont"`
	InterfaceZoom           float32                  `json:"interfaceZoom"`
	ReplySize               int                      `json:"replySize"`
	CodeFont                string                   `json:"codeFont"`
	TerminalFont            string                   `json:"terminalFont,omitempty"`
	TerminalFontSize        int                      `json:"terminalFontSize,omitempty"`
	ReduceMotion            bool                     `json:"reduceMotion"`
	CollapseLatestTools     bool                     `json:"collapseLatestTools"`
	ChromiumOnDemand        bool                     `json:"chromiumOnDemand,omitempty"`
	HistoryPageRounds       int                      `json:"historyPageRounds"`
	MobileMaxConnections    int                      `json:"mobileMaxConnections,omitempty"`
	MobileReturnSends       bool                     `json:"mobileReturnSends,omitempty"`
	MobileComposerShortcuts *ComposerShortcuts       `json:"mobileComposerShortcuts,omitempty"`
	Shortcuts               ComposerShortcuts        `json:"shortcuts"`
	Notifications           *NotificationPreferences `json:"notifications,omitempty"`
	CustomEditors           *CustomEditorList        `json:"customEditors,omitempty"`
	DefaultEditor           string                   `json:"defaultEditor,omitempty"`
	MutedSessions           *MutedSessionSet         `json:"mutedSessions,omitempty"`
}

// MutedSessionSet wraps muted session IDs behind a pointer so ClientPreferences
// remains directly comparable with == while serializing as a JSON object.
type MutedSessionSet struct {
	IDs map[string]bool
}

func (s *MutedSessionSet) MarshalJSON() ([]byte, error) {
	if s == nil || len(s.IDs) == 0 {
		return []byte("null"), nil
	}
	return json.Marshal(s.IDs)
}

func (s *MutedSessionSet) UnmarshalJSON(data []byte) error {
	var ids map[string]bool
	if err := json.Unmarshal(data, &ids); err != nil {
		return err
	}
	s.IDs = ids
	return nil
}

func (p ClientPreferences) SessionMuted(sessionID string) bool {
	return sessionID != "" && p.MutedSessions != nil && p.MutedSessions.IDs[sessionID]
}

func (p *ClientPreferences) SetSessionMuted(sessionID string, muted bool) {
	if p == nil || sessionID == "" {
		return
	}
	next := map[string]bool{}
	if p.MutedSessions != nil {
		for k, v := range p.MutedSessions.IDs {
			if v {
				next[k] = true
			}
		}
	}
	if muted {
		next[sessionID] = true
	} else {
		delete(next, sessionID)
	}
	if len(next) == 0 {
		p.MutedSessions = nil
		return
	}
	p.MutedSessions = &MutedSessionSet{IDs: next}
}

// CustomEditorList wraps []CustomEditor behind a pointer so ClientPreferences
// remains directly comparable with == while serializing as a JSON array.
type CustomEditorList struct {
	Items []CustomEditor
}

func (l *CustomEditorList) MarshalJSON() ([]byte, error) {
	if l == nil {
		return []byte("null"), nil
	}
	return json.Marshal(l.Items)
}

func (l *CustomEditorList) UnmarshalJSON(data []byte) error {
	var items []CustomEditor
	if err := json.Unmarshal(data, &items); err != nil {
		return err
	}
	l.Items = items
	return nil
}

func (p ClientPreferences) EditorList() []CustomEditor {
	if p.CustomEditors == nil {
		return nil
	}
	return p.CustomEditors.Items
}

// CustomEditor defines a user-configured external editor command with explicit
// argv templates ({dir}, {file}, {line}, {col}, {host}). Arguments are expanded
// directly without shell interpolation.
type CustomEditor struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Program        string   `json:"program"`
	Args           []string `json:"args,omitempty"`
	SupportsRemote bool     `json:"supportsRemote,omitempty"`
}

type EditorVars struct {
	Dir  string
	File string
	Line int
	Col  int
	Host string
}

// ExpandEditorArgs substitutes placeholder tokens inside each argv element
// individually, never joining through a shell.
func ExpandEditorArgs(templates []string, vars EditorVars) []string {
	lineStr := ""
	if vars.Line > 0 {
		lineStr = fmt.Sprintf("%d", vars.Line)
	}
	colStr := ""
	if vars.Col > 0 {
		colStr = fmt.Sprintf("%d", vars.Col)
	}
	replacer := strings.NewReplacer(
		"{dir}", vars.Dir,
		"{file}", vars.File,
		"{line}", lineStr,
		"{col}", colStr,
		"{host}", vars.Host,
	)
	out := make([]string, 0, len(templates))
	for _, tmpl := range templates {
		expanded := replacer.Replace(tmpl)
		if expanded != "" {
			out = append(out, expanded)
		}
	}
	return out
}

type NotificationPreferences struct {
	Enabled    bool `json:"enabled"`
	Foreground bool `json:"foreground"`
	Completed  bool `json:"completed"`
	Attention  bool `json:"attention"`
	Failed     bool `json:"failed"`
	Sound      bool `json:"sound"`
}

// A newly added preference defaults on when an older file has no field, while
// a saved false remains an explicit user choice.
func (p *NotificationPreferences) UnmarshalJSON(data []byte) error {
	type fields NotificationPreferences
	value := fields{Foreground: true}
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	*p = NotificationPreferences(value)
	return nil
}

type ComposerShortcuts struct {
	Send    string `json:"send"`
	Newline string `json:"newline"`
	Steer   string `json:"steer"`
}

var ComposerBindings = []string{"Enter", "Shift+Enter", "Cmd+Enter", "Cmd+Shift+Enter", "Ctrl+Enter", "Alt+Enter"}

func DefaultShortcuts() ComposerShortcuts {
	return ComposerShortcuts{Send: "Enter", Newline: "Shift+Enter", Steer: "Cmd+Enter"}
}

func (p ClientPreferences) MobileShortcuts() ComposerShortcuts {
	if p.MobileComposerShortcuts != nil {
		return *p.MobileComposerShortcuts
	}
	if p.MobileReturnSends {
		return ComposerShortcuts{Send: "Enter", Newline: "Shift+Enter", Steer: "Cmd+Shift+Enter"}
	}
	return ComposerShortcuts{Send: "Cmd+Enter", Newline: "Enter", Steer: "Cmd+Shift+Enter"}
}

func (p ClientPreferences) MobileShortcutAction(binding string) string {
	bindings := p.MobileShortcuts()
	switch binding {
	case bindings.Send:
		return "send"
	case bindings.Newline:
		return "newline"
	case bindings.Steer:
		return "steer"
	}
	if p.MobileComposerShortcuts == nil {
		// Before assigning the first custom binding, retain the shortcuts
		// that the older Return setting made available together.
		switch binding {
		case "Cmd+Enter":
			return "send"
		case "Shift+Enter":
			return "newline"
		}
	}
	return ""
}

func (p *ClientPreferences) SetMobileShortcut(action, binding string) error {
	s := p.MobileShortcuts()
	if err := s.set(action, binding); err != nil {
		return err
	}
	if s != p.MobileShortcuts() {
		p.MobileComposerShortcuts = &s
	}
	return nil
}

// SwapMobileShortcut assigns binding to action, swapping with any conflicting action instead of rejecting.
func (p *ClientPreferences) SwapMobileShortcut(action, binding string) (string, error) {
	if !slices.Contains(ComposerBindings, binding) {
		return "", fmt.Errorf("不支持的按键组合")
	}
	s := p.MobileShortcuts()
	var current *string
	switch action {
	case "send":
		current = &s.Send
	case "newline":
		current = &s.Newline
	case "steer":
		current = &s.Steer
	default:
		return "", fmt.Errorf("未知的消息动作")
	}
	if *current == binding {
		return "", nil
	}
	previous := *current
	swappedWith := ""
	for _, entry := range []struct {
		id, label string
		slot      *string
	}{
		{"send", "发送或加入队列", &s.Send},
		{"newline", "换行", &s.Newline},
		{"steer", "立即介入当前轮", &s.Steer},
	} {
		if entry.id != action && *entry.slot == binding {
			*entry.slot = previous
			swappedWith = entry.label
			break
		}
	}
	*current = binding
	p.MobileComposerShortcuts = &s
	return swappedWith, nil
}

func (p *ClientPreferences) ResetMobileShortcuts() {
	p.MobileComposerShortcuts = nil
	p.MobileReturnSends = false
}

func (s ComposerShortcuts) valid() bool {
	return slices.Contains(ComposerBindings, s.Send) && slices.Contains(ComposerBindings, s.Newline) &&
		slices.Contains(ComposerBindings, s.Steer) && s.Send != s.Newline && s.Send != s.Steer && s.Newline != s.Steer
}

func (p ClientPreferences) Normalized() ClientPreferences {
	if !slices.Contains(ProcessModes[:], p.ProcessMode) {
		p.ProcessMode = ProcessFull
	}
	if p.InterfaceZoom < .75 || p.InterfaceZoom > 1.5 || math.IsNaN(float64(p.InterfaceZoom)) {
		p.InterfaceZoom = 1
	}
	if p.HistoryPageRounds < 1 || p.HistoryPageRounds > domain.MaxHistoryRounds {
		p.HistoryPageRounds = domain.DefaultHistoryRounds
	}
	if p.MobileMaxConnections < MinMobileMaxConnections || p.MobileMaxConnections > MaxMobileMaxConnections {
		p.MobileMaxConnections = DefaultMobileMaxConnections
	}
	if p.Notifications == nil {
		p.Notifications = &NotificationPreferences{Foreground: true, Completed: true, Attention: true, Failed: true, Sound: true}
	}
	if !slices.Contains([]string{"system", "light", "dark"}, p.Appearance) {
		p.Appearance = "system"
	}
	if p.InterfaceFont == "" {
		p.InterfaceFont = "system-ui"
	}
	if p.ReplySize < 12 || p.ReplySize > 20 {
		p.ReplySize = 14
	}
	if p.CodeFont == "" {
		p.CodeFont = "SF Mono"
	}
	p.TerminalFont = strings.TrimSpace(p.TerminalFont)
	if p.TerminalFontSize < MinTerminalFontSize || p.TerminalFontSize > MaxTerminalFontSize {
		p.TerminalFontSize = DefaultTerminalFontSize
	}
	if !p.Shortcuts.valid() {
		p.Shortcuts = DefaultShortcuts()
	}
	if p.MobileComposerShortcuts != nil && !p.MobileComposerShortcuts.valid() {
		p.MobileComposerShortcuts = nil
	}
	return p
}

// EffectiveTerminalFont returns the terminal font family, falling back to CodeFont when unset.
func (p ClientPreferences) EffectiveTerminalFont() string {
	if font := strings.TrimSpace(p.TerminalFont); font != "" {
		return font
	}
	return p.Normalized().CodeFont
}

func (p ClientPreferences) MobileConnectionLimit() int {
	if p.MobileMaxConnections < MinMobileMaxConnections || p.MobileMaxConnections > MaxMobileMaxConnections {
		return DefaultMobileMaxConnections
	}
	return p.MobileMaxConnections
}

// SetShortcut leaves all bindings intact when the new combination conflicts.
func (p *ClientPreferences) SetShortcut(action, binding string) error {
	return p.Shortcuts.set(action, binding)
}

func (s *ComposerShortcuts) set(action, binding string) error {
	if !slices.Contains(ComposerBindings, binding) {
		return fmt.Errorf("不支持的按键组合")
	}
	for _, entry := range []struct{ id, label, key string }{{"send", "发送或加入队列", s.Send}, {"newline", "换行", s.Newline}, {"steer", "立即介入当前轮", s.Steer}} {
		if entry.id != action && entry.key == binding {
			return fmt.Errorf("此按键已用于“%s”", entry.label)
		}
	}
	switch action {
	case "send":
		s.Send = binding
	case "newline":
		s.Newline = binding
	case "steer":
		s.Steer = binding
	default:
		return fmt.Errorf("未知的消息动作")
	}
	return nil
}
