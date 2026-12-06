package protocol

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"
)

const (
	TerminalStreamVersion = 1
	TerminalStreamMethod  = "terminal.pty.open"
	MaxTerminalFrameBytes = 256 << 10 // 256 KiB per binary frame
)

const (
	TerminalFrameData   byte = 0x01
	TerminalFrameResize byte = 0x02
	TerminalFrameExit   byte = 0x03
	TerminalFrameClose  byte = 0x04
)

// ErrTerminalStreamUnsupported reports that the authenticated remote worker
// predates worker-proxied PTY streams (Minor < 66 / TerminalStreamVersion == 0).
var ErrTerminalStreamUnsupported = errors.New("更新设备执行服务后才能使用 Worker 代理终端")

// TerminalOpenRequest configures a worker-proxied interactive PTY session.
type TerminalOpenRequest struct {
	Workdir    string `json:"workdir,omitempty"`
	Cols       int    `json:"cols,omitempty"`
	Rows       int    `json:"rows,omitempty"`
	CellWidth  int    `json:"cellWidth,omitempty"`
	CellHeight int    `json:"cellHeight,omitempty"`
	Term       string `json:"term,omitempty"`
}

func (r TerminalOpenRequest) Normalize() (TerminalOpenRequest, error) {
	r.Workdir = strings.TrimSpace(r.Workdir)
	if strings.ContainsAny(r.Workdir, "\x00\r\n") {
		return TerminalOpenRequest{}, errors.New("工作目录包含非法控制字符")
	}
	r.Term = strings.TrimSpace(r.Term)
	if strings.ContainsAny(r.Term, "\x00\r\n") {
		return TerminalOpenRequest{}, errors.New("TERM 配置包含非法控制字符")
	}
	if r.Term == "" {
		r.Term = "xterm-256color"
	}
	if r.Cols <= 0 {
		r.Cols = 80
	}
	if r.Rows <= 0 {
		r.Rows = 24
	}
	r.Cols = clampTerminalDim(r.Cols, 1, 1000)
	r.Rows = clampTerminalDim(r.Rows, 1, 500)
	if r.CellWidth < 0 {
		r.CellWidth = 0
	}
	if r.CellHeight < 0 {
		r.CellHeight = 0
	}
	return r, nil
}

func clampTerminalDim(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// WriteTerminalFrame writes a single binary terminal frame:
// [1 byte type][4 byte big-endian length][payload] coalesced into one write
// so header and payload never split across TCP/SSH packets.
func WriteTerminalFrame(w io.Writer, kind byte, payload []byte) error {
	if len(payload) > MaxTerminalFrameBytes {
		return fmt.Errorf("terminal frame exceeds %d bytes", MaxTerminalFrameBytes)
	}
	total := 5 + len(payload)
	if total <= 4096 {
		var stack [4096]byte
		stack[0] = kind
		binary.BigEndian.PutUint32(stack[1:5], uint32(len(payload)))
		copy(stack[5:], payload)
		return writeAll(w, stack[:total])
	}
	bp := getFrameBuf(total)
	defer putFrameBuf(bp)
	frame := (*bp)[:total]
	frame[0] = kind
	binary.BigEndian.PutUint32(frame[1:5], uint32(len(payload)))
	copy(frame[5:], payload)
	return writeAll(w, frame)
}

// ReadTerminalFrame reads one binary terminal frame from r.
func ReadTerminalFrame(r io.Reader) (byte, []byte, error) {
	var head [5]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return 0, nil, err
	}
	n := binary.BigEndian.Uint32(head[1:])
	if n > MaxTerminalFrameBytes {
		return 0, nil, fmt.Errorf("invalid terminal frame length %d", n)
	}
	if n == 0 {
		return head[0], nil, nil
	}
	payload := make([]byte, n)
	if _, err := io.ReadFull(r, payload); err != nil {
		return 0, nil, err
	}
	return head[0], payload, nil
}

// EncodeTerminalResize packs cols, rows, pixel width and pixel height into 8 bytes.
func EncodeTerminalResize(cols, rows, widthPx, heightPx int) [8]byte {
	var b [8]byte
	binary.BigEndian.PutUint16(b[0:2], clampUint16(cols))
	binary.BigEndian.PutUint16(b[2:4], clampUint16(rows))
	binary.BigEndian.PutUint16(b[4:6], clampUint16(widthPx))
	binary.BigEndian.PutUint16(b[6:8], clampUint16(heightPx))
	return b
}

// DecodeTerminalResize unpacks an 8-byte resize payload.
func DecodeTerminalResize(payload []byte) (cols, rows, widthPx, heightPx int, err error) {
	if len(payload) != 8 {
		return 0, 0, 0, 0, fmt.Errorf("invalid terminal resize payload length %d", len(payload))
	}
	return int(binary.BigEndian.Uint16(payload[0:2])),
		int(binary.BigEndian.Uint16(payload[2:4])),
		int(binary.BigEndian.Uint16(payload[4:6])),
		int(binary.BigEndian.Uint16(payload[6:8])),
		nil
}

// EncodeTerminalExit packs an exit status code into 4 big-endian bytes.
func EncodeTerminalExit(code int) [4]byte {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], uint32(int32(code)))
	return b
}

// DecodeTerminalExit unpacks a 4-byte exit status code.
func DecodeTerminalExit(payload []byte) (int, error) {
	if len(payload) != 4 {
		return 0, fmt.Errorf("invalid terminal exit payload length %d", len(payload))
	}
	return int(int32(binary.BigEndian.Uint32(payload))), nil
}

func clampUint16(v int) uint16 {
	if v < 0 {
		return 0
	}
	if v > 65535 {
		return 65535
	}
	return uint16(v)
}

// TerminalStream wraps an upgraded worker PTY connection. It implements
// io.ReadWriteCloser plus Resize and ResizePixels so it plugs directly into
// MyGo's Ghostty terminal plugin (terminal.Options.Conn) as well as iOS clients.
type TerminalStream struct {
	conn net.Conn
	br   *bufio.Reader

	readMu  sync.Mutex
	pending []byte

	writeMu sync.Mutex

	stateMu  sync.Mutex
	closed   bool
	hasExit  bool
	exitCode int
}

// NewTerminalStream wraps an already upgraded binary PTY connection.
func NewTerminalStream(conn net.Conn) *TerminalStream {
	return &TerminalStream{conn: conn, br: bufio.NewReaderSize(conn, 32<<10)}
}

// OpenTerminal upgrades a fresh authenticated device connection into a
// worker-proxied interactive PTY stream.
func OpenTerminal(ctx context.Context, dial func(context.Context) (net.Conn, error), deviceID string, req TerminalOpenRequest) (*TerminalStream, error) {
	if deviceID == "" {
		return nil, errors.New("远程终端需要已确认的设备身份")
	}
	norm, err := req.Normalize()
	if err != nil {
		return nil, err
	}
	conn, err := dial(ctx)
	if err != nil {
		return nil, err
	}
	failed := true
	defer func() {
		if failed {
			_ = conn.Close()
		}
	}()
	client, err := Connect(ctx, conn, deviceID)
	if err != nil {
		return nil, err
	}
	if client.TerminalStreamVersion != TerminalStreamVersion {
		return nil, ErrTerminalStreamUnsupported
	}
	if err = client.Call(ctx, TerminalStreamMethod, norm, nil); err != nil {
		return nil, err
	}
	failed = false
	return NewTerminalStream(client.StreamConn()), nil
}

// Read returns raw PTY output bytes from incoming TerminalFrameData frames.
func (s *TerminalStream) Read(p []byte) (int, error) {
	s.readMu.Lock()
	defer s.readMu.Unlock()
	if len(s.pending) > 0 {
		n := copy(p, s.pending)
		s.pending = s.pending[n:]
		return n, nil
	}
	for {
		kind, payload, err := ReadTerminalFrame(s.br)
		if err != nil {
			return 0, err
		}
		switch kind {
		case TerminalFrameData:
			if len(payload) == 0 {
				continue
			}
			n := copy(p, payload)
			if n < len(payload) {
				s.pending = append(s.pending[:0], payload[n:]...)
			}
			return n, nil
		case TerminalFrameExit:
			if code, decErr := DecodeTerminalExit(payload); decErr == nil {
				s.stateMu.Lock()
				s.hasExit = true
				s.exitCode = code
				s.stateMu.Unlock()
			}
			return 0, io.EOF
		case TerminalFrameClose:
			return 0, io.EOF
		}
	}
}

// Write sends raw keyboard input bytes to the remote PTY.
func (s *TerminalStream) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	written := 0
	for len(p) > 0 {
		chunk := p
		if len(chunk) > MaxTerminalFrameBytes {
			chunk = p[:MaxTerminalFrameBytes]
		}
		if err := WriteTerminalFrame(s.conn, TerminalFrameData, chunk); err != nil {
			return written, err
		}
		written += len(chunk)
		p = p[len(chunk):]
	}
	return written, nil
}

// Resize informs the remote PTY of a new column/row grid size.
func (s *TerminalStream) Resize(cols, rows int) error {
	return s.ResizePixels(cols, rows, 0, 0)
}

// ResizePixels informs the remote PTY of a new grid size and cell pixel size.
func (s *TerminalStream) ResizePixels(cols, rows, cellWidth, cellHeight int) error {
	cols = clampTerminalDim(cols, 1, 1000)
	rows = clampTerminalDim(rows, 1, 500)
	widthPx := cols * max(cellWidth, 0)
	heightPx := rows * max(cellHeight, 0)
	payload := EncodeTerminalResize(cols, rows, widthPx, heightPx)
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return WriteTerminalFrame(s.conn, TerminalFrameResize, payload[:])
}

// ExitCode reports the remote shell's exit code once TerminalFrameExit has been
// observed.
func (s *TerminalStream) ExitCode() (int, bool) {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	return s.exitCode, s.hasExit
}

// Close sends a graceful close frame (best effort) and closes the connection.
func (s *TerminalStream) Close() error {
	s.stateMu.Lock()
	if s.closed {
		s.stateMu.Unlock()
		return nil
	}
	s.closed = true
	s.stateMu.Unlock()

	s.writeMu.Lock()
	_ = s.conn.SetWriteDeadline(time.Now().Add(250 * time.Millisecond))
	_ = WriteTerminalFrame(s.conn, TerminalFrameClose, nil)
	s.writeMu.Unlock()
	return s.conn.Close()
}
