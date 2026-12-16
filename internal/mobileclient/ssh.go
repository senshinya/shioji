package mobileclient

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"golang.org/x/crypto/ssh"

	"shioji/internal/domain"
	"shioji/internal/protocol"
	"shioji/internal/tailnet"
	"shioji/internal/transport"
)

const DefaultWorkerPath = "/Applications/Shioji.app/Contents/MacOS/shioji-worker"

type Endpoint struct {
	RelayID         string `json:"relayId,omitempty"`
	RelayName       string `json:"relayName,omitempty"`
	TargetName      string `json:"targetName,omitempty"`
	LinuxArch       string `json:"linuxArch,omitempty"`
	Address         string `json:"address"`
	User            string `json:"user"`
	HostFingerprint string `json:"hostFingerprint"`
	WorkerPath      string `json:"workerPath"`
	StateDirectory  string `json:"stateDirectory,omitempty"`
	DeviceID        string `json:"deviceID,omitempty"`
	TailnetPeerID   string `json:"tailnetPeerID,omitempty"`
}

func (e Endpoint) validateAddress() error {
	host, port, err := net.SplitHostPort(e.Address)
	number, portErr := strconv.Atoi(port)
	if err != nil || strings.TrimSpace(host) == "" || portErr != nil || number < 1 || number > 65535 {
		return errors.New("请输入主机与端口，例如 mac.local:22")
	}
	if strings.TrimSpace(e.User) == "" || strings.ContainsAny(e.User, "\x00\r\n") {
		return errors.New("请输入设备上的 SSH 用户名")
	}
	return nil
}

func (e Endpoint) Validate() error {
	if e.RelayID != "" && (e.RelayID == e.DeviceID || e.DeviceID == "") {
		return errors.New("中转路径无效")
	}
	if err := e.validateAddress(); err != nil {
		return err
	}
	value, ok := strings.CutPrefix(e.HostFingerprint, "SHA256:")
	hash, err := base64.RawStdEncoding.Strict().DecodeString(value)
	if !ok || err != nil || len(hash) != 32 {
		return errors.New("请输入从设备核对的 SHA256 主机指纹")
	}
	if !path.IsAbs(e.WorkerPath) || strings.ContainsAny(e.WorkerPath, "\x00\r\n") {
		return errors.New("请输入设备上执行服务的绝对路径")
	}
	if e.StateDirectory != "" && (!path.IsAbs(e.StateDirectory) || strings.ContainsAny(e.StateDirectory, "\x00\r\n")) {
		return errors.New("执行服务状态目录无效")
	}
	return nil
}

func (e Endpoint) verifyHostKey(_ string, _ net.Addr, key ssh.PublicKey) error {
	if actual := ssh.FingerprintSHA256(key); actual != e.HostFingerprint {
		return fmt.Errorf("SSH 主机指纹与保存的指纹不符（设备返回 %s）", actual)
	}
	return nil
}

func (e Endpoint) command() string {
	return e.bridgeCommand(false)
}
func (e Endpoint) bridgeCommand(relay bool) string {
	remote := quote(e.WorkerPath) + " --bridge"
	if relay {
		remote = quote(e.WorkerPath) + " --relay-bridge"
	}
	if e.StateDirectory != "" {
		remote += " --state-dir " + quote(e.StateDirectory)
	}
	return remote
}

func quote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}

// Dial presents a remote worker bridge as a deadline-capable protocol stream.
// Each call opens its own authenticated channel, including the event watch.
func (e Endpoint) Dial(ctx context.Context, signer ssh.Signer) (net.Conn, error) {
	return e.DialRoute(ctx, signer, nil)
}

// RouteDial optionally routes a saved address through its owning userspace node.
type RouteDial func(context.Context, string, string) (net.Conn, error)

func (e Endpoint) open(ctx context.Context, route RouteDial) (net.Conn, error) {
	if e.RelayID != "" {
		return nil, errors.New("请在中转设备上操作")
	}
	if e.TailnetPeerID != "" {
		if route == nil {
			return nil, fmt.Errorf("Tailnet 网络尚未连接：%w", tailnet.ErrTailnetStarting)
		}
		return route(ctx, e.TailnetPeerID, e.Address)
	}
	return (&net.Dialer{}).DialContext(ctx, "tcp", e.Address)
}

func (e Endpoint) InspectHost(ctx context.Context, route RouteDial) (string, error) {
	key, err := e.InspectHostKey(ctx, route)
	return key.Fingerprint, err
}

type HostKeyInfo struct {
	Fingerprint string
	Type        string
}

func (e Endpoint) InspectHostKey(ctx context.Context, route RouteDial) (HostKeyInfo, error) {
	if err := e.validateAddress(); err != nil {
		return HostKeyInfo{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	raw, err := e.open(ctx, route)
	if err != nil {
		return HostKeyInfo{}, err
	}
	defer raw.Close()
	stop := context.AfterFunc(ctx, func() { _ = raw.Close() })
	defer stop()
	var info HostKeyInfo
	inspected := errors.New("host key inspected before authentication")
	conn, _, _, err := ssh.NewClientConn(raw, e.Address, &ssh.ClientConfig{
		User: e.User,
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			info = HostKeyInfo{Fingerprint: ssh.FingerprintSHA256(key), Type: key.Type()}
			return inspected
		},
	})
	if err != nil && errors.Is(err, inspected) {
		return info, nil
	}
	if conn != nil {
		conn.Close()
	}
	if err == nil {
		err = errors.New("未读取到 SSH 主机指纹")
	}
	return HostKeyInfo{}, err
}

func (e Endpoint) DialRoute(ctx context.Context, signer ssh.Signer, route RouteDial) (net.Conn, error) {
	return (*SSHPool)(nil).DialRoute(ctx, e, signer, route)
}
func (e Endpoint) dialBridge(ctx context.Context, signer ssh.Signer, route RouteDial, relay bool) (net.Conn, error) {
	if err := e.Validate(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	client, stop, err := e.authenticate(ctx, signer, route)
	if err != nil {
		return nil, err
	}
	defer stop()
	session, err := client.NewSession()
	if err != nil {
		client.Close()
		return nil, fmt.Errorf("%w：%v", transport.ErrWorkerUnavailable, err)
	}
	stream, err := startBridge(session, e.bridgeCommand(relay), func() { _ = client.Close() })
	if err != nil {
		client.Close()
		return nil, fmt.Errorf("%w：%v", transport.ErrWorkerUnavailable, err)
	}
	if !stop() {
		client.Close()
		return nil, ctx.Err()
	}
	return stream, nil
}

func (e Endpoint) authenticate(ctx context.Context, signer ssh.Signer, route RouteDial) (*ssh.Client, func() bool, error) {
	client, stop, err := e.authenticateWith(ctx, route, ssh.PublicKeys(signer))
	if isSSHAuthenticationRejection(err) {
		return nil, nil, ErrSSHKeyRejected
	}
	return client, stop, err
}

func (e Endpoint) authenticateWith(ctx context.Context, route RouteDial, auth ssh.AuthMethod) (*ssh.Client, func() bool, error) {
	raw, err := e.open(ctx, route)
	if err != nil {
		return nil, nil, err
	}
	if tcp, ok := raw.(*net.TCPConn); ok {
		_ = tcp.SetNoDelay(true)
		_ = tcp.SetKeepAlive(true)
		_ = tcp.SetKeepAlivePeriod(15 * time.Second)
	}
	stop := context.AfterFunc(ctx, func() { _ = raw.Close() })
	conn, channels, requests, err := ssh.NewClientConn(raw, e.Address, &ssh.ClientConfig{
		User: e.User, Auth: []ssh.AuthMethod{auth}, HostKeyCallback: e.verifyHostKey,
	})
	if err != nil {
		stop()
		raw.Close()
		return nil, nil, err
	}
	return ssh.NewClient(conn, channels, requests), stop, nil
}

// DialTCP opens an SSH direct-tcpip stream on the pinned, authenticated route.
func (e Endpoint) DialTCP(ctx context.Context, signer ssh.Signer, route RouteDial, host string, port int) (net.Conn, error) {
	if err := e.Validate(); err != nil {
		return nil, err
	}
	host = strings.TrimSpace(host)
	if port < 1 || port > 65535 || host == "" || strings.HasPrefix(host, "-") ||
		strings.ContainsAny(host, "/\\@?#%\x00\r\n") ||
		strings.IndexFunc(host, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return nil, errors.New("目标地址或端口无效")
	}
	dialCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	client, stop, err := e.authenticate(dialCtx, signer, route)
	if err != nil {
		return nil, err
	}
	defer stop()
	conn, err := client.DialContext(dialCtx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		client.Close()
		return nil, err
	}
	if !stop() {
		client.Close()
		return nil, dialCtx.Err()
	}
	return &sshCallbackStream{Conn: conn, client: client}, nil
}

// ForwardAgentCallback binds only the requested loopback endpoint and opens
// SSH direct-tcpip streams on its pinned, already enrolled route.
func (e Endpoint) ForwardAgentCallback(ctx context.Context, signer ssh.Signer, route RouteDial, callback domain.LoopbackEndpoint) (*transport.LoopbackForward, error) {
	if err := e.Validate(); err != nil {
		return nil, err
	}
	return transport.ForwardLoopback(ctx, callback, func(ctx context.Context) (net.Conn, error) {
		return e.DialTCP(ctx, signer, route, callback.Host, callback.Port)
	})
}

type sshCallbackStream struct {
	net.Conn
	client *ssh.Client
}

func (s *sshCallbackStream) Close() error { return s.client.Close() }

// Bootstrap checks a pinned SSH login for its existing Shioji worker. A route
// for a known device can only connect to that identity.
func (e Endpoint) Bootstrap(ctx context.Context, signer ssh.Signer, route RouteDial) (Endpoint, transport.WorkerInfo, error) {
	if err := e.Validate(); err != nil {
		return e, transport.WorkerInfo{}, err
	}
	remote := e.WorkerSSH(signer, route)
	info, err := transport.BootstrapWithLinux(ctx, e.WorkerPath, e.StateDirectory, downloadLinuxWorker, remote.Run, nil)
	if err != nil {
		return e.legacyBootstrap(info, err)
	}
	if e.DeviceID != "" && e.DeviceID != info.DeviceID {
		return e, info, errors.New("此连接路径指向其他 Shioji 执行设备")
	}
	e.WorkerPath, e.StateDirectory, e.LinuxArch = info.Worker, info.Directory, ""
	if info.Build != nil && info.Build.OS == "linux" {
		e.LinuxArch = info.Build.Arch
	}
	if err = e.Validate(); err != nil {
		return e, info, err
	}
	if info.Legacy != nil || info.Migration != nil {
		if info.Legacy != nil && info.Legacy.DeviceID != info.DeviceID ||
			info.Migration != nil && (info.Migration.DeviceID != info.DeviceID || info.Migration.ID == "") {
			return e, info, errors.New("迁移记录不属于指定执行设备")
		}
		e.DeviceID = info.DeviceID
		return e, info, nil
	}
	client, err := protocol.Dial(ctx, func(ctx context.Context) (net.Conn, error) {
		return e.DialRoute(ctx, signer, route)
	}, info.DeviceID)
	if err != nil {
		return e.legacyBootstrap(info, err)
	}
	e.DeviceID = client.DeviceID
	info.Minor, info.Build = client.Minor, client.Worker
	client.Close()
	return e, info, nil
}

func (e Endpoint) legacyBootstrap(info transport.WorkerInfo, err error) (Endpoint, transport.WorkerInfo, error) {
	var legacy *protocol.LegacyWorkerError
	if !errors.As(err, &legacy) {
		return e, info, err
	}
	if e.DeviceID != "" && legacy.DeviceID != e.DeviceID || info.DeviceID != "" && legacy.DeviceID != info.DeviceID {
		return e, info, errors.New("此连接路径指向其他 Shioji 执行设备")
	}
	e.DeviceID, info.DeviceID = legacy.DeviceID, legacy.DeviceID
	info.Legacy = &domain.LegacyWorkerInfo{DeviceID: legacy.DeviceID, Major: legacy.Major, Minor: legacy.Minor}
	return e, info, nil
}

func (e Endpoint) WorkerSSH(signer ssh.Signer, route RouteDial) transport.RemoteWorker {
	return transport.RemoteWorker{LinuxArch: e.LinuxArch, Directory: e.StateDirectory, Worker: e.WorkerPath, Run: func(ctx context.Context, command string, input io.Reader, output, diagnostics io.Writer) (int, error) {
		if err := e.Validate(); err != nil {
			return -1, err
		}
		client, stop, err := e.authenticate(ctx, signer, route)
		if err != nil {
			return -1, err
		}
		defer stop()
		defer client.Close()
		session, err := client.NewSession()
		if err != nil {
			return -1, err
		}
		defer session.Close()
		session.Stdin, session.Stdout, session.Stderr = input, output, diagnostics
		err = session.Run(command)
		if err == nil {
			return 0, nil
		}
		var status *ssh.ExitError
		if errors.As(err, &status) {
			return status.ExitStatus(), err
		}
		return -1, err
	}}
}

type boundedStderr struct {
	buf       bytes.Buffer
	remaining int
}

func (b *boundedStderr) Write(p []byte) (int, error) {
	n := len(p)
	if len(p) > b.remaining {
		p = p[:b.remaining]
	}
	written, err := b.buf.Write(p)
	b.remaining -= written
	return n, err
}

type bridgeConn struct {
	net.Conn
	done    chan struct{}
	waitErr error
	stderr  string
}

func (b *bridgeConn) classifyErr(err error) error {
	select {
	case <-b.done:
		var exitErr *ssh.ExitError
		if b.waitErr == nil || errors.As(b.waitErr, &exitErr) {
			if b.stderr != "" {
				if b.waitErr != nil {
					return fmt.Errorf("%w：%s (%v): %w", transport.ErrWorkerUnavailable, b.stderr, b.waitErr, err)
				}
				return fmt.Errorf("%w：%s: %w", transport.ErrWorkerUnavailable, b.stderr, err)
			}
			if b.waitErr != nil {
				return fmt.Errorf("%w (%v): %w", transport.ErrWorkerUnavailable, b.waitErr, err)
			}
			return fmt.Errorf("%w: %w", transport.ErrWorkerUnavailable, err)
		}
		return fmt.Errorf("%w: %w", b.waitErr, err)
	default:
	}
	return err
}

func (b *bridgeConn) Read(p []byte) (int, error) {
	n, err := b.Conn.Read(p)
	if err != nil {
		err = b.classifyErr(err)
	}
	return n, err
}

func (b *bridgeConn) Write(p []byte) (int, error) {
	n, err := b.Conn.Write(p)
	if err != nil {
		err = b.classifyErr(err)
	}
	return n, err
}

const bridgePipeBufferSize = 64 * 1024

type pipeAddr struct{}

func (pipeAddr) Network() string { return "pipe" }
func (pipeAddr) String() string  { return "pipe" }

type pipeDeadline struct {
	mu     sync.Mutex
	timer  *time.Timer
	cancel chan struct{}
}

func makePipeDeadline() pipeDeadline {
	return pipeDeadline{cancel: make(chan struct{})}
}

func (d *pipeDeadline) set(t time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.timer != nil && !d.timer.Stop() {
		<-d.cancel
	}
	d.timer = nil
	closed := isClosedChan(d.cancel)
	if t.IsZero() {
		if closed {
			d.cancel = make(chan struct{})
		}
		return
	}
	if dur := time.Until(t); dur > 0 {
		if closed {
			d.cancel = make(chan struct{})
		}
		d.timer = time.AfterFunc(dur, func() {
			close(d.cancel)
		})
		return
	}
	if !closed {
		close(d.cancel)
	}
}

func (d *pipeDeadline) wait() chan struct{} {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.cancel
}

func isClosedChan(c <-chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}

type pipeRing struct {
	mu      sync.Mutex
	buf     []byte
	r, n    int
	closed  bool
	readCh  chan struct{}
	writeCh chan struct{}
}

func newPipeRing(size int) *pipeRing {
	return &pipeRing{
		buf:     make([]byte, size),
		readCh:  make(chan struct{}, 1),
		writeCh: make(chan struct{}, 1),
	}
}

func notifyChan(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func (r *pipeRing) close() {
	r.mu.Lock()
	r.closed = true
	r.mu.Unlock()
	notifyChan(r.readCh)
	notifyChan(r.writeCh)
}

func (r *pipeRing) readInto(p []byte) (int, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.n == 0 {
		return 0, r.closed
	}
	toRead := min(len(p), r.n)
	first := min(toRead, len(r.buf)-r.r)
	copy(p[:first], r.buf[r.r:r.r+first])
	if toRead > first {
		copy(p[first:toRead], r.buf[:toRead-first])
	}
	r.r = (r.r + toRead) % len(r.buf)
	r.n -= toRead
	notifyChan(r.writeCh)
	return toRead, false
}

func (r *pipeRing) writeFrom(p []byte) (int, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return 0, true
	}
	free := len(r.buf) - r.n
	if free == 0 {
		return 0, false
	}
	toWrite := min(len(p), free)
	w := (r.r + r.n) % len(r.buf)
	first := min(toWrite, len(r.buf)-w)
	copy(r.buf[w:w+first], p[:first])
	if toWrite > first {
		copy(r.buf[:toWrite-first], p[first:toWrite])
	}
	r.n += toWrite
	notifyChan(r.readCh)
	return toWrite, false
}

type bufferedPipeConn struct {
	in            *pipeRing
	out           *pipeRing
	localDone     chan struct{}
	remoteDone    chan struct{}
	once          sync.Once
	readDeadline  pipeDeadline
	writeDeadline pipeDeadline
}

func newBufferedBridgePipe(bufSize int) (net.Conn, net.Conn) {
	ab := newPipeRing(bufSize)
	ba := newPipeRing(bufSize)
	done1 := make(chan struct{})
	done2 := make(chan struct{})
	c1 := &bufferedPipeConn{
		in:            ba,
		out:           ab,
		localDone:     done1,
		remoteDone:    done2,
		readDeadline:  makePipeDeadline(),
		writeDeadline: makePipeDeadline(),
	}
	c2 := &bufferedPipeConn{
		in:            ab,
		out:           ba,
		localDone:     done2,
		remoteDone:    done1,
		readDeadline:  makePipeDeadline(),
		writeDeadline: makePipeDeadline(),
	}
	return c1, c2
}

func (c *bufferedPipeConn) Read(p []byte) (int, error) {
	if isClosedChan(c.localDone) {
		return 0, io.ErrClosedPipe
	}
	if isClosedChan(c.readDeadline.wait()) {
		return 0, os.ErrDeadlineExceeded
	}
	if len(p) == 0 {
		return 0, nil
	}
	for {
		n, eof := c.in.readInto(p)
		if n > 0 {
			return n, nil
		}
		if eof {
			if isClosedChan(c.localDone) {
				return 0, io.ErrClosedPipe
			}
			return 0, io.EOF
		}
		select {
		case <-c.localDone:
			return 0, io.ErrClosedPipe
		case <-c.readDeadline.wait():
			return 0, os.ErrDeadlineExceeded
		case <-c.in.readCh:
		}
	}
}

func (c *bufferedPipeConn) Write(p []byte) (int, error) {
	if isClosedChan(c.localDone) || isClosedChan(c.remoteDone) {
		return 0, io.ErrClosedPipe
	}
	if isClosedChan(c.writeDeadline.wait()) {
		return 0, os.ErrDeadlineExceeded
	}
	written := 0
	for written < len(p) {
		n, closed := c.out.writeFrom(p[written:])
		written += n
		if written == len(p) {
			return written, nil
		}
		if closed {
			return written, io.ErrClosedPipe
		}
		select {
		case <-c.localDone:
			return written, io.ErrClosedPipe
		case <-c.remoteDone:
			return written, io.ErrClosedPipe
		case <-c.writeDeadline.wait():
			return written, os.ErrDeadlineExceeded
		case <-c.out.writeCh:
		}
	}
	return written, nil
}

func (c *bufferedPipeConn) Close() error {
	c.once.Do(func() {
		close(c.localDone)
		c.out.close()
		c.in.close()
	})
	return nil
}

func (c *bufferedPipeConn) LocalAddr() net.Addr                { return pipeAddr{} }
func (c *bufferedPipeConn) RemoteAddr() net.Addr               { return pipeAddr{} }
func (c *bufferedPipeConn) SetReadDeadline(t time.Time) error  { c.readDeadline.set(t); return nil }
func (c *bufferedPipeConn) SetWriteDeadline(t time.Time) error { c.writeDeadline.set(t); return nil }
func (c *bufferedPipeConn) SetDeadline(t time.Time) error {
	c.readDeadline.set(t)
	c.writeDeadline.set(t)
	return nil
}

func startBridge(session *ssh.Session, command string, onClose func()) (net.Conn, error) {
	stdin, err := session.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := session.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr := &boundedStderr{remaining: 4096}
	session.Stderr = stderr
	if err := session.Start(command); err != nil {
		return nil, err
	}
	local, remote := newBufferedBridgePipe(bridgePipeBufferSize)
	conn := &bridgeConn{Conn: local, done: make(chan struct{})}
	var closeOnce sync.Once
	finish := func() {
		closeOnce.Do(func() {
			if onClose != nil {
				onClose()
			}
		})
	}
	go func() {
		_, _ = io.Copy(stdin, remote)
		_ = stdin.Close()
		_ = session.Close()
	}()
	go func() {
		_, _ = io.Copy(remote, stdout)
		conn.waitErr = session.Wait()
		conn.stderr = strings.TrimSpace(stderr.buf.String())
		close(conn.done)
		remote.Close()
		_ = session.Close()
		finish()
	}()
	return conn, nil
}
