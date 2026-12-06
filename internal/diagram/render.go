// Package diagram renders Mermaid source into a bounded local SVG.
package diagram

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const MaxSource = 16 << 10
const maxSVG = 8 << 20
const Timeout = 4 * time.Second
const HelperArgument = "--render-diagram"
const HelperDaemonArgument = "--render-diagram-daemon"

const (
	helperPoolMaxIdle    = 2
	helperPoolIdleTTL    = 30 * time.Second
	helperPoolMaxRenders = 64
)

//go:embed assets/pele.js
var peleSource string

type Request struct {
	Source string
	Dark   bool
}

type response struct {
	SVG   string `json:",omitempty"`
	Error string `json:",omitempty"`
}

// IsHelper must be checked before the app opens user state or starts services.
func IsHelper(args []string) bool { return len(args) > 0 && args[0] == HelperArgument }

// IsDaemonHelper reports whether args launch the persistent isolated diagram helper.
func IsDaemonHelper(args []string) bool { return len(args) > 0 && args[0] == HelperDaemonArgument }

// ServeDaemon handles bounded newline-delimited JSON requests on stdin/stdout
// while keeping the warm JavaScriptCore engine alive across renders.
func ServeDaemon(in io.Reader, out io.Writer, usvg string) error {
	reader := bufio.NewReaderSize(in, 64<<10)
	enc := json.NewEncoder(out)
	for count := 0; count < helperPoolMaxRenders; count++ {
		line, exceeded, err := readBoundedLine(reader, MaxSource*8)
		if errors.Is(err, io.EOF) && len(line) == 0 {
			return nil
		}
		if exceeded {
			if encErr := enc.Encode(response{Error: "图表请求过大"}); encErr != nil {
				return encErr
			}
			return nil
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			if errors.Is(err, io.EOF) {
				return nil
			}
			continue
		}
		var req Request
		if unmarshalErr := json.Unmarshal(line, &req); unmarshalErr != nil {
			if encErr := enc.Encode(response{Error: "图表请求无效"}); encErr != nil {
				return encErr
			}
			if errors.Is(err, io.EOF) {
				return nil
			}
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), Timeout)
		svg, renderErr := render(ctx, req, usvg)
		cancel()
		reply := response{SVG: string(svg)}
		if renderErr != nil {
			reply.Error = renderErr.Error()
		}
		if encErr := enc.Encode(reply); encErr != nil {
			return encErr
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
	}
	return nil
}

func readBoundedLine(r *bufio.Reader, limit int) ([]byte, bool, error) {
	var buf bytes.Buffer
	for {
		chunk, err := r.ReadSlice('\n')
		if len(chunk) > 0 {
			if buf.Len()+len(chunk) > limit {
				return nil, true, nil
			}
			buf.Write(chunk)
		}
		if err == nil {
			return buf.Bytes(), false, nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return buf.Bytes(), false, err
	}
}

// Serve handles one bounded request. The calling process owns its deadline.
func Serve(in io.Reader, out io.Writer, usvg string) error {
	data, err := io.ReadAll(io.LimitReader(in, MaxSource*8+1))
	if err != nil {
		return err
	}
	if len(data) > MaxSource*8 {
		return errors.New("图表请求过大")
	}
	var req Request
	if err = json.Unmarshal(data, &req); err != nil {
		return errors.New("图表请求无效")
	}
	ctx, cancel := context.WithTimeout(context.Background(), Timeout)
	defer cancel()
	svg, err := render(ctx, req, usvg)
	reply := response{SVG: string(svg)}
	if err != nil {
		reply.Error = err.Error()
	}
	return json.NewEncoder(out).Encode(reply)
}

func render(ctx context.Context, req Request, usvg string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	svg, err := renderSourceContext(ctx, req)
	if err != nil {
		return nil, err
	}
	return convertSVG(ctx, svg, usvg)
}

func convertSVG(ctx context.Context, svg []byte, usvg string) ([]byte, error) {
	args := []string{"--skip-system-fonts"}
	for _, font := range []string{diagramFontPath, "/System/Library/Fonts/Supplemental/Arial Bold.ttf", "/System/Library/Fonts/Supplemental/Arial Italic.ttf", "/System/Library/Fonts/Supplemental/Arial Bold Italic.ttf", diagramCJKPath, diagramMonoPath} {
		args = append(args, "--use-font-file", font)
	}
	args = append(args, "-", "-c")
	cmd := exec.CommandContext(ctx, usvg, args...)
	cmd.Stdin = bytes.NewReader(svg)
	var output limitedBuffer
	output.limit = maxSVG
	cmd.Stdout = &output
	// Keep converter diagnostics separate from its SVG protocol.
	var diagnostics fontDiagnostics
	diagnostics.limit = 4096
	cmd.Stderr = &diagnostics
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("图表字体转换失败：%w (%s)", err, strings.TrimSpace(diagnostics.String()))
	}
	if output.exceeded {
		return nil, errors.New("图表超出渲染范围")
	}
	if diagnostics.missingGlyph {
		return nil, errors.New("当前图表包含不可用的字体字形")
	}
	if err := checkVector(output.Bytes()); err != nil {
		return nil, err
	}
	return output.Bytes(), nil
}

type fontDiagnostics struct {
	limitedBuffer
	tail         string
	missingGlyph bool
}

func (b *fontDiagnostics) Write(data []byte) (int, error) {
	// Detect conversion warnings even after the retained diagnostic bound and
	// across writes; usvg can exit successfully while emitting .notdef paths.
	text := b.tail + string(data)
	b.missingGlyph = b.missingGlyph || strings.Contains(text, "No fonts with a ")
	if len(text) > 64 {
		text = text[len(text)-64:]
	}
	b.tail = text
	return b.limitedBuffer.Write(data)
}

func renderSource(req Request) ([]byte, error) {
	return renderSourceContext(context.Background(), req)
}

func renderSourceContext(ctx context.Context, req Request) ([]byte, error) {
	return evaluateSource(req, func(req Request) (string, error) {
		return evaluatePeleContext(ctx, req)
	})
}

func evaluateSource(req Request, evaluate func(Request) (string, error)) ([]byte, error) {
	if strings.TrimSpace(req.Source) == "" || len(req.Source) > MaxSource || strings.ContainsRune(req.Source, 0) {
		return nil, errors.New("图表内容为空或超出渲染范围")
	}
	svg, err := evaluate(req)
	if err != nil {
		return nil, err
	}
	if len(svg) > 2<<20 {
		return nil, errors.New("图表超出渲染范围")
	}
	return normalizeSVG([]byte(svg), req.Dark)
}

type Client struct{ Executable, USVG string }

func DefaultClient() Client {
	exe, _ := os.Executable()
	usvg := filepath.Clean(filepath.Join(filepath.Dir(exe), "..", "Resources", "usvg"))
	if _, err := os.Stat(usvg); err != nil {
		// Explicit development profile; release bundles always carry their runtime.
		if path := os.Getenv("SHIOJI_DIAGRAM_USVG"); filepath.IsAbs(path) {
			usvg = path
		} else if cwd, err := os.Getwd(); err == nil {
			usvg = filepath.Join(cwd, "build", "diagram-runtime", "usvg")
		}
	}
	return Client{Executable: exe, USVG: usvg}
}

type helperPoolKey struct {
	executable, usvg string
}

type persistentHelper struct {
	key       helperPoolKey
	cmd       *exec.Cmd
	cancel    context.CancelFunc
	stdin     io.WriteCloser
	stdout    *bufio.Reader
	renders   int
	idleTimer *time.Timer
	closeOnce sync.Once
	done      chan struct{}
}

func spawnPersistentHelper(key helperPoolKey) (*persistentHelper, error) {
	procCtx, procCancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(procCtx, key.executable, HelperDaemonArgument, key.usvg)
	isolateProcess(cmd)
	for _, value := range os.Environ() {
		if !strings.HasPrefix(value, "MYGO_AUTOMATION=") {
			cmd.Env = append(cmd.Env, value)
		}
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		procCancel()
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		stdin.Close()
		procCancel()
		return nil, err
	}
	var diagnostics limitedBuffer
	diagnostics.limit = 4096
	cmd.Stderr = &diagnostics
	if err := cmd.Start(); err != nil {
		stdin.Close()
		procCancel()
		return nil, err
	}
	h := &persistentHelper{
		key:    key,
		cmd:    cmd,
		cancel: procCancel,
		stdin:  stdin,
		stdout: bufio.NewReaderSize(stdout, 64<<10),
		done:   make(chan struct{}),
	}
	go func() {
		_ = cmd.Wait()
		close(h.done)
	}()
	return h, nil
}

func (h *persistentHelper) kill() {
	h.closeOnce.Do(func() {
		_ = h.stdin.Close()
		h.cancel()
	})
}

func (h *persistentHelper) closeGraceful() {
	h.closeOnce.Do(func() {
		_ = h.stdin.Close()
		select {
		case <-h.done:
		case <-time.After(150 * time.Millisecond):
			h.cancel()
			<-h.done
		}
		h.cancel()
	})
}

func (h *persistentHelper) alive() bool {
	select {
	case <-h.done:
		return false
	default:
		return true
	}
}

var helperPool struct {
	mu   sync.Mutex
	idle map[helperPoolKey][]*persistentHelper
}

func takePersistentHelper(key helperPoolKey) *persistentHelper {
	helperPool.mu.Lock()
	defer helperPool.mu.Unlock()
	list := helperPool.idle[key]
	for len(list) > 0 {
		h := list[len(list)-1]
		list = list[:len(list)-1]
		if h.idleTimer != nil {
			h.idleTimer.Stop()
			h.idleTimer = nil
		}
		if h.alive() {
			if len(list) == 0 {
				delete(helperPool.idle, key)
			} else {
				helperPool.idle[key] = list
			}
			return h
		}
		go h.kill()
	}
	delete(helperPool.idle, key)
	return nil
}

func putPersistentHelper(h *persistentHelper) {
	if !h.alive() || h.renders >= helperPoolMaxRenders {
		go h.closeGraceful()
		return
	}
	helperPool.mu.Lock()
	if helperPool.idle == nil {
		helperPool.idle = make(map[helperPoolKey][]*persistentHelper)
	}
	if len(helperPool.idle[h.key]) >= helperPoolMaxIdle {
		helperPool.mu.Unlock()
		go h.closeGraceful()
		return
	}
	var timer *time.Timer
	timer = time.AfterFunc(helperPoolIdleTTL, func() {
		helperPool.mu.Lock()
		if h.idleTimer != timer {
			helperPool.mu.Unlock()
			return
		}
		h.idleTimer = nil
		list := helperPool.idle[h.key]
		found := false
		for i, candidate := range list {
			if candidate == h {
				list = append(list[:i], list[i+1:]...)
				found = true
				break
			}
		}
		if len(list) == 0 {
			delete(helperPool.idle, h.key)
		} else {
			helperPool.idle[h.key] = list
		}
		helperPool.mu.Unlock()
		if found {
			h.closeGraceful()
		}
	})
	h.idleTimer = timer
	helperPool.idle[h.key] = append(helperPool.idle[h.key], h)
	helperPool.mu.Unlock()
}

func (c Client) Render(ctx context.Context, req Request) ([]byte, error) {
	if len(req.Source) > MaxSource {
		return nil, errors.New("图表超出渲染范围")
	}
	if _, err := os.Stat(c.USVG); err != nil {
		return nil, errors.New("图表运行环境未就绪")
	}
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	data, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	data = append(data, '\n')
	key := helperPoolKey{executable: c.Executable, usvg: c.USVG}

	for attempt := 0; attempt < 2; attempt++ {
		reused := false
		h := takePersistentHelper(key)
		if h != nil {
			reused = true
		} else {
			h, err = spawnPersistentHelper(key)
			if err != nil {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				return nil, errors.New("图表渲染进程未能完成")
			}
		}

		stop := context.AfterFunc(ctx, h.kill)
		_, writeErr := h.stdin.Write(data)
		var line []byte
		var exceeded bool
		var readErr error
		if writeErr == nil {
			line, exceeded, readErr = readBoundedLine(h.stdout, maxSVG+4096)
		}
		stop()

		if ctx.Err() != nil {
			h.kill()
			<-h.done
			return nil, ctx.Err()
		}
		if exceeded {
			h.kill()
			<-h.done
			return nil, errors.New("图表超出渲染范围")
		}
		if writeErr != nil || (readErr != nil && !errors.Is(readErr, io.EOF)) || (len(line) == 0 && errors.Is(readErr, io.EOF)) {
			h.kill()
			<-h.done
			if reused && attempt == 0 {
				continue
			}
			return nil, errors.New("图表渲染进程未能完成")
		}

		var result response
		unmarshalErr := json.Unmarshal(bytes.TrimSpace(line), &result)
		h.renders++
		if errors.Is(readErr, io.EOF) || unmarshalErr != nil {
			go h.closeGraceful()
		} else {
			putPersistentHelper(h)
		}
		if unmarshalErr != nil {
			return nil, errors.New("图表渲染结果无效")
		}
		if result.Error != "" {
			return nil, errors.New(result.Error)
		}
		if err = checkVector([]byte(result.SVG)); err != nil {
			return nil, err
		}
		return []byte(result.SVG), nil
	}
	return nil, errors.New("图表渲染进程未能完成")
}

type limitedBuffer struct {
	buffer   bytes.Buffer
	limit    int
	exceeded bool
}

func (b *limitedBuffer) Bytes() []byte  { return b.buffer.Bytes() }
func (b *limitedBuffer) String() string { return b.buffer.String() }
func (b *limitedBuffer) Len() int       { return b.buffer.Len() }

func (b *limitedBuffer) Write(data []byte) (int, error) {
	n := len(data)
	if len(data) > b.limit-b.Len() {
		b.exceeded = true
		data = data[:max(0, b.limit-b.Len())]
	}
	_, _ = b.buffer.Write(data)
	// Drain the pipe after the bound, avoiding child-process deadlocks.
	return n, nil
}
