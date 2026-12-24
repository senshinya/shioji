package app

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"strings"
	"time"
)

// All pane projections share both the disclosure map and its dirty flag.
type layoutState struct {
	writer *StateWriter
	dirty  bool
}

func (m *Model) changedLayout() {
	m.CollapsedVersion++
	if m.layout != nil {
		m.layout.dirty = true
	}
}

func (m *Model) SetCollapsed(key string, value bool) {
	if value && strings.HasPrefix(key, "command-output:") {
		m.ForgetCollapsed(key)
		return
	}
	if v, ok := m.Collapsed[key]; ok && v == value {
		return
	}
	m.Collapsed[key] = value
	m.changedLayout()
}
func (m *Model) ForgetCollapsed(key string) {
	if _, ok := m.Collapsed[key]; ok {
		delete(m.Collapsed, key)
		m.changedLayout()
	}
}

func (m *Model) loadLayout(path string, saved savedState) {
	if saved.LayoutSeparate {
		b, err := os.ReadFile(path + ".layout")
		var layout map[string]bool
		if err == nil && json.Unmarshal(b, &layout) == nil && layout != nil {
			m.Collapsed = layout
			m.layoutLoaded = true
			return
		}
		m.Error = "无法读取折叠状态，已保留草稿"
	}
	for k, v := range saved.Collapsed {
		if !v || !strings.HasPrefix(k, "command-output:") {
			m.Collapsed[k] = v
		}
	}
}

// Commit and verify the sidecar before the first core save can remove legacy
// disclosure keys. On failure the caller continues with inline persistence.
func (m *Model) SeparateLayout(path string) error {
	if m.layout != nil {
		return nil
	}
	path += ".layout"
	if !m.layoutLoaded {
		data, err := json.Marshal(m.Collapsed)
		if err != nil {
			return err
		}
		if err = WriteState(path, data); err != nil {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var check map[string]bool
		if json.Unmarshal(b, &check) != nil || !maps.Equal(check, m.Collapsed) {
			return errors.New("折叠状态校验失败")
		}
	}
	w := NewStateWriter(path)
	w.SetDebounce(500 * time.Millisecond)
	m.layout = &layoutState{writer: w}
	return nil
}
func (m *Model) queueLayout() {
	if l := m.layout; l != nil && l.dirty {
		l.writer.queue(stateWrite{layout: maps.Clone(m.Collapsed)})
		l.dirty = false
	}
}
func (m *Model) CloseLayout() {
	if m.layout != nil {
		m.queueLayout()
		m.layout.writer.Close()
		m.layout = nil
	}
}
