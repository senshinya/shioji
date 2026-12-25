// Package protocol implements the versioned Shioji worker byte-stream protocol.
package protocol

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"shioji/internal/perf"
	"sync"
	"time"

	"shioji/internal/domain"
)

// Major 2 requires clients to understand authoritative history replacement.
const Major = 2

// Minor 21 adds system-owned API setup and public connection summaries.
// Minor 20 adds explicit loopback callback metadata for remote browser authorization.
// Minor 22 adds owning-device tool service discovery and authorization.
// Minor 23 adds device-owned directory browsing before workspace creation.
// Minor 24 adds revision-checked native tool service configuration writes.
// Minor 25 adds scope-aware owning-device Skill inventory, content and enablement.
// Minor 26 adds read-only workspace and existing-session tool inspection.
// Minor 27 adds independent session work observations and read-only details.
// Minor 28 adds durable directed child input and receipt inspection.
// Minor 29 adds durable, explicitly separate context maintenance commands.
// Minor 30 persists user-side command records alongside context maintenance.
// Minor 31 adds device-owned storage measurement and bounded disposable cleanup.
// Minor 32 adds scoped source history discovery, preview and durable import.
// Minor 34 adds read-only device latency probing without waking runtime work.
// Minor 35 adds session-scoped read-only file link resolution and chunks.
// Minor 36 adds bounded display history, prompt indexes and scoped search.
// Minor 37 adds user-message rounds and coherent byte-chunked read windows.
// Minor 38 adds device-owned load telemetry and revision-checked idle-sleep control.
// Minor 39 adds worker-owned reply completion acknowledgements and snapshot time.
// Minor 40 adds device-owned archive policy and permanent archive deletion.
// Minor 41 adds round-based, snapshot-coherent child-agent history paging.
// WorkerBuild.Maintenance advertises durable maintenance independently of minor.
// Minor 42 separates complete conversation imports from bounded previews and
// adds explicit, revision-checked completion of legacy partial imports.
// Minor 43 adds explicit force-close previews and independent device recovery.
// Minor 44 adds explicit normal retirement and forced archive deletion.
// Minor 45 adds durable session runtime reload without submitting input.
// Minor 46 adds scoped Hook management and durable definition-bound receipts.
// Minor 47 adds immutable binary uploads used as owning-device path inputs.
// Minor 48 delegates background unregister to the independent supervisor.
// Minor 49 adds atomic Hook approval of multiple reviewed definitions.
// Minor 50 adds device-owned schedules and durable run receipts.
// Minor 51 adds owning-worker goals and durable goal control receipts.
// Minor 52 adds coherent paged snapshots and a terminal receipt for unreceived input.
// Minor 53 adds bounded catalog projections and batched operation lookup.
// Minor 54 adds replies to nonblocking questions in the transcript.
// Minor 55 supports a durable receipt before preparing a new session.
// Minor 58 includes the mobile worker's Agent settings and checkout confirmation.
// Minor 59 permits confirmation of an observed checkout during an active turn.
// Minor 60 accepts one-time browser authorization responses on their owning worker.
// Minor 61 applies live session permission changes on the owning worker.
// Minor 62 creates isolated device-owned Agent profiles.
// Minor 65 adds read-only owning-device Agent quota queries and push snapshots.
// Minor 66 adds worker-proxied interactive PTY terminal streams.
// Minor 67 adds mid-session cross-Agent switching with bounded context handoff and history tools.
// Minor 68 adds AI title regeneration, read-only workspace file browsing, same-device session references,
// ephemeral read-only side-chat (/btw), idle session workspace migration, and worktree automation.
// Minor 69 adds backward-compatible optional Zstd wire compression, server-push event streaming,
// and binary attachment/file streaming with resume and workspace-scoped deduplication.
// Minor 70 adds model context window discovery and per-(Profile, Model) context window overrides.
// Minor 71 adds multi-agent orchestration (session lineage, delegation watches, built-in team Skills,
// Agent Profile system prompt & usage notes, peer orchestration policy, and same-repo worktree merge/discard).
// Minor 72 adds device Agent Profile deletion (runtime.profile.delete) and
// harness-independent device Team Skills management (runtime.skills.* with empty harnessId).
// Minor 73 adds owning-device Artideck integration (artideck.status, artideck.list,
// artideck.hub.ensure, artideck.install, artideck.config, artideck.preview.open).
// Minor 74 adds session-scoped single-artifact Artideck card hydration (artideck.card).
// Minor 75 adds explicit system Profile lifecycle (runtime.profile.add_system,
// read-only runtime.profile.probe_system, deleting system Profiles via
// runtime.profile.delete, and disabling silent background system Profile auto-addition).
// Minor 76 adds scoped HTML preview resources and bounded file streams.
// Minor 77 adds opt-in background context compaction per session.
// Minor 78 adds revocable session-wide approval of permission requests.
// Minor 79 supports a request-scoped deny-and-stop decision.
// Minor 80 allows each queued message to select its own handoff target.
// Minor 81 adds explicit, single-file opening outside the session roots.
// Minor 82 supports device plugins and plugin-backed API setup.
// Minor 83 adds scoped reads of immutable presentation data.
// Minor 84 adds optional, source-bound native presentation feedback.
// Minor 85 adds custom Profile editing and executable selection on the owning device.
// Minor 86 supports exclusive creation and path checks for team playbooks.
const Minor = 86
const TeamSkillCreateMinor = 86
const ProfileEditMinor = 85
const PresentationFeedbackMinor = 84
const PresentationMinor = 83
const PluginMinor = 82
const QueuedHarnessSwitchMinor = 80

const CatalogMinor = 53
const SubmissionReceiptMinor = 55

// Earlier mobile workers support both settings at 56. Desktop 54 and 55 did
// not include either endpoint, so a minor alone cannot identify those builds.
const RuntimeAgentSelectionMinor = 56
const RuntimeSettingsMinor = 56
const GitConfirmationMinor = 56
const QuestionReplyMinor = 57
const ActiveGitConfirmationMinor = 59
const SignInManualCodeMinor = 60
const LivePermissionMinor = 61
const AgentProfileMinor = 62
const TitleRegenerateMinor = 68
const WorkspaceFilesMinor = 68
const SessionReferenceMinor = 68
const SideChatMinor = 68
const SessionMigrationMinor = 68
const WorktreeAutomationMinor = 68
const CustomAgentProfileMinor = 63
const ProfileEffortsMinor = 64
const QuotaMinor = 65
const TerminalStreamMinor = 66
const SessionHarnessSwitchMinor = 67
const ProfileContextWindowMinor = 70
const OrchestrationMinor = 71
const ProfileDeleteMinor = 72
const DeviceTeamSkillsMinor = 72
const ArtideckMinor = 73
const ArtideckCardMinor = 74
const SystemProfileLifecycleMinor = 75

type ArtideckStatusQuery struct {
	Quick bool `json:"quick,omitempty"`
}

type ArtideckStatus struct {
	Installed        bool                    `json:"installed"`
	CLIPath          string                  `json:"cliPath,omitempty"`
	CLIVersion       string                  `json:"cliVersion,omitempty"`
	NodeVersion      string                  `json:"nodeVersion,omitempty"`
	NodeOK           bool                    `json:"nodeOk"`
	HubRunning       bool                    `json:"hubRunning"`
	HubPort          int                     `json:"hubPort,omitempty"`
	HubPID           int                     `json:"hubPid,omitempty"`
	HubVersion       string                  `json:"hubVersion,omitempty"`
	HubHost          string                  `json:"hubHost,omitempty"`
	HubURLHost       string                  `json:"hubUrlHost,omitempty"`
	CloudOrigin      string                  `json:"cloudOrigin,omitempty"`
	AgentBrowser     bool                    `json:"agentBrowser"`
	AutoPublish      bool                    `json:"autoPublish"`
	HookHarnesses    []string                `json:"hookHarnesses,omitempty"`
	CallbacksChecked bool                    `json:"callbacksChecked,omitempty"`
	CallbackPending  []string                `json:"callbackPending,omitempty"`
	InstallTargets   []ArtideckInstallTarget `json:"installTargets"`
	Error            string                  `json:"error,omitempty"`
}

type ArtideckInstallTarget struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type ArtideckHubInput struct {
	WorkspaceID string `json:"workspaceId,omitempty"`
	SessionID   string `json:"sessionId,omitempty"`
	ProjectDir  string `json:"projectDir,omitempty"`
	Artifact    string `json:"artifact,omitempty"`
	Restart     bool   `json:"restart,omitempty"`
}

type ArtideckHubResult struct {
	Port         int    `json:"port"`                   // Worker loopback port for clients, including older clients.
	ListenerPort int    `json:"listenerPort,omitempty"` // Original Hub port for links and status.
	Key          string `json:"key"`
	Version      string `json:"version,omitempty"`
	Path         string `json:"path,omitempty"`
	ArtifactID   string `json:"artifactId,omitempty"`
	HubHost      string `json:"hubHost,omitempty"`
	HubURLHost   string `json:"hubUrlHost,omitempty"`
	CloudOrigin  string `json:"cloudOrigin,omitempty"`
}

type ArtideckListQuery struct {
	WorkspaceID string `json:"workspaceId,omitempty"`
	SessionID   string `json:"sessionId,omitempty"`
	ProjectDir  string `json:"projectDir,omitempty"`
	Limit       int    `json:"limit,omitempty"`
}

type ArtideckModule struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Count       int    `json:"count"`
}

type ArtideckPageRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type ArtideckArtifact struct {
	Artifact       string            `json:"artifact"`
	Type           string            `json:"type"`
	Slug           string            `json:"slug"`
	ArtifactID     string            `json:"artifactId,omitempty"`
	Title          string            `json:"title"`
	Summary        string            `json:"summary,omitempty"`
	Path           string            `json:"path,omitempty"`
	Modules        []string          `json:"modules,omitempty"`
	Pages          []ArtideckPageRef `json:"pages,omitempty"`
	BoardCount     int               `json:"boardCount,omitempty"`
	PreviewJPEG    string            `json:"previewJpeg,omitempty"`
	ModifiedAt     string            `json:"modifiedAt,omitempty"`
	UnreadComments int               `json:"unreadComments,omitempty"`
	PendingChoices int               `json:"pendingChoices,omitempty"`
	PendingAsks    int               `json:"pendingAsks,omitempty"`
	PendingVerify  int               `json:"pendingVerify,omitempty"`
	CheckState     string            `json:"checkState,omitempty"`
}

type ArtideckListResult struct {
	ProjectDir string             `json:"projectDir,omitempty"`
	HubRunning bool               `json:"hubRunning"`
	HubPort    int                `json:"hubPort,omitempty"`
	Items      []ArtideckArtifact `json:"items"`
	Modules    []ArtideckModule   `json:"modules,omitempty"`
	Truncated  bool               `json:"truncated,omitempty"`
}

type ArtideckInstallInput struct {
	Mode      string   `json:"mode,omitempty"`
	Harnesses []string `json:"harnesses,omitempty"`
	Update    bool     `json:"update,omitempty"`
}

type ArtideckInstallResult struct {
	Status  ArtideckStatus `json:"status"`
	Command string         `json:"command,omitempty"`
	Log     string         `json:"log,omitempty"`
	Error   string         `json:"error,omitempty"`
	Warning string         `json:"warning,omitempty"`
}

type ArtideckConfigInput struct {
	AutoPublish *bool `json:"autoPublish,omitempty"`
}

type ArtideckPreviewInput struct {
	WorkspaceID string `json:"workspaceId,omitempty"`
	SessionID   string `json:"sessionId,omitempty"`
	ProjectDir  string `json:"projectDir,omitempty"`
	URL         string `json:"url"`
	ID          string `json:"id,omitempty"`
}

type ArtideckPreviewResult struct {
	ID           string `json:"id"`
	Port         int    `json:"port"`                   // Worker loopback port for clients, including older clients.
	ListenerPort int    `json:"listenerPort,omitempty"` // Original Hub port for links and status.
	Key          string `json:"key"`
	Path         string `json:"path"`
	URL          string `json:"url,omitempty"`
}

type ArtideckThumbQuery struct {
	WorkspaceID string `json:"workspaceId,omitempty"`
	SessionID   string `json:"sessionId,omitempty"`
	ProjectDir  string `json:"projectDir,omitempty"`
	Artifact    string `json:"artifact,omitempty"`
	Path        string `json:"path,omitempty"`
}

type ArtideckThumbResult struct {
	Path      string `json:"path,omitempty"`
	LightJPEG string `json:"lightJpeg,omitempty"`
	DarkJPEG  string `json:"darkJpeg,omitempty"`
}

type ArtideckCardQuery struct {
	WorkspaceID    string `json:"workspaceId,omitempty"`
	SessionID      string `json:"sessionId,omitempty"`
	ProjectDir     string `json:"projectDir,omitempty"`
	Artifact       string `json:"artifact,omitempty"`
	Path           string `json:"path,omitempty"`
	Theme          string `json:"theme,omitempty"` // "light" or "dark"
	IncludePreview bool   `json:"includePreview,omitempty"`
}

type ArtideckCardResult struct {
	Path        string            `json:"path,omitempty"`
	Meta        *ArtideckArtifact `json:"meta,omitempty"`
	PreviewJPEG string            `json:"previewJpeg,omitempty"`
	Theme       string            `json:"theme,omitempty"` // "light" or "dark"
}

type ProfileDeleteInput struct {
	ID string `json:"id"`
}

type SystemProfileInput struct {
	HarnessID string `json:"harnessId"`
}

type QuotaQuery struct {
	HarnessID string `json:"harnessId"`
	Force     bool   `json:"force,omitempty"`
}

type QuotaResult struct {
	Snapshot        *domain.QuotaSnapshot `json:"snapshot,omitempty"`
	Error           string                `json:"error,omitempty"`
	RetryAfterSecs  int                   `json:"retryAfterSecs,omitempty"`
	Unsupported     bool                  `json:"unsupported,omitempty"`
	AuthUnavailable bool                  `json:"authUnavailable,omitempty"`
}

// Nil selects automatic discovery. An explicit empty list hides effort.
type ProfileEffortInput struct {
	ID       string    `json:"id"`
	Model    string    `json:"model"`
	Previous *[]string `json:"previous"`
	Efforts  *[]string `json:"efforts"`
}

// Nil selects automatic discovery or runtime default.
type ProfileContextWindowInput struct {
	ID            string `json:"id"`
	Model         string `json:"model"`
	Previous      *int64 `json:"previous"`
	ContextWindow *int64 `json:"contextWindow"`
}

type ProfileIconInput struct {
	ID       string `json:"id"`
	Previous string `json:"previous"`
	Icon     string `json:"icon"`
}

type ProfileModelInput struct {
	HarnessID string                  `json:"harnessId"`
	API       domain.APIConfiguration `json:"api"`
}

// Structured questions identify support on desktop 54 and 55. The mobile
// branch first acquired them at 57.
func SupportsQuestionReply(minor int) bool {
	return minor == 54 || minor == 55 || minor >= QuestionReplyMinor
}

const RecoveryMinor = 52

const GoalMinor = 51

const SessionReloadMinor = 45
const HookBatchMinor = 49
const ScheduleMinor = 50

type BackgroundStopInput struct {
	ID string `json:"id"`
}

const MaxFrame = 1 << 20

type Frame struct {
	TCPStreamVersion        int                 `json:"tcpStreamVersion,omitempty"`
	TerminalStreamVersion   int                 `json:"terminalStreamVersion,omitempty"`
	EventStreamVersion      int                 `json:"eventStreamVersion,omitempty"`
	AttachmentStreamVersion int                 `json:"attachmentStreamVersion,omitempty"`
	Compress                string              `json:"compress,omitempty"`
	Worker                  *domain.WorkerBuild `json:"worker,omitempty"`
	Type                    string              `json:"type"`
	Major                   int                 `json:"major,omitempty"`
	Minor                   int                 `json:"minor,omitempty"`
	Nonce                   string              `json:"nonce,omitempty"`
	DeviceID                string              `json:"deviceId,omitempty"`
	Generation              string              `json:"generation,omitempty"`
	Epoch                   string              `json:"epoch,omitempty"`
	ID                      string              `json:"id,omitempty"`
	Method                  string              `json:"method,omitempty"`
	Body                    json.RawMessage     `json:"body,omitempty"`
	ErrorCode               string              `json:"errorCode,omitempty"`
	Error                   string              `json:"error,omitempty"`
}
type Codec struct {
	br   *bufio.Reader
	w    io.Writer
	zstd bool
}

func NewCodec(r io.Reader, w io.Writer) *Codec {
	return &Codec{br: bufio.NewReaderSize(r, 32<<10), w: w}
}

// EnableZstd activates optional per-frame Zstd wire compression after handshake negotiation.
func (c *Codec) EnableZstd() { c.zstd = true }

// ZstdEnabled reports whether Zstd wire compression is active on this codec.
func (c *Codec) ZstdEnabled() bool { return c.zstd }

type prefixConn struct {
	net.Conn
	r io.Reader
}

func (p *prefixConn) Read(b []byte) (int, error) { return p.r.Read(b) }

type prefixHalfCloseConn struct {
	*prefixConn
	closeWrite func() error
}

func (p *prefixHalfCloseConn) CloseWrite() error { return p.closeWrite() }

// UnwrapConn returns conn with any unread bytes buffered inside Codec preserved
// at the front. Used when upgrading a connection to a raw binary stream.
func (c *Codec) UnwrapConn(conn net.Conn) net.Conn {
	if c == nil || c.br == nil {
		return conn
	}
	n := c.br.Buffered()
	if n == 0 {
		return conn
	}
	rem := make([]byte, n)
	_, _ = io.ReadFull(c.br, rem)
	pc := &prefixConn{Conn: conn, r: io.MultiReader(bytes.NewReader(rem), conn)}
	if hc, ok := conn.(interface{ CloseWrite() error }); ok {
		return &prefixHalfCloseConn{prefixConn: pc, closeWrite: hc.CloseWrite}
	}
	return pc
}

func (c *Codec) Read(f *Frame) error {
	var head [4]byte
	if _, err := io.ReadFull(c.br, head[:]); err != nil {
		return err
	}
	raw := binary.BigEndian.Uint32(head[:])
	compressed := (raw & frameFlagZstd) != 0
	n := raw &^ frameFlagZstd
	if compressed && !c.zstd {
		return fmt.Errorf("invalid frame length %d", raw)
	}
	if n == 0 || n > MaxFrame {
		return fmt.Errorf("invalid frame length %d", n)
	}
	bp := getFrameBuf(int(n))
	defer putFrameBuf(bp)
	b := (*bp)[:n]
	if _, err := io.ReadFull(c.br, b); err != nil {
		return err
	}
	payload := b
	if compressed {
		var err error
		payload, err = decompressZstdPayload(b, zstdMaxUnpacked)
		if err != nil {
			return err
		}
	}
	if err := json.Unmarshal(payload, f); err != nil {
		return err
	}
	if f.Type == "" {
		return errors.New("missing frame type")
	}
	return nil
}
func (c *Codec) Write(f Frame) error {
	b, err := json.Marshal(f)
	if err != nil {
		return err
	}
	payload := b
	var headerFlag uint32
	if c.zstd {
		if len(b) > zstdMaxUnpacked {
			return errors.New("frame exceeds 4 MiB")
		}
		compBuf := getFrameBuf(len(b))
		defer putFrameBuf(compBuf)
		if compressed, ok := compressZstdPayload(b, *compBuf); ok {
			payload = compressed
			headerFlag = frameFlagZstd
		}
	}
	if len(payload) > MaxFrame {
		return errors.New("frame exceeds 1 MiB")
	}
	frameBuf := getFrameBuf(4 + len(payload))
	defer putFrameBuf(frameBuf)
	frame := (*frameBuf)[:4+len(payload)]
	binary.BigEndian.PutUint32(frame[:4], headerFlag|uint32(len(payload)))
	copy(frame[4:], payload)
	return writeAll(c.w, frame)
}
func writeAll(w io.Writer, b []byte) error {
	for len(b) > 0 {
		n, err := w.Write(b)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		b = b[n:]
	}
	return nil
}

type Client struct {
	TCPStreamVersion        int
	TerminalStreamVersion   int
	EventStreamVersion      int
	AttachmentStreamVersion int
	Compress                string
	Worker                  *domain.WorkerBuild
	mu                      sync.Mutex
	conn                    net.Conn
	codec                   *Codec
	DeviceID, Epoch         string
	Generation              string
	Minor                   int
}

// LegacyWorkerError identifies an authenticated endpoint which predates the
// current protocol. Its diagnostic probe never sends execution or update commands.
type LegacyWorkerError struct {
	Major, Minor int
	DeviceID     string
}

func (e *LegacyWorkerError) Error() string {
	return fmt.Sprintf("设备执行服务版本过旧（协议 %d.%d），无法安全自动更新。请先停止旧版服务，再重试连接", e.Major, e.Minor)
}

// Dial owns failed connections. A v1 probe after a closed handshake is diagnostic
// only: it cannot turn an incompatible worker into an executable client.
func Dial(ctx context.Context, dial func(context.Context) (net.Conn, error), target string) (*Client, error) {
	conn, err := dial(ctx)
	if err != nil {
		return nil, err
	}
	started := time.Now()
	client, err := Connect(ctx, conn, target)
	perf.Since("worker.handshake", started, err)
	if err == nil {
		return client, nil
	}
	conn.Close()
	if errors.Is(err, io.EOF) && ctx.Err() == nil {
		if old, probeErr := dial(ctx); probeErr == nil {
			defer old.Close()
			reset := deadline(ctx, old)
			defer reset()
			codec, nonce := NewCodec(old, old), domain.NewID()
			if codec.Write(Frame{Type: "hello", Major: 1, Nonce: nonce, DeviceID: target}) == nil {
				var welcome Frame
				if codec.Read(&welcome) == nil && welcome.Type == "welcome" && welcome.Major == 1 && welcome.Nonce == nonce && welcome.DeviceID != "" && welcome.Epoch != "" {
					if target != "" && welcome.DeviceID != target {
						return nil, errors.New("设备身份与已保存记录不一致")
					}
					return nil, &LegacyWorkerError{Major: welcome.Major, Minor: welcome.Minor, DeviceID: welcome.DeviceID}
				}
			}
		}
	}
	return nil, fmt.Errorf("执行服务连接或握手失败：%w", err)
}

func Connect(ctx context.Context, conn net.Conn, target string) (*Client, error) {
	client := &Client{conn: conn, codec: NewCodec(conn, conn)}
	reset := deadline(ctx, conn)
	defer reset()
	nonce := domain.NewID()
	if err := client.codec.Write(Frame{Type: "hello", Major: Major, Nonce: nonce, DeviceID: target, Compress: CompressZstd}); err != nil {
		return nil, err
	}
	var f Frame
	if err := client.codec.Read(&f); err != nil {
		return nil, err
	}
	if f.Type == "error" && f.Nonce == nonce {
		switch f.ErrorCode {
		case "relayWorker":
			return nil, errors.New("目标设备执行服务未响应")
		case "relayAuth":
			return nil, errors.New("请在中转设备上重新登录")
		case "relayUnavailable":
			return nil, errors.New("中转设备无法连接目标设备")
		}
	}
	if f.Type != "welcome" || f.Major != Major || f.Nonce != nonce || f.DeviceID == "" || f.Epoch == "" {
		return nil, errors.New("incompatible or invalid worker handshake")
	}
	if target != "" && target != f.DeviceID {
		return nil, errors.New("worker device identity changed")
	}
	client.DeviceID = f.DeviceID
	client.Epoch = f.Epoch
	client.Generation = f.Generation
	client.Minor = f.Minor
	client.TCPStreamVersion = f.TCPStreamVersion
	client.TerminalStreamVersion = f.TerminalStreamVersion
	client.EventStreamVersion = f.EventStreamVersion
	client.AttachmentStreamVersion = f.AttachmentStreamVersion
	client.Compress = f.Compress
	client.Worker = f.Worker
	if f.Compress == CompressZstd {
		client.codec.EnableZstd()
	}
	return client, nil
}
func (c *Client) Close() error { return c.conn.Close() }
func deadline(ctx context.Context, c net.Conn) func() {
	d, ok := ctx.Deadline()
	if !ok {
		d = time.Now().Add(15 * time.Second)
	}
	c.SetDeadline(d)
	interrupted := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		c.SetDeadline(time.Now())
		close(interrupted)
	})
	return func() {
		// A callback already running must finish before the next RPC or
		// stream read installs its deadline on this connection.
		if !stop() {
			<-interrupted
		}
		c.SetDeadline(time.Time{})
	}
}
func (c *Client) Call(ctx context.Context, method string, in, out any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	reset := deadline(ctx, c.conn)
	defer reset()
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	id := domain.NewID()
	if err = c.codec.Write(Frame{Type: "command", ID: id, Method: method, DeviceID: c.DeviceID, Epoch: c.Epoch, Body: b}); err != nil {
		return err
	}
	if perf.Enabled && method == "session.history" {
		started := time.Now()
		_, peekErr := c.codec.br.Peek(1)
		perf.Since("history.first_byte", started, peekErr)
	}
	var f Frame
	if err = c.codec.Read(&f); err != nil {
		return err
	}
	if f.ID != id || f.DeviceID != c.DeviceID || f.Epoch != c.Epoch {
		return errors.New("response identity mismatch")
	}
	if f.Error != "" {
		return &RemoteError{Code: f.ErrorCode, Message: f.Error}
	}
	if f.Type != "result" {
		return errors.New("unexpected response")
	}
	if out != nil {
		return json.Unmarshal(f.Body, out)
	}
	return nil
}

// Welcome verifies a fresh connection. Authorization of the underlying transport precedes this.
// WelcomeOptions declares optional stream handlers implemented by the server.
// Only servers that dispatch those methods should advertise them so clients
// cleanly fall back to legacy RPCs against older workers or minimal peers.
type WelcomeOptions struct {
	EventStreamVersion      int
	AttachmentStreamVersion int
}

func Welcome(conn net.Conn, deviceID string, build ...domain.WorkerBuild) (*Codec, string, error) {
	return welcome(conn, deviceID, "", build, WelcomeOptions{})
}

// WelcomeWorker carries the worker's journal generation independently of the
// command connection epoch. Older peers can continue to verify it by snapshot.
func WelcomeWorker(conn net.Conn, deviceID, generation string, build domain.WorkerBuild) (*Codec, string, error) {
	return welcome(conn, deviceID, generation, []domain.WorkerBuild{build}, WelcomeOptions{})
}

// WelcomeWorkerWithOptions performs the worker handshake while advertising
// optional streaming capabilities implemented by the server.
func WelcomeWorkerWithOptions(conn net.Conn, deviceID, generation string, build domain.WorkerBuild, opts WelcomeOptions) (*Codec, string, error) {
	return welcome(conn, deviceID, generation, []domain.WorkerBuild{build}, opts)
}

func welcome(conn net.Conn, deviceID, generation string, build []domain.WorkerBuild, opts WelcomeOptions) (*Codec, string, error) {
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	defer conn.SetDeadline(time.Time{})
	c := NewCodec(conn, conn)
	var hello Frame
	if err := c.Read(&hello); err != nil {
		return nil, "", err
	}
	if hello.Type != "hello" || hello.Major != Major || hello.Nonce == "" || (hello.DeviceID != "" && hello.DeviceID != deviceID) {
		return nil, "", errors.New("handshake rejected")
	}
	epoch := domain.NewID()
	welcome := Frame{
		TCPStreamVersion:        TCPStreamVersion,
		TerminalStreamVersion:   TerminalStreamVersion,
		EventStreamVersion:      opts.EventStreamVersion,
		AttachmentStreamVersion: opts.AttachmentStreamVersion,
		Type:                    "welcome",
		Major:                   Major,
		Minor:                   Minor,
		Nonce:                   hello.Nonce,
		DeviceID:                deviceID,
		Epoch:                   epoch,
		Generation:              generation,
	}
	if hello.Compress == CompressZstd {
		welcome.Compress = CompressZstd
	}
	if len(build) > 0 {
		welcome.Worker = &build[0]
	}
	err := c.Write(welcome)
	if err == nil && welcome.Compress == CompressZstd {
		c.EnableZstd()
	}
	return c, epoch, err
}

// ReadinessQuery scopes live runtime profiles to the client's two visible sessions.
type ReadinessQuery struct {
	StatusOnly      bool     `json:"statusOnly,omitempty"`
	PriorityHarness string   `json:"priorityHarness,omitempty"`
	RefreshModels   string   `json:"refreshModels,omitempty"`
	SessionIDs      []string `json:"sessionIds,omitempty"`
}

type OperationQuery struct {
	ID             string `json:"id"`
	SealGeneration string `json:"sealGeneration,omitempty"`
}

type OperationBatchQuery struct {
	Operations []OperationQuery `json:"operations"`
}

type CompletionReadInput struct {
	SessionID    string `json:"sessionId"`
	CompletionID string `json:"completionId"`
}

type WorkerMaintenanceQuery struct {
	DeviceID string `json:"deviceId"`
	ID       string `json:"id,omitempty"`
}

type ProfileEditInput struct {
	ID           string              `json:"id"`
	Previous     domain.AgentProfile `json:"previous"`
	Name         string              `json:"name"`
	Executable   string              `json:"executable"`
	UsageNotes   string              `json:"usageNotes,omitempty"`
	SystemPrompt string              `json:"systemPrompt,omitempty"`
}

type DirectoryQuery struct {
	Executables bool   `json:"executables,omitempty"`
	Path        string `json:"path"`
	Offset      int    `json:"offset,omitempty"`
	Hidden      bool   `json:"hidden,omitempty"`
}

// Empty Executable restores automatic discovery on the owning device.
type RuntimeConfiguration struct {
	RefreshModels bool                   `json:"refreshModels,omitempty"`
	Options       *domain.RuntimeOptions `json:"options,omitempty"`
	HarnessID     string                 `json:"harnessId"`
	Executable    string                 `json:"executable"`
}

type RuntimeSettingsQuery struct {
	HarnessID string `json:"harnessId"`
	Revision  string `json:"revision,omitempty"`
	Name      string `json:"name,omitempty"`
}

// RuntimeSettings lists environment names. A private value is only returned for an explicit name and revision.
type RuntimeSettings struct {
	Options     domain.RuntimeOptions       `json:"options"`
	Support     domain.RuntimeOptionSupport `json:"support"`
	Environment []string                    `json:"environment"`
	Executable  string                      `json:"executable"`
	Override    string                      `json:"override"`
	Revision    string                      `json:"revision"`
}

type RuntimeSettingsChange struct {
	Options     domain.RuntimeOptions   `json:"options"`
	Environment []RuntimeVariableChange `json:"environment"`
	HarnessID   string                  `json:"harnessId"`
	Revision    string                  `json:"revision"`
	Executable  string                  `json:"executable"`
}

// A nil Value keeps the previous named variable's value, including on rename.
// A non-nil empty value explicitly saves an empty string.
type RuntimeVariableChange struct {
	Value        *string `json:"value,omitempty"`
	Name         string  `json:"name"`
	PreviousName string  `json:"previousName,omitempty"`
}

type RuntimePrivateValue struct {
	Value string `json:"value"`
}

// ID identifies a single explicitly started authorization. Querying an unknown
// ID must never restart it, including after worker restart or network loss.
type SignInInput struct {
	AuthorizationCode string                   `json:"authorizationCode,omitempty"`
	API               *domain.APIConfiguration `json:"api,omitempty"`
	ID                string                   `json:"id"`
	HarnessID         string                   `json:"harnessId"`
	Method            domain.SignInMethod      `json:"method,omitempty"`
	Configuration     *RuntimeConfiguration    `json:"configuration,omitempty"`
}

// DeviceAgents is the complete set selected for one owning device.
type DeviceAgents struct {
	Agents []RuntimeConfiguration `json:"agents"`
}

// RuntimeAgentSelection changes one Agent without resubmitting settings for other Agents.
type RuntimeAgentSelection struct {
	Enabled   *bool  `json:"enabled"`
	HarnessID string `json:"harnessId"`
}

type AgentSetupResult struct {
	Readiness domain.Readiness     `json:"readiness"`
	Catalog   []domain.HarnessInfo `json:"catalog"`
	Ready     bool                 `json:"ready"`
	Error     string               `json:"error,omitempty"`
}

// ToolServiceInput selects an opaque owning-harness service. ID identifies one
// explicit authorization attempt and is never used to replay a lost start.
type ToolServiceInput struct {
	Change    *domain.ToolServiceChange `json:"change,omitempty"`
	HarnessID string                    `json:"harnessId"`
	ServiceID string                    `json:"serviceId,omitempty"`
	ID        string                    `json:"id,omitempty"`
}

type ToolInspectionInput struct {
	WorkspaceID string `json:"workspaceId"`
	HarnessID   string `json:"harnessId"`
	Directory   string `json:"directory,omitempty"`
	SessionID   string `json:"sessionId,omitempty"`
}

// WorkspaceFilesQuery lists a single directory level inside an owning workspace
// or session's accepted directory (strictly read-only).
type WorkspaceFilesQuery struct {
	WorkspaceID string `json:"workspaceId"`
	SessionID   string `json:"sessionId,omitempty"`
	Path        string `json:"path,omitempty"`
	ShowHidden  bool   `json:"showHidden,omitempty"`
}

type WorkspaceFileEntry struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	IsDir     bool   `json:"isDir"`
	Size      int64  `json:"size,omitempty"`
	GitStatus string `json:"gitStatus,omitempty"`
}

type WorkspaceFilesResult struct {
	Root    string               `json:"root"`
	Path    string               `json:"path"`
	Entries []WorkspaceFileEntry `json:"entries"`
}

// WorkspaceFileReadQuery reads a bounded read-only UTF-8 preview of a file
// inside an owning workspace or session's accepted directory.
type WorkspaceFileReadQuery struct {
	WorkspaceID string `json:"workspaceId"`
	SessionID   string `json:"sessionId,omitempty"`
	Path        string `json:"path"`
}

type WorkspaceFileContent struct {
	Path      string `json:"path"`
	Name      string `json:"name"`
	MIME      string `json:"mime"`
	Size      int64  `json:"size"`
	Binary    bool   `json:"binary,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
	Content   string `json:"content,omitempty"`
}

// SessionReferenceSearchQuery searches sessions strictly owned by this device's
// worker for @-mention referencing. Cross-device sessions are never returned.
type SessionReferenceSearchQuery struct {
	WorkspaceID      string `json:"workspaceId"`
	ExcludeSessionID string `json:"excludeSessionId,omitempty"`
	Query            string `json:"query,omitempty"`
	Limit            int    `json:"limit,omitempty"`
}

type SessionReferenceCandidate struct {
	SessionID     string    `json:"sessionId"`
	WorkspaceID   string    `json:"workspaceId"`
	WorkspaceName string    `json:"workspaceName"`
	Title         string    `json:"title"`
	Status        string    `json:"status"`
	Branch        string    `json:"branch,omitempty"`
	UpdatedAt     time.Time `json:"updatedAt"`
}

type SessionReferenceSearchResult struct {
	Sessions []SessionReferenceCandidate `json:"sessions"`
}

// SideChatMessage represents one turn in an ephemeral `/btw` side-chat thread.
type SideChatMessage struct {
	Role string `json:"role"` // "user" or "assistant"
	Text string `json:"text"`
}

// SideChatAskRequest executes an ephemeral read-only side-chat query against a
// snapshot of the session's current transcript without mutating the session or
// blocking an active turn.
type SideChatAskRequest struct {
	SessionID string            `json:"sessionId"`
	Question  string            `json:"question"`
	History   []SideChatMessage `json:"history,omitempty"`
}

type SideChatAskResult struct {
	Answer      string    `json:"answer"`
	Revision    int64     `json:"revision"`
	Model       string    `json:"model,omitempty"`
	GeneratedAt time.Time `json:"generatedAt"`
}

// SessionMigrateRequest moves an idle session in-place to another workspace
// owned by the same worker, preserving SessionID and conversation history.
type SessionMigrateRequest struct {
	SessionID         string `json:"sessionId"`
	TargetWorkspaceID string `json:"targetWorkspaceId"`
	ExpectedRevision  int64  `json:"expectedRevision"`
}

// SessionExportRequest exports an idle session's portable handoff bundle for
// cross-device migration.
type SessionExportRequest struct {
	SessionID string `json:"sessionId"`
}

type SessionHandoffBundle struct {
	SourceDeviceID      string              `json:"sourceDeviceId"`
	SourceDeviceName    string              `json:"sourceDeviceName,omitempty"`
	SourceWorkspaceID   string              `json:"sourceWorkspaceId"`
	SourceWorkspaceName string              `json:"sourceWorkspaceName,omitempty"`
	SourceSessionID     string              `json:"sourceSessionId"`
	Session             domain.Session      `json:"session"`
	Turns               []domain.Turn       `json:"turns"`
	Items               []domain.Item       `json:"items"`
	Attachments         []domain.Attachment `json:"attachments,omitempty"`
	ExportedAt          time.Time           `json:"exportedAt"`
}

// SessionImportRequest creates a new session in targetWorkspaceId from a
// portable cross-device handoff bundle.
type SessionImportRequest struct {
	TargetWorkspaceID string               `json:"targetWorkspaceId"`
	TargetDeviceName  string               `json:"targetDeviceName,omitempty"`
	Bundle            SessionHandoffBundle `json:"bundle"`
}

// SessionReferenceSnapshotQuery captures an immutable bounded summary snapshot
// of a same-device session as a SessionReferenceResource attachment.
type SessionReferenceSnapshotQuery struct {
	WorkspaceID     string `json:"workspaceId"`
	TargetSessionID string `json:"targetSessionId"`
}

// WorktreeStatusRequest inspects `.shioji/worktree.json` trust state and
// owned worktree cleanup eligibility for a workspace on its owning device.
type WorktreeStatusRequest struct {
	WorkspaceID string `json:"workspaceId"`
}

type WorktreeCleanupCandidate struct {
	Path       string `json:"path"`
	Branch     string `json:"branch,omitempty"`
	Base       string `json:"base,omitempty"`
	Clean      bool   `json:"clean"`
	Merged     bool   `json:"merged"`
	Active     bool   `json:"active"`
	IdleDays   int    `json:"idleDays"`
	Eligible   bool   `json:"eligible"`
	SkipReason string `json:"skipReason,omitempty"`
}

type WorktreeStatusResult struct {
	Exists            bool                       `json:"exists"`
	ConfigPath        string                     `json:"configPath,omitempty"`
	SHA256            string                     `json:"sha256,omitempty"`
	Trusted           bool                       `json:"trusted"`
	ParseError        string                     `json:"parseError,omitempty"`
	Prewarm           []string                   `json:"prewarm,omitempty"`
	OnCreate          []string                   `json:"onCreate,omitempty"`
	OnCleanup         []string                   `json:"onCleanup,omitempty"`
	Candidates        []WorktreeCleanupCandidate `json:"candidates,omitempty"`
	EligibleCount     int                        `json:"eligibleCount"`
	TrustedScriptHash string                     `json:"trustedScriptHash,omitempty"`
}

// WorktreeTrustRequest explicitly approves or revokes the SHA256 digest of
// `<repo>/.shioji/worktree.json` for a workspace.
type WorktreeTrustRequest struct {
	WorkspaceID string `json:"workspaceId"`
	SHA256      string `json:"sha256,omitempty"`
	Revoke      bool   `json:"revoke,omitempty"`
}

// WorktreeCleanupRequest triggers manual 3-guard cleanup of owned worktrees
// belonging to a workspace (or previews via DryRun).
type WorktreeCleanupRequest struct {
	WorkspaceID   string   `json:"workspaceId"`
	Paths         []string `json:"paths,omitempty"`
	RequireMerged *bool    `json:"requireMerged,omitempty"`
	DryRun        bool     `json:"dryRun,omitempty"`
}

type WorktreeCleanupResult struct {
	Removed []string                   `json:"removed,omitempty"`
	Skipped []WorktreeCleanupCandidate `json:"skipped,omitempty"`
	Errors  []string                   `json:"errors,omitempty"`
}
