package devicehealth

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"shioji/internal/domain"
)

// PowerService delegates the native assertions to a per-device launchd job.
// The owning worker still serializes and persists the existing switch.
type PowerService struct {
	Directory  string
	Executable string
}

func (p PowerService) socket() string {
	key := sha256.Sum256([]byte(p.Directory))
	return filepath.Join("/tmp", fmt.Sprintf("shioji-power-%d-%x", os.Getuid(), key[:12]), "state.sock")
}

func checkPowerSocketDirectory(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if stat, ok := info.Sys().(*syscall.Stat_t); !ok || !info.IsDir() || info.Mode().Perm() != 0700 || stat.Uid != uint32(os.Getuid()) {
		return errors.New("设备保持唤醒服务目录不安全")
	}
	return nil
}

func (p PowerService) Current(ctx context.Context) (domain.KeepAwakeState, error) {
	path := p.socket()
	if err := checkPowerSocketDirectory(filepath.Dir(path)); err != nil {
		return domain.KeepAwakeState{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", path)
	if err != nil {
		return domain.KeepAwakeState{}, err
	}
	defer conn.Close()
	if until, ok := ctx.Deadline(); ok {
		_ = conn.SetReadDeadline(until)
	}
	var state domain.KeepAwakeState
	err = json.NewDecoder(io.LimitReader(conn, 4096)).Decode(&state)
	return state, err
}

// Prepare starts the job if needed and waits for its live acknowledgement.
func (p PowerService) Prepare(ctx context.Context) (domain.KeepAwakeState, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	if state, err := p.Current(ctx); err == nil {
		return verifyPowerState(state)
	}
	if !filepath.IsAbs(p.Directory) || !filepath.IsAbs(p.Executable) {
		return domain.KeepAwakeState{}, errors.New("设备保持唤醒服务路径无效")
	}
	file, err := os.CreateTemp(p.Directory, ".keep-awake-*.plist")
	if err != nil {
		return domain.KeepAwakeState{}, err
	}
	defer os.Remove(file.Name())
	var program strings.Builder
	for _, arg := range []string{p.Executable, "--state-dir", p.Directory, "--keep-awake", "serve"} {
		program.WriteString("<string>")
		_ = xml.EscapeText(&program, []byte(arg))
		program.WriteString("</string>")
	}
	key := sha256.Sum256([]byte(p.Directory))
	_, err = fmt.Fprintf(file, `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>dev.shioji.keep-awake.%x</string>
<key>ProgramArguments</key><array>%s</array>
<key>KeepAlive</key><true/>
<key>LimitLoadToSessionType</key><string>Background</string>
</dict></plist>`, key, program.String())
	if err = errors.Join(err, file.Close()); err != nil {
		return domain.KeepAwakeState{}, err
	}
	load := exec.CommandContext(ctx, "/bin/launchctl", "bootstrap", fmt.Sprintf("user/%d", os.Getuid()), file.Name())
	loadErr := load.Run()
	for {
		if state, err := p.Current(ctx); err == nil {
			return verifyPowerState(state)
		}
		select {
		case <-ctx.Done():
			return domain.KeepAwakeState{}, fmt.Errorf("设备保持唤醒服务未就绪：%w", errors.Join(loadErr, ctx.Err()))
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// PrepareUpgrade confirms the saved policy before draining the old writer.
// An explicitly disabled policy doesn't require a running power service.
func (p PowerService) PrepareUpgrade(ctx context.Context) (domain.KeepAwakeState, error) {
	saved, err := readSavedPower(p.Directory)
	if err != nil {
		return domain.KeepAwakeState{}, err
	}
	if !saved.Enabled {
		return domain.KeepAwakeState{Available: true, Revision: saved.Revision}, nil
	}
	return p.prepareSaved(ctx, saved)
}

func (p PowerService) prepareSaved(ctx context.Context, saved savedPower) (domain.KeepAwakeState, error) {
	state, err := p.Prepare(ctx)
	if err == nil && (state.Revision != saved.Revision || state.Enabled != saved.Enabled) {
		err = errors.New("设备保持唤醒设置已变化，请核对后重试")
	}
	if err != nil {
		state.Error = err.Error()
		state.Revision = saved.Revision
	}
	return state, err
}

func verifyPowerState(state domain.KeepAwakeState) (domain.KeepAwakeState, error) {
	if state.Error != "" {
		return state, errors.New(state.Error)
	}
	return state, nil
}

// ServePower runs in the launchd job. Read the existing setting on every
// query and periodically so the overlap with an older worker (or its
// rollback) also tracks that worker's last committed selection.
func ServePower(ctx context.Context, directory string) error {
	p := PowerService{Directory: directory}
	path := p.socket()
	root := filepath.Dir(path)
	if err := os.Mkdir(root, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	if err := checkPowerSocketDirectory(root); err != nil {
		return err
	}
	// launchd serializes this job's instances. A dead instance may have
	// left its socket behind, but an existing live service keeps ownership.
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return errors.New("设备保持唤醒服务路径已被占用")
		}
		if conn, err := net.DialTimeout("unix", path, 100*time.Millisecond); err == nil {
			conn.Close()
			return errors.New("设备保持唤醒服务已运行")
		}
		if err = os.Remove(path); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return err
	}
	defer os.Remove(root)
	defer listener.Close()
	stop := context.AfterFunc(ctx, func() { _ = listener.Close() })
	defer stop()
	_, acquire := platform()
	var release func() error
	defer func() {
		if release != nil {
			_ = release()
		}
	}()
	reconcile := func() domain.KeepAwakeState {
		saved, err := readSavedPower(directory)
		if err == nil && saved.Enabled && release == nil {
			release, err = acquire()
		}
		if err == nil && !saved.Enabled && release != nil {
			if err = release(); err == nil {
				release = nil
			}
		}
		state := domain.KeepAwakeState{Available: err == nil, Revision: saved.Revision, Enabled: release != nil}
		if err != nil {
			state.Error = fmt.Sprintf("设备保持唤醒不可用：%v", err)
		}
		return state
	}
	for ctx.Err() == nil {
		reconcile()
		_ = listener.SetDeadline(time.Now().Add(500 * time.Millisecond))
		conn, err := listener.AcceptUnix()
		if err != nil {
			if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
				continue
			}
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		// The setting can change while AcceptUnix is waiting. A query must
		// confirm the revision and assertions from the same reconciliation.
		state := reconcile()
		_ = conn.SetWriteDeadline(time.Now().Add(500 * time.Millisecond))
		_ = json.NewEncoder(conn).Encode(state)
		conn.Close()
	}
	return nil
}
