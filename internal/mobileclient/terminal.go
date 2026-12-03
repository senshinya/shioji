package mobileclient

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"shioji/internal/protocol"
	"shioji/internal/terminalvt"
	"shioji/internal/transport"
)

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

func directSSHShellCommand(workdir string) (string, error) {
	workdir = strings.TrimSpace(workdir)
	if workdir == "" {
		return "", nil
	}
	if strings.ContainsAny(workdir, "\x00\r\n") {
		return "", errors.New("远端工作区路径无效")
	}
	return "cd -- " + shellQuote(workdir) + " || cd ~; exec \"${SHELL:-/bin/sh}\" -l", nil
}

// TerminalStream is the unified mobile remote PTY transport implemented by both
// Worker-proxied protocol streams (Minor >= 66) and direct SSH PTY fallback.
type TerminalStream interface {
	io.ReadWriteCloser
	Resize(cols, rows int) error
	ExitCode() (int, bool)
}

// OpenTerminal opens an interactive remote PTY on the endpoint. It prefers the
// Shioji Worker-proxied PTY stream (Minor >= 66) and transparently falls back
// to direct SSH PTY when connecting to an older worker or when the worker is
// unreachable over an authenticated SSH connection.
func (e Endpoint) OpenTerminal(ctx context.Context, signer ssh.Signer, route RouteDial, req protocol.TerminalOpenRequest) (TerminalStream, string, error) {
	req, err := e.prepareTerminalRequest(req)
	if err != nil {
		return nil, "", err
	}

	dial := func(dialCtx context.Context) (net.Conn, error) {
		return e.DialRoute(dialCtx, signer, route)
	}
	stream, openErr := protocol.OpenTerminal(ctx, dial, e.DeviceID, req)
	if openErr == nil {
		return stream, "Worker PTY", nil
	}
	if !errors.Is(openErr, protocol.ErrTerminalStreamUnsupported) && !transport.IsWorkerUnavailable(openErr) {
		return nil, "", openErr
	}

	directStream, err := e.openDirectSSHPTY(ctx, signer, route, req)
	if err != nil {
		return nil, "", err
	}
	return directStream, "SSH PTY", nil
}

// OpenDirectTerminal opens an interactive SSH PTY directly without attempting
// the Shioji Worker terminal bridge first. Used when the device is already
// known to be in the worker-unavailable state.
func (e Endpoint) OpenDirectTerminal(ctx context.Context, signer ssh.Signer, route RouteDial, req protocol.TerminalOpenRequest) (TerminalStream, string, error) {
	req, err := e.prepareTerminalRequest(req)
	if err != nil {
		return nil, "", err
	}
	directStream, err := e.openDirectSSHPTY(ctx, signer, route, req)
	if err != nil {
		return nil, "", err
	}
	return directStream, "SSH PTY", nil
}

func (e Endpoint) prepareTerminalRequest(req protocol.TerminalOpenRequest) (protocol.TerminalOpenRequest, error) {
	if err := e.Validate(); err != nil {
		return req, err
	}
	req.Workdir = strings.TrimSpace(req.Workdir)
	if strings.ContainsAny(req.Workdir, "\x00\r\n") {
		return req, errors.New("远端工作区路径无效")
	}
	if req.Cols <= 0 {
		req.Cols = 80
	}
	if req.Rows <= 0 {
		req.Rows = 24
	}
	if req.Term == "" {
		req.Term = "xterm-256color"
	}
	return req, nil
}

func (e Endpoint) openDirectSSHPTY(ctx context.Context, signer ssh.Signer, route RouteDial, req protocol.TerminalOpenRequest) (TerminalStream, error) {
	shellCmd, err := directSSHShellCommand(req.Workdir)
	if err != nil {
		return nil, err
	}
	dialCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	client, stop, err := e.authenticate(dialCtx, signer, route)
	if err != nil {
		return nil, err
	}
	defer stop()

	session, err := client.NewSession()
	if err != nil {
		client.Close()
		return nil, err
	}
	modes := ssh.TerminalModes{
		ssh.ECHO:          1,
		ssh.TTY_OP_ISPEED: 14400,
		ssh.TTY_OP_OSPEED: 14400,
	}
	if err := session.RequestPty(req.Term, req.Rows, req.Cols, modes); err != nil {
		session.Close()
		client.Close()
		return nil, err
	}
	stdin, err := session.StdinPipe()
	if err != nil {
		session.Close()
		client.Close()
		return nil, err
	}
	stdout, err := session.StdoutPipe()
	if err != nil {
		session.Close()
		client.Close()
		return nil, err
	}
	pr, pw := io.Pipe()
	stderr, err := session.StderrPipe()
	if err != nil {
		session.Close()
		client.Close()
		return nil, err
	}
	if shellCmd != "" {
		err = session.Start(shellCmd)
	} else {
		err = session.Shell()
	}
	if err != nil {
		session.Close()
		client.Close()
		return nil, err
	}
	if !stop() {
		session.Close()
		client.Close()
		return nil, dialCtx.Err()
	}

	s := &sshPTYStream{
		client:  client,
		session: session,
		stdin:   stdin,
		reader:  pr,
	}
	var copyWG sync.WaitGroup
	copyWG.Add(2)
	go func() {
		defer copyWG.Done()
		_, _ = io.Copy(pw, stdout)
	}()
	go func() {
		defer copyWG.Done()
		_, _ = io.Copy(pw, stderr)
	}()
	go func() {
		err := session.Wait()
		code := 0
		if err != nil {
			var exitErr *ssh.ExitError
			if errors.As(err, &exitErr) {
				code = exitErr.ExitStatus()
			} else {
				code = -1
			}
		}
		s.mu.Lock()
		s.exited = true
		s.exitCode = code
		s.mu.Unlock()
		copyWG.Wait()
		_ = pw.Close()
	}()
	return s, nil
}

type sshPTYStream struct {
	client  *ssh.Client
	session *ssh.Session
	stdin   io.WriteCloser
	reader  *io.PipeReader

	mu       sync.Mutex
	closed   bool
	exited   bool
	exitCode int
}

func (s *sshPTYStream) Read(p []byte) (int, error)  { return s.reader.Read(p) }
func (s *sshPTYStream) Write(p []byte) (int, error) { return s.stdin.Write(p) }

func (s *sshPTYStream) Resize(cols, rows int) error {
	if cols <= 0 || rows <= 0 {
		return nil
	}
	return s.session.WindowChange(rows, cols)
}

func (s *sshPTYStream) ExitCode() (int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.exitCode, s.exited
}

func (s *sshPTYStream) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.mu.Unlock()
	_ = s.stdin.Close()
	_ = s.session.Close()
	_ = s.reader.Close()
	return s.client.Close()
}

// TerminalInputMode switches between the native system IME keyboard + compact
// shortcut bar and the 6-row full Keys terminal keyboard.
type TerminalInputMode uint8

const (
	TerminalInputSystem TerminalInputMode = iota
	TerminalInputKeys
)

const (
	DefaultMobileTerminalFontSize float32 = 13
	MinMobileTerminalFontSize     float32 = 10
	MaxMobileTerminalFontSize     float32 = 20
)

// TerminalInputState manages Heeler-style mobile keyboard mode, collapsible
// shortcut strip, one-shot latched modifiers, and terminal font zoom.
type TerminalInputState struct {
	Mode               TerminalInputMode
	ShortcutsCollapsed bool
	CtrlLatched        bool
	AltLatched         bool
	ShiftLatched       bool
	FontSize           float32
}

func NewTerminalInputState() TerminalInputState {
	return TerminalInputState{
		Mode:     TerminalInputSystem,
		FontSize: DefaultMobileTerminalFontSize,
	}
}

func (s *TerminalInputState) ToggleCtrl()  { s.CtrlLatched = !s.CtrlLatched }
func (s *TerminalInputState) ToggleAlt()   { s.AltLatched = !s.AltLatched }
func (s *TerminalInputState) ToggleShift() { s.ShiftLatched = !s.ShiftLatched }

func (s *TerminalInputState) ToggleMode() {
	if s.Mode == TerminalInputKeys {
		s.Mode = TerminalInputSystem
	} else {
		s.Mode = TerminalInputKeys
		s.ShortcutsCollapsed = false
	}
}

func (s *TerminalInputState) ToggleShortcuts() {
	s.ShortcutsCollapsed = !s.ShortcutsCollapsed
}

func (s *TerminalInputState) ClearModifiers() {
	s.CtrlLatched = false
	s.AltLatched = false
	s.ShiftLatched = false
}

func (s *TerminalInputState) EncodeText(text string) []byte {
	if text == "" {
		return nil
	}
	out := terminalvt.EncodeTextWithModifiers(text, s.CtrlLatched, s.AltLatched)
	if s.CtrlLatched || s.AltLatched {
		s.CtrlLatched = false
		s.AltLatched = false
	}
	return out
}

func (s *TerminalInputState) EncodeSpecial(key terminalvt.SpecialKey, appCursor bool) []byte {
	out := terminalvt.EncodeSpecialKey(key, s.CtrlLatched, s.AltLatched, s.ShiftLatched, appCursor)
	s.ClearModifiers()
	return out
}

func (s *TerminalInputState) EncodeKeyRune(lower, shifted string) []byte {
	ch := lower
	if s.ShiftLatched && shifted != "" {
		ch = shifted
	}
	out := terminalvt.EncodeTextWithModifiers(ch, s.CtrlLatched, s.AltLatched)
	s.ClearModifiers()
	return out
}

func (s *TerminalInputState) EncodePaste(text string, bracketed bool) []byte {
	return terminalvt.EncodePaste(text, bracketed)
}

func (s *TerminalInputState) ZoomIn() {
	if s.FontSize <= 0 {
		s.FontSize = DefaultMobileTerminalFontSize
	}
	if s.FontSize < MaxMobileTerminalFontSize {
		s.FontSize++
	}
}

func (s *TerminalInputState) ZoomOut() {
	if s.FontSize <= 0 {
		s.FontSize = DefaultMobileTerminalFontSize
	}
	if s.FontSize > MinMobileTerminalFontSize {
		s.FontSize--
	}
}

func (s *TerminalInputState) ResetZoom() {
	s.FontSize = DefaultMobileTerminalFontSize
}
