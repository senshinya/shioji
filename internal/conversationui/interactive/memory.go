package interactive

import (
	lang "shioji/internal/intelligentui"
	"slices"
	"strings"
)

// Memory belongs to a single UI window. A stream can remount as a history
// row before its first disk write. Carry edits only across an identical or
// growing program, never across a correction to a committed declaration.
type Memory struct{ entries []entry }
type entry struct {
	key, prefix string
	state       lang.State
	closed      bool
}

func (m *Memory) recall(key, code string) (lang.State, bool) {
	if m != nil {
		for _, e := range m.entries {
			if e.key == key && (code == e.prefix || !e.closed && strings.HasPrefix(code, e.prefix)) {
				return e.state.Clone(), true
			}
		}
	}
	return lang.State{}, false
}
func (m *Memory) store(key, code string, closed bool, state lang.State) {
	if m == nil {
		return
	}
	if !closed {
		code = code[:strings.LastIndexByte(code, '\n')+1]
	}
	m.entries = slices.DeleteFunc(m.entries, func(e entry) bool { return e.key == key })
	if len(m.entries) >= 64 {
		m.entries = slices.Delete(m.entries, 0, 1)
	}
	m.entries = append(m.entries, entry{key, strings.Clone(code), state.Clone(), closed})
}
