package artideckcallback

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
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"shioji/internal/domain"
	"shioji/internal/harness"
)

const (
	// UnsubscribeExitCode matches Artideck/Ryugi custom-host
	// UNSUBSCRIBE_EXIT_CODE so retired sessions cleanly tear down watchers.
	UnsubscribeExitCode = 10

	envURL     = "SHIOJI_CALLBACK_URL"
	envToken   = "SHIOJI_CALLBACK_TOKEN"
	envSession = "SHIOJI_CALLBACK_SESSION"
	envHosts   = "RYUGI_HOSTS_CONFIG"

	maxTokenFileBytes = 1024
)

// Config configures a loopback HTTP callback bridge plus a private
// Artideck/Ryugi custom-host config file for a single owned session runtime.
type Config struct {
	AgentName       string
	SessionKey      string
	OpPrefix        string
	Identity        func() (sessionID, sourceRef string)
	OnMessage       func(context.Context, harness.IncomingMessage) error
	Command         []string
	ExportBearerEnv bool // Only enable for harnesses whose documented contract requires SHIOJI_CALLBACK_URL/TOKEN in env.
}

// Bridge owns a per-runtime loopback HTTP endpoint and its private temporary
// directory holding the bearer token and Artideck custom-host config.
type Bridge struct {
	server          *http.Server
	expectedHost    string
	url             string
	token           string
	sessionKey      string
	dir             string
	tokenFile       string
	hostsFile       string
	exportBearerEnv bool
	closed          atomic.Bool
	closeOnce       sync.Once
}

func validSessionKey(s string) bool {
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

// SweepStaleDirs removes orphaned /tmp/shioji-callback-* directories left
// behind by previously crashed worker processes owned by the current UID.
func SweepStaleDirs() {
	entries, err := filepath.Glob("/tmp/shioji-callback-*")
	if err != nil {
		return
	}
	uid := uint32(os.Getuid())
	now := time.Now()
	for _, dir := range entries {
		fi, err := os.Lstat(dir)
		if err != nil || !fi.IsDir() || now.Sub(fi.ModTime()) < 10*time.Second {
			continue
		}
		if st, ok := fi.Sys().(*syscall.Stat_t); ok && st.Uid != uid {
			continue
		}
		pidBytes, err := readBoundedRegularFile(filepath.Join(dir, "pid"), 32)
		if err != nil {
			continue
		}
		pid, err := strconv.Atoi(strings.TrimSpace(string(pidBytes)))
		if err != nil || pid <= 1 || pid == os.Getpid() {
			continue
		}
		if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			_ = os.RemoveAll(dir)
		}
	}
}

func Start(cfg Config) (*Bridge, error) {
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
	if !validSessionKey(sessionKey) {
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
	_ = os.WriteFile(filepath.Join(dir, "pid"), []byte(strconv.Itoa(os.Getpid())), 0o600)

	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	expectedHost := listener.Addr().String()
	endpointURL := "http://" + expectedHost + "/message"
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
			command = []string{exe, "callback-deliver", "--url", endpointURL, "--token-file", tokenFile, "--session", sessionKey}
		}
	}
	hostsFile := ""
	if len(command) > 0 {
		hostsDoc := map[string]any{
			"hosts": map[string]any{
				"shioji": map[string]any{
					"env":       envSession,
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

	b := &Bridge{
		expectedHost:    expectedHost,
		url:             endpointURL,
		token:           token,
		sessionKey:      sessionKey,
		dir:             dir,
		tokenFile:       tokenFile,
		hostsFile:       hostsFile,
		exportBearerEnv: cfg.ExportBearerEnv,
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

func (b *Bridge) URL() string        { return b.url }
func (b *Bridge) Token() string      { return b.token }
func (b *Bridge) SessionKey() string { return b.sessionKey }
func (b *Bridge) HostsFile() string  { return b.hostsFile }
func (b *Bridge) TokenFile() string  { return b.tokenFile }

func (b *Bridge) Env() []string {
	if b == nil {
		return nil
	}
	out := []string{
		envSession + "=" + b.sessionKey,
	}
	if b.exportBearerEnv {
		out = append(out,
			envURL+"="+b.url,
			envToken+"="+b.token,
		)
	}
	if b.hostsFile != "" {
		out = append(out, envHosts+"="+b.hostsFile)
	}
	return out
}

// AppendEnv strips any inherited callback markers from env and appends this
// runtime's owned callback environment variables when b != nil.
func AppendEnv(env []string, b *Bridge) []string {
	out := make([]string, 0, len(env)+4)
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		switch name {
		case envURL, envToken, envSession, envHosts:
			continue
		}
		out = append(out, entry)
	}
	if b != nil {
		out = append(out, b.Env()...)
	}
	return out
}

func (b *Bridge) Close() error {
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

func (b *Bridge) serve(w http.ResponseWriter, req *http.Request, opPrefix string, identity func() (string, string), onMessage func(context.Context, harness.IncomingMessage) error) {
	if req.Host != b.expectedHost {
		w.WriteHeader(http.StatusForbidden)
		return
	}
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
		ID      string `json:"id"`
		Text    string `json:"text"`
		Session string `json:"session,omitempty"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, req.Body, 64<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || decoder.Decode(new(any)) != io.EOF ||
		input.ID == "" || len(input.ID) > 128 || strings.TrimSpace(input.Text) == "" || len(input.Text) > 32<<10 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if input.Session != "" && input.Session != b.sessionKey {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	owned, source := identity()
	if owned == "" || source == "" {
		w.WriteHeader(http.StatusConflict)
		return
	}
	digest := sha256.Sum256([]byte(owned + "\x00" + source + "\x00" + input.ID))
	message := harness.IncomingMessage{
		OperationID: opPrefix + hex.EncodeToString(digest[:]),
		SessionID:   owned,
		SourceRef:   source,
		Text:        input.Text,
	}
	if err := onMessage(req.Context(), message); err != nil {
		if errors.Is(err, harness.ErrCallbackRetired) {
			w.WriteHeader(http.StatusGone)
			return
		}
		w.WriteHeader(http.StatusConflict)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func readBoundedRegularFile(path string, maxBytes int64) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("callback token file must be a regular file")
	}
	if info.Size() > maxBytes {
		return nil, errors.New("callback token file exceeds maximum size")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, errors.New("callback token file exceeds maximum size")
	}
	return data, nil
}

// DeliverMain implements the `shioji-worker callback-deliver` command invoked
// by Artideck/Ryugi custom-host watchers (hook/src/cmd.rs).
func DeliverMain(args []string) (handled bool, exitCode int, err error) {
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
	expectedSession := fs.String("session", "", "expected subscription session key")
	if err := fs.Parse(args); err != nil {
		return 1, err
	}
	targetURL := strings.TrimSpace(*rawURL)
	if targetURL == "" {
		targetURL = strings.TrimSpace(os.Getenv(envURL))
	}
	parsed, err := url.Parse(targetURL)
	if err != nil || parsed.Scheme != "http" || parsed.Hostname() != "127.0.0.1" || parsed.Port() == "" || parsed.Path != "/message" {
		return UnsubscribeExitCode, writeDeliverStatus(stdout, "unsubscribe", "invalid loopback callback URL")
	}
	token := ""
	if path := strings.TrimSpace(*tokenFile); path != "" {
		rawToken, readErr := readBoundedRegularFile(path, maxTokenFileBytes)
		if readErr != nil {
			if os.IsNotExist(readErr) {
				return UnsubscribeExitCode, writeDeliverStatus(stdout, "unsubscribe", "callback session closed")
			}
			return 1, writeDeliverStatus(stdout, "retry", readErr.Error())
		}
		token = strings.TrimSpace(string(rawToken))
	} else {
		token = strings.TrimSpace(os.Getenv(envToken))
	}
	if token == "" {
		return UnsubscribeExitCode, writeDeliverStatus(stdout, "unsubscribe", "missing callback token")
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
	if payload.Host != "" && payload.Host != "shioji" {
		return UnsubscribeExitCode, writeDeliverStatus(stdout, "unsubscribe", "mismatched callback host")
	}
	wantSess := strings.TrimSpace(*expectedSession)
	if wantSess != "" && payload.Session != "" && payload.Session != wantSess {
		return UnsubscribeExitCode, writeDeliverStatus(stdout, "unsubscribe", "mismatched callback session")
	}
	text := strings.TrimSpace(payload.WakeMessage)
	if text == "" {
		return 0, writeDeliverStatus(stdout, "ignored", "")
	}
	if len(text) > 32<<10 {
		text = string([]rune(text)[:8000])
	}
	deliveryID := extractEventID(payload.Event)
	if deliveryID == "" {
		sum := sha256.Sum256([]byte(payload.Host + "\x00" + payload.Session + "\x00" + payload.Artifact + "\x00" + payload.Type + "\x00" + text))
		deliveryID = hex.EncodeToString(sum[:])
	}
	if len(deliveryID) > 128 {
		sum := sha256.Sum256([]byte(deliveryID))
		deliveryID = hex.EncodeToString(sum[:])
	}

	reqBody, _ := json.Marshal(struct {
		ID      string `json:"id"`
		Text    string `json:"text"`
		Session string `json:"session,omitempty"`
	}{ID: deliveryID, Text: text, Session: strings.TrimSpace(payload.Session)})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(reqBody))
	if err != nil {
		return 1, writeDeliverStatus(stdout, "retry", err.Error())
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")

	client := &http.Client{
		Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, syscall.ECONNREFUSED) {
			return UnsubscribeExitCode, writeDeliverStatus(stdout, "unsubscribe", "callback bridge closed")
		}
		return 1, writeDeliverStatus(stdout, "retry", err.Error())
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))

	switch resp.StatusCode {
	case http.StatusOK, http.StatusAccepted:
		return 0, writeDeliverStatus(stdout, "queued", "")
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusGone:
		return UnsubscribeExitCode, writeDeliverStatus(stdout, "unsubscribe", fmt.Sprintf("HTTP %d", resp.StatusCode))
	default:
		return 1, writeDeliverStatus(stdout, "retry", fmt.Sprintf("HTTP %d", resp.StatusCode))
	}
}

func extractEventID(raw json.RawMessage) string {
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
