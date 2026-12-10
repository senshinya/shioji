package harness

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"shioji/internal/domain"
)

const (
	// CallbackUnsubscribeExitCode matches Artideck/Ryugi custom-host
	// UNSUBSCRIBE_EXIT_CODE so retired sessions cleanly tear down watchers.
	CallbackUnsubscribeExitCode = 10

	callbackEnvURL     = "SHIOJI_CALLBACK_URL"
	callbackEnvToken   = "SHIOJI_CALLBACK_TOKEN"
	callbackEnvSession = "SHIOJI_CALLBACK_SESSION"
	callbackEnvHosts   = "RYUGI_HOSTS_CONFIG"
)

// HostCallbackConfig configures a loopback HTTP callback bridge plus a private
// Artideck/Ryugi custom-host config file for a single owned session runtime.
type HostCallbackConfig struct {
	AgentName  string
	SessionKey string
	OpPrefix   string
	Identity   func() (sessionID, sourceRef string)
	OnMessage  func(context.Context, IncomingMessage) error
	Command    []string
}

// HostCallback owns a per-runtime loopback HTTP endpoint and its private
// temporary directory holding the bearer token and custom-host config.
type HostCallback struct {
	server     *http.Server
	url        string
	token      string
	sessionKey string
	dir        string
	tokenFile  string
	hostsFile  string
	closed     atomic.Bool
	closeOnce  sync.Once
}

func validCallbackSessionKey(s string) bool {
	if len(s) == 0 || len(s) > 128 || s == "." || s == ".." || strings.Contains(s, "..") {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '.' || c == ':' || c == '-' {
			continue
		}
		return false
	}
	return true
}

func StartHostCallback(cfg HostCallbackConfig) (*HostCallback, error) {
	if cfg.Identity == nil || cfg.OnMessage == nil {
		return nil, errors.New("host callback requires identity and message handler")
	}
	opPrefix := cfg.OpPrefix
	if opPrefix == "" {
		opPrefix = "host-callback:"
	}
	agentName := strings.TrimSpace(cfg.AgentName)
	if agentName == "" {
		agentName = "Shioji"
	}
	sessionKey := strings.TrimSpace(cfg.SessionKey)
	if !validCallbackSessionKey(sessionKey) {
		sessionKey = domain.NewID()
	}

	// Keep the private callback directory under /tmp (outside /Users) so
	// sandboxed agent subprocesses can still read RYUGI_HOSTS_CONFIG.
	dir, err := os.MkdirTemp("/tmp", "shioji-callback-")
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}

	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	endpointURL := "http://" + listener.Addr().String() + "/message"
	token := domain.NewID() + domain.NewID()
	tokenFile := filepath.Join(dir, "token")
	if err := os.WriteFile(tokenFile, []byte(token), 0o600); err != nil {
		_ = listener.Close()
		_ = os.RemoveAll(dir)
		return nil, err
	}

	command := slices.Clone(cfg.Command)
	if len(command) == 0 {
		if exe, exeErr := os.Executable(); exeErr == nil && filepath.IsAbs(exe) {
			command = []string{exe, "callback-deliver", "--url", endpointURL, "--token-file", tokenFile}
		}
	}
	hostsFile := ""
	if len(command) > 0 {
		hostsDoc := map[string]any{
			"hosts": map[string]any{
				"shioji": map[string]any{
					"env":       callbackEnvSession,
					"agent":     agentName,
					"command":   command,
					"timeoutMs": 15000,
				},
			},
		}
		raw, err := json.Marshal(hostsDoc)
		if err != nil {
			_ = listener.Close()
			_ = os.RemoveAll(dir)
			return nil, err
		}
		hostsFile = filepath.Join(dir, "hosts.json")
		if err := os.WriteFile(hostsFile, raw, 0o600); err != nil {
			_ = listener.Close()
			_ = os.RemoveAll(dir)
			return nil, err
		}
	}

	b := &HostCallback{
		url:        endpointURL,
		token:      token,
		sessionKey: sessionKey,
		dir:        dir,
		tokenFile:  tokenFile,
		hostsFile:  hostsFile,
	}
	b.server = &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			b.serve(w, req, opPrefix, cfg.Identity, cfg.OnMessage)
		}),
		ReadHeaderTimeout: 3 * time.Second,
		ReadTimeout:       5 * time.Second,
		WriteTimeout:      10 * time.Second,
	}
	go func() { _ = b.server.Serve(listener) }()
	return b, nil
}

func (b *HostCallback) URL() string        { return b.url }
func (b *HostCallback) Token() string      { return b.token }
func (b *HostCallback) SessionKey() string { return b.sessionKey }
func (b *HostCallback) HostsFile() string  { return b.hostsFile }
func (b *HostCallback) TokenFile() string  { return b.tokenFile }

func (b *HostCallback) Env() []string {
	if b == nil {
		return nil
	}
	out := []string{
		callbackEnvURL + "=" + b.url,
		callbackEnvToken + "=" + b.token,
		callbackEnvSession + "=" + b.sessionKey,
	}
	if b.hostsFile != "" {
		out = append(out, callbackEnvHosts+"="+b.hostsFile)
	}
	return out
}

// AppendHostCallbackEnv strips any inherited callback markers from env and
// appends this runtime's owned callback environment variables when b != nil.
func AppendHostCallbackEnv(env []string, b *HostCallback) []string {
	out := make([]string, 0, len(env)+4)
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		switch name {
		case callbackEnvURL, callbackEnvToken, callbackEnvSession, callbackEnvHosts:
			continue
		}
		out = append(out, entry)
	}
	if b != nil {
		out = append(out, b.Env()...)
	}
	return out
}

func (b *HostCallback) Close() error {
	if b == nil {
		return nil
	}
	var err error
	b.closeOnce.Do(func() {
		b.closed.Store(true)
		if b.server != nil {
			err = b.server.Close()
		}
		if b.dir != "" {
			_ = os.RemoveAll(b.dir)
		}
	})
	return err
}

func (b *HostCallback) serve(w http.ResponseWriter, req *http.Request, opPrefix string, identity func() (string, string), onMessage func(context.Context, IncomingMessage) error) {
	if req.URL.Path != "/message" || subtle.ConstantTimeCompare([]byte(req.Header.Get("Authorization")), []byte("Bearer "+b.token)) != 1 {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if req.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if b.closed.Load() {
		w.WriteHeader(http.StatusGone)
		return
	}
	var input struct {
		ID   string `json:"id"`
		Text string `json:"text"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, req.Body, 64<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || decoder.Decode(new(any)) != io.EOF ||
		input.ID == "" || len(input.ID) > 128 || strings.TrimSpace(input.Text) == "" || len(input.Text) > 32<<10 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	owned, source := identity()
	if owned == "" || source == "" {
		w.WriteHeader(http.StatusConflict)
		return
	}
	digest := sha256.Sum256([]byte(owned + "\x00" + source + "\x00" + input.ID))
	message := IncomingMessage{
		OperationID: opPrefix + hex.EncodeToString(digest[:]),
		SessionID:   owned,
		SourceRef:   source,
		Text:        input.Text,
	}
	if err := onMessage(req.Context(), message); err != nil {
		if isRetiredCallbackError(err) {
			w.WriteHeader(http.StatusGone)
			return
		}
		w.WriteHeader(http.StatusConflict)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func isRetiredCallbackError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "retired") ||
		strings.Contains(msg, "已退休") ||
		strings.Contains(msg, "no longer current") ||
		strings.Contains(msg, "session is unavailable")
}

// CallbackDeliverMain implements the `shioji-worker callback-deliver` command
// invoked by Artideck/Ryugi custom-host watchers (hook/src/cmd.rs).
func CallbackDeliverMain(args []string) (handled bool, exitCode int, err error) {
	if len(args) == 0 || args[0] != "callback-deliver" {
		return false, 0, nil
	}
	code, runErr := runCallbackDeliver(args[1:], os.Stdin, os.Stdout)
	return true, code, runErr
}

func runCallbackDeliver(args []string, stdin io.Reader, stdout io.Writer) (int, error) {
	fs := flag.NewFlagSet("callback-deliver", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	rawURL := fs.String("url", "", "loopback callback URL")
	tokenFile := fs.String("token-file", "", "private bearer token file")
	if err := fs.Parse(args); err != nil {
		return 1, err
	}
	targetURL := strings.TrimSpace(*rawURL)
	if targetURL == "" {
		targetURL = strings.TrimSpace(os.Getenv(callbackEnvURL))
	}
	parsed, err := url.Parse(targetURL)
	if err != nil || parsed.Scheme != "http" || (parsed.Hostname() != "127.0.0.1" && parsed.Hostname() != "localhost") || parsed.Path != "/message" {
		return CallbackUnsubscribeExitCode, writeDeliverStatus(stdout, "unsubscribe", "invalid loopback callback URL")
	}
	token := ""
	if path := strings.TrimSpace(*tokenFile); path != "" {
		rawToken, readErr := os.ReadFile(path)
		if readErr != nil {
			if os.IsNotExist(readErr) {
				return CallbackUnsubscribeExitCode, writeDeliverStatus(stdout, "unsubscribe", "callback session closed")
			}
			return 1, writeDeliverStatus(stdout, "retry", readErr.Error())
		}
		token = strings.TrimSpace(string(rawToken))
	} else {
		token = strings.TrimSpace(os.Getenv(callbackEnvToken))
	}
	if token == "" {
		return CallbackUnsubscribeExitCode, writeDeliverStatus(stdout, "unsubscribe", "missing callback token")
	}

	rawBody, err := io.ReadAll(io.LimitReader(stdin, 128<<10))
	if err != nil {
		return 1, writeDeliverStatus(stdout, "retry", err.Error())
	}
	var payload struct {
		Host        string          `json:"host"`
		Session     string          `json:"session"`
		Artifact    string          `json:"artifact"`
		Type        string          `json:"type"`
		WakeMessage string          `json:"wakeMessage"`
		Event       json.RawMessage `json:"event"`
	}
	if err := json.Unmarshal(rawBody, &payload); err != nil {
		return 1, writeDeliverStatus(stdout, "retry", "invalid callback payload")
	}
	text := strings.TrimSpace(payload.WakeMessage)
	if text == "" {
		return 0, writeDeliverStatus(stdout, "ignored", "")
	}
	if len(text) > 32<<10 {
		text = string([]rune(text)[:8000])
	}
	deliveryID := extractCallbackEventID(payload.Event)
	if deliveryID == "" {
		sum := sha256.Sum256([]byte(payload.Host + "\x00" + payload.Session + "\x00" + payload.Artifact + "\x00" + payload.Type + "\x00" + text))
		deliveryID = hex.EncodeToString(sum[:])
	}
	if len(deliveryID) > 128 {
		sum := sha256.Sum256([]byte(deliveryID))
		deliveryID = hex.EncodeToString(sum[:])
	}

	reqBody, _ := json.Marshal(struct {
		ID   string `json:"id"`
		Text string `json:"text"`
	}{ID: deliveryID, Text: text})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(reqBody))
	if err != nil {
		return 1, writeDeliverStatus(stdout, "retry", err.Error())
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, syscall.ECONNREFUSED) {
			return CallbackUnsubscribeExitCode, writeDeliverStatus(stdout, "unsubscribe", "callback bridge closed")
		}
		return 1, writeDeliverStatus(stdout, "retry", err.Error())
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))

	switch resp.StatusCode {
	case http.StatusOK, http.StatusAccepted:
		return 0, writeDeliverStatus(stdout, "queued", "")
	case http.StatusUnauthorized, http.StatusGone:
		return CallbackUnsubscribeExitCode, writeDeliverStatus(stdout, "unsubscribe", fmt.Sprintf("HTTP %d", resp.StatusCode))
	default:
		return 1, writeDeliverStatus(stdout, "retry", fmt.Sprintf("HTTP %d", resp.StatusCode))
	}
}

func extractCallbackEventID(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var fields map[string]any
	if json.Unmarshal(raw, &fields) != nil {
		return ""
	}
	for _, key := range []string{"deliveryId", "id", "eventId"} {
		if v, ok := fields[key].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func writeDeliverStatus(w io.Writer, status, reason string) error {
	doc := map[string]string{"status": status}
	if reason != "" {
		doc["reason"] = reason
	}
	raw, _ := json.Marshal(doc)
	_, err := fmt.Fprintln(w, string(raw))
	return err
}
