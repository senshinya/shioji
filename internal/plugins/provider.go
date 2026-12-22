package plugins

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Provider credentials only authenticate a device-local Responses endpoint.
// Upstream credentials never leave the plugin process.
func (m *Manager) Provider(ctx context.Context, id string) (string, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.db.Installed[id]
	if !p.Provider || !p.Config.Enabled {
		return "", "", errors.New("请先启用供应商插件")
	}
	if err := m.listen(ctx); err != nil {
		return "", "", err
	}
	if m.db.Keys[id] == "" {
		db := m.db.copy()
		db.Keys[id] = rand.Text()
		if err := m.commit(db); err != nil {
			return "", "", err
		}
	}
	return fmt.Sprintf("http://127.0.0.1:%d/v1", m.db.Port), m.db.Keys[id], nil
}
func (m *Manager) RestoreProviders(ctx context.Context) {
	context.AfterFunc(ctx, m.Close)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.db.Port != 0 {
		_ = m.listen(ctx)
	}
}
func (m *Manager) ProviderError(id string) error {
	if id == "" {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fault != nil || !m.serving {
		return errors.New("供应商连接不可用，请检查设备端口后重启执行服务")
	}
	p := m.db.Installed[id]
	if !p.Provider || m.db.Keys[id] == "" {
		return errors.New("供应商插件已移除，请重新绑定 Profile")
	}
	if !p.Config.Enabled {
		return errors.New("供应商插件已停用")
	}
	return nil
}
func (m *Manager) listen(ctx context.Context) error {
	if m.serving {
		return nil
	}
	l, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: m.db.Port})
	if err != nil {
		return errors.New("设备上的供应商端口不可用")
	}
	db := m.db.copy()
	db.Port = l.Addr().(*net.TCPAddr).Port
	if err = m.commit(db); err != nil {
		l.Close()
		return err
	}
	m.serving = true
	srv := &http.Server{Handler: http.HandlerFunc(m.serve), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: time.Minute, ReadTimeout: time.Minute}
	go func() { _ = srv.Serve(l); m.mu.Lock(); m.serving = false; m.mu.Unlock() }()
	go func() { <-ctx.Done(); srv.Close() }()
	return nil
}

type flushWriter struct{ http.ResponseWriter }

func (w flushWriter) Write(b []byte) (int, error) {
	n, err := w.ResponseWriter.Write(b)
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
	return n, err
}
func (m *Manager) serve(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != "" {
		http.Error(w, "forbidden", 403)
		return
	}
	id := ""
	m.mu.Lock()
	for name, key := range m.db.Keys {
		if subtle.ConstantTimeCompare([]byte("Bearer "+key), []byte(r.Header.Get("Authorization"))) == 1 {
			id = name
			break
		}
	}
	m.mu.Unlock()
	if id == "" {
		http.Error(w, "unauthorized", 401)
		return
	}
	switch r.Method + " " + strings.TrimSuffix(r.URL.Path, "/") {
	case "GET /v1/models":
		p, err := m.Run(r.Context(), id, Invocation{Kind: "models", Refresh: r.Header.Get("Cache-Control") == "no-cache"})
		if err != nil {
			writeProviderError(w, err)
			return
		}
		var rows []map[string]any
		for _, model := range p.Models {
			row := map[string]any{"id": model.ID, "name": model.Name, "context_window": model.ContextWindow, "object": "model", "owned_by": id}
			row["shioji_features"] = model.ModelFeatures
			row["shioji_fast"] = model.Fast
			if model.Efforts != nil {
				row["supported_reasoning_levels"] = model.Efforts
				if model.DefaultEffort != "" {
					row["default_reasoning_level"] = model.DefaultEffort
				}
			}
			rows = append(rows, row)
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": rows})
	case "POST /v1/responses":
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 32<<20))
		if err != nil || !json.Valid(body) {
			http.Error(w, "invalid request", 400)
			return
		}
		started := false
		err = m.Stream(r.Context(), id, body, func(code int, kind string) { started = true; w.Header().Set("Content-Type", kind); w.WriteHeader(code) }, flushWriter{w})
		if err != nil && !started {
			writeProviderError(w, err)
		}
	default:
		http.NotFound(w, r)
	}
}

// Only relay structured, sanitized plugin failures. Process, filesystem and
// transport errors are private to the worker.
func writeProviderError(w http.ResponseWriter, err error) {
	status, message := http.StatusServiceUnavailable, failed.Error()
	var failure *invocationError
	if errors.As(err, &failure) {
		message = failure.message
		if secs, e := strconv.ParseUint(failure.retryAfter, 10, 32); e == nil {
			w.Header().Set("Retry-After", strconv.FormatUint(secs, 10))
		} else if at, e := http.ParseTime(failure.retryAfter); e == nil {
			w.Header().Set("Retry-After", at.UTC().Format(http.TimeFormat))
		}
		if failure.status >= 400 && failure.status < 600 {
			status = failure.status
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"type": "shioji_plugin_error", "message": message}})
}
