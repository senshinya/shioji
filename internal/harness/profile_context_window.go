package harness

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"shioji/internal/domain"
)

const ProfileContextWindowsFile = "model-context-windows.json"

func ReadProfileContextWindows(home string) (map[string]int64, error) {
	if home == "" {
		return nil, nil
	}
	path := filepath.Join(home, ProfileContextWindowsFile)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 64<<10 {
		return nil, errors.New("无法读取此 Profile 的上下文窗口配置")
	}
	data, err := os.ReadFile(path)
	var raw map[string]int64
	if err != nil || json.Unmarshal(data, &raw) != nil {
		return nil, errors.New("无法读取此 Profile 的上下文窗口配置")
	}
	out := make(map[string]int64, len(raw))
	for id, tokens := range raw {
		if id != "" && domain.ValidContextWindow(tokens) {
			out[id] = tokens
		}
	}
	return out, nil
}

// ApplyProfileContextWindows leaves the discovery snapshot intact so removing
// an override restores automatic gateway detection or runtime default.
func ApplyProfileContextWindows(home string, ready domain.Readiness) domain.Readiness {
	overrides, err := ReadProfileContextWindows(home)
	if err != nil || len(overrides) == 0 || len(ready.Models) == 0 {
		return ready
	}
	models := append([]domain.Model(nil), ready.Models...)
	for i, model := range models {
		if tokens, ok := overrides[model.ID]; ok {
			models[i].ContextWindow = tokens
		}
	}
	ready.Models = models
	return ready
}
