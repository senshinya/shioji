package plugins

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"shioji/internal/domain"
)

type state struct {
	Port      int
	Keys      map[string]string
	Installed map[string]domain.Plugin
	Pending   map[string]domain.Plugin
	Receipts  map[string]string
	Revision  int64
}
type Manager struct {
	hosts     map[string]*providerHost
	closed    bool
	serving   bool
	draining  map[string]int
	preparing map[string]string
	root      string
	env       []string
	mu        sync.Mutex
	db        state
	fault     error
	active    map[string]int
	slots     chan struct{}
}

func New(root string, env []string) *Manager {
	if env == nil {
		env = os.Environ()
	}
	m := &Manager{hosts: map[string]*providerHost{}, draining: map[string]int{}, preparing: map[string]string{}, root: root, env: env, active: map[string]int{}, slots: make(chan struct{}, 8)}
	m.db = state{Keys: map[string]string{}, Installed: map[string]domain.Plugin{}, Pending: map[string]domain.Plugin{}, Receipts: map[string]string{}}
	b, err := os.ReadFile(filepath.Join(root, "catalog.json"))
	if err == nil {
		m.fault = json.Unmarshal(b, &m.db)
	} else if !os.IsNotExist(err) {
		m.fault = err
	}
	if m.fault == nil {
		for id := range m.db.Pending {
			m.settle(id)
		}
	}
	return m
}
func (m *Manager) commit(db state) error {
	if err := os.MkdirAll(m.root, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(m.root, ".catalog-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(db)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = os.Rename(f.Name(), filepath.Join(m.root, "catalog.json"))
	}
	if err == nil {
		m.db = db
	}
	return err
}
func (s state) copy() state {
	return state{Port: s.Port, Keys: maps.Clone(s.Keys), Installed: maps.Clone(s.Installed), Pending: maps.Clone(s.Pending), Receipts: maps.Clone(s.Receipts), Revision: s.Revision}
}
func (m *Manager) List() ([]domain.Plugin, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fault != nil {
		return nil, m.fault
	}
	out := make([]domain.Plugin, 0, len(m.db.Installed))
	for _, p := range m.db.Installed {
		p.Active = m.active[p.ID] + m.draining[p.ID]
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}
func (m *Manager) data(id string) string {
	return filepath.Join(m.root, "data", fmt.Sprintf("%x", []byte(id)))
}
func (m *Manager) dir(p domain.Plugin) string { return filepath.Join(m.root, "packages", p.Digest) }
func (m *Manager) prepare(ctx context.Context, r domain.PluginRequest) (domain.Plugin, error) {
	var empty domain.Plugin
	if !r.Trust {
		return empty, errors.New("请先确认信任此插件")
	}
	p, files, err := snapshot(r.Source)
	if err != nil {
		return empty, err
	}
	if p.Digest != r.Digest || p.ID != r.ID {
		return empty, errors.New("插件包已改变，请重新检查")
	}
	if err = checkConfig(p, r.Config); err != nil {
		return empty, err
	}
	dest := m.dir(p)
	if err = os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
		return empty, err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(dest), ".install-")
	if err != nil {
		return empty, err
	}
	defer os.RemoveAll(tmp)
	for name, b := range files {
		path := filepath.Join(tmp, name)
		if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return empty, err
		}
		if err = os.WriteFile(path, b, 0600); err != nil {
			return empty, err
		}
	}
	fresh := true
	if err = os.Rename(tmp, dest); err != nil {
		fresh = false
		if present, e := Inspect(dest); e != nil || present.Digest != p.Digest {
			return empty, err
		}
	}
	var check domain.PluginPanel
	if err = m.invoke(ctx, dest, p, Invocation{Kind: "check"}, nil, &check); err != nil {
		if fresh {
			_ = os.RemoveAll(dest)
		}
		return empty, err
	}
	p.HasUsage = check.HasUsage
	p.Config = r.Config
	p.Config.Enabled = false
	return p, nil
}
func (m *Manager) Change(ctx context.Context, r domain.PluginRequest) (domain.Plugin, error) {
	var empty domain.Plugin
	if r.Operation == "" || len(r.Operation) > 128 || !identifier.MatchString(r.ID) {
		return empty, badManifest
	}
	raw, _ := json.Marshal(r)
	fingerprint := fmt.Sprintf("%x", sha256.Sum256(raw))
	m.mu.Lock()
	defer m.mu.Unlock()
	check := func() (domain.Plugin, bool, error) {
		p, exists := m.db.Installed[r.ID]
		if m.fault != nil {
			return empty, true, m.fault
		}
		if saved, ok := m.db.Receipts[r.Operation]; ok && m.preparing[r.ID] != r.Operation {
			if saved != fingerprint {
				return empty, true, errors.New("操作标识重复")
			}
			return p, true, nil
		}
		if exists == (r.Action == "install") || p.Revision != r.Revision || p.Pending != "" {
			return empty, true, errors.New("设备配置已变化，请重新载入")
		}
		return p, false, nil
	}
	p, done, err := check()
	if done {
		return p, err
	}
	if m.preparing[r.ID] != "" {
		return empty, errors.New("正在验证此插件，请稍后查询")
	}
	next := p
	switch r.Action {
	case "install", "update":
		if !r.Trust {
			return empty, errors.New("请先确认信任此插件")
		}
		// Reserve before importing trusted code. A lost response is resolved by
		// querying this operation instead of running plugin initialization twice.
		started := m.db.copy()
		started.Receipts[r.Operation] = "pending:" + fingerprint
		if err = m.commit(started); err != nil {
			return empty, err
		}
		m.preparing[r.ID] = r.Operation
		defer func() {
			delete(m.preparing, r.ID)
			if m.db.Receipts[r.Operation] == "pending:"+fingerprint {
				failed := m.db.copy()
				failed.Receipts[r.Operation] = "failed:" + fingerprint
				if e := m.commit(failed); e != nil {
					m.fault = e
				}
			}
		}()
		m.mu.Unlock()
		next, err = m.prepare(ctx, r)
		m.mu.Lock()
		if err != nil {
			return empty, err
		}
		p, done, err = check()
		if done {
			return p, err
		}
		next.History = p.History
	case "disable":
		next.Config.Enabled = false
	case "save":
		if err = checkConfig(p, r.Config); err != nil {
			return empty, err
		}
		next.Config = r.Config
	case "remove":
		next = empty
	default:
		return empty, errors.New("未知插件操作")
	}
	db := m.db.copy()
	db.Revision++
	next.Revision = db.Revision
	db.Receipts[r.Operation] = fingerprint
	if r.Action == "update" || r.Action == "remove" {
		p.Config.Enabled = false
		p.Pending = r.Action
		p.Revision = db.Revision
		if r.Clean && r.Action == "remove" {
			p.Pending = "clean"
		}
		db.Installed[r.ID] = p
		db.Pending[r.ID] = next
	} else {
		db.Installed[r.ID] = next
	}
	if err = m.commit(db); err != nil {
		return empty, err
	}
	m.settle(r.ID)
	return m.db.Installed[r.ID], m.fault
}
func (m *Manager) settle(id string) {
	m.idleHost(id)
	next, ok := m.db.Pending[id]
	if !ok || m.active[id] > 0 || m.draining[id] > 0 {
		return
	}
	db := m.db.copy()
	old := db.Installed[id]
	delete(db.Pending, id)
	if old.Pending == "clean" {
		if err := os.RemoveAll(m.data(id)); err != nil {
			m.fault = err
			return
		}
	}
	if next.ID == "" {
		delete(db.Installed, id)
		delete(db.Keys, id)
	} else {
		next.History = old.History
		db.Installed[id] = next
	}
	if m.fault = m.commit(db); m.fault == nil && old.Digest != next.Digest {
		os.RemoveAll(m.dir(old))
	}
}

type Invocation struct {
	Revision                                                int64
	Kind, ID, Workspace, Profile, Directory, Input, EventID string
	At                                                      int64
	Body                                                    string
	Refresh                                                 bool
}

func permitted(p domain.Plugin, in Invocation) bool {
	if !p.Config.Enabled || in.Revision != 0 && p.Revision != in.Revision {
		return false
	}
	if in.Kind == "models" || in.Kind == "probe" || in.Kind == "usage" || in.Kind == "responses" {
		return p.Provider
	}
	if !p.Allows(in.Workspace) || p.Config.Directories != nil && (in.Directory == "" || p.Config.Directories[in.Workspace] != in.Directory) {
		return false
	}
	matches := func(a domain.PluginAction) bool { return in.ID == a.ID }
	switch in.Kind {
	case "command":
		return slices.ContainsFunc(p.Commands, matches)
	case "tool":
		return slices.Contains(p.Config.Profiles, in.Profile) && slices.ContainsFunc(p.Tools, matches)
	case "event":
		return slices.Contains(p.Config.Events, in.ID)
	}
	return false
}
func (m *Manager) begin(id string, in Invocation) (domain.Plugin, func(bool), error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.db.Installed[id]
	if in.Kind == "responses" && m.draining[id] > 0 && p.Provider {
		p.Config.Enabled = true
	}
	if m.closed || m.fault != nil || !permitted(p, in) {
		return p, nil, errors.New("插件未启用或未授权此操作")
	}
	select {
	case m.slots <- struct{}{}:
	default:
		return p, nil, errors.New("插件执行繁忙，请稍后重试")
	}
	m.active[id]++
	start := time.Now()
	return p, func(failed bool) {
		m.mu.Lock()
		defer m.mu.Unlock()
		<-m.slots
		m.active[id]--
		db := m.db.copy()
		current := db.Installed[id]
		log := domain.PluginRun{At: start.UnixMilli(), Millis: time.Since(start).Milliseconds(), Kind: in.Kind, ID: in.ID, Failed: failed}
		current.History = append([]domain.PluginRun{log}, current.History[:min(49, len(current.History))]...)
		db.Installed[id] = current
		if err := m.commit(db); err != nil {
			m.fault = err
			return
		}
		m.settle(id)
	}, nil
}

func (m *Manager) SupportsUsage(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.db.Installed[id]
	return p.Config.Enabled && p.Provider && p.HasUsage
}

func (m *Manager) Receipt(operation string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	value := m.db.Receipts[operation]
	switch {
	case value == "":
		return "unknown"
	case strings.HasPrefix(value, "failed:"):
		return "failed"
	case strings.HasPrefix(value, "pending:"):
		for _, op := range m.preparing {
			if op == operation {
				return "pending"
			}
		}
		return "unknown"
	default:
		return "committed"
	}
}

// HoldProvider keeps the current version available between HTTP calls in
// already accepted turns. New submissions must still pass ProviderError.
func (m *Manager) HoldProvider(id string) func() {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.db.Installed[id]
	if !p.Provider || !p.Config.Enabled {
		return nil
	}
	m.draining[id]++
	return func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.draining[id]--
		m.settle(id)
	}
}
