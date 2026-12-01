package worker

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Folder probing can block indefinitely inside open(2) on macOS TCC-protected
// directories (e.g. ~/Documents on a headless machine) or stalled mounts.
// Keep the timeout well below the client's 10s submit RPC budget so callers
// receive a definitive permission/timeout rejection instead of an uncertain
// delivery state, and deduplicate in-flight probes per path so neither
// dispatchMu nor Server.Close can wedge.
var (
	folderValidationTimeout = 5 * time.Second
	folderProbeFn           = probeFolderDirect

	folderProbesMu sync.Mutex
	folderProbes   = map[string]*folderProbe{}
)

type folderProbe struct {
	done      chan struct{}
	canonical string
	err       error
}

func probeFolderDirect(path string) (string, error) {
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(canonical)
	if err != nil || !info.IsDir() {
		return "", errors.New("workspace directory is unavailable")
	}
	dir, err := os.Open(canonical)
	if err != nil {
		return "", err
	}
	_, err = dir.Readdirnames(1)
	dir.Close()
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return canonical, nil
}

func probeFolderContext(ctx context.Context, path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", errors.New("directory must be absolute on the owning device")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	timeout := folderValidationTimeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	wait, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	folderProbesMu.Lock()
	probe := folderProbes[path]
	if probe == nil {
		probe = &folderProbe{done: make(chan struct{})}
		folderProbes[path] = probe
		fn := folderProbeFn
		go func(p *folderProbe, target string, run func(string) (string, error)) {
			canonical, err := run(target)
			p.canonical, p.err = canonical, err
			folderProbesMu.Lock()
			if folderProbes[target] == p {
				delete(folderProbes, target)
			}
			folderProbesMu.Unlock()
			close(p.done)
		}(probe, path, fn)
	}
	folderProbesMu.Unlock()

	select {
	case <-probe.done:
		return probe.canonical, probe.err
	case <-wait.Done():
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", errors.New("工作区目录访问超时，请检查设备上的完全磁盘访问权限（本机及已安装 Shioji 的设备为 Shioji 授权；仅运行后台服务的远程设备为 Shioji Runtime 授权）")
	}
}

func validateFolders(paths []string) ([]string, error) {
	return validateFoldersContext(context.Background(), paths)
}

func validateFoldersContext(ctx context.Context, paths []string) ([]string, error) {
	if len(paths) == 0 || len(paths) > 32 {
		return nil, errors.New("select a primary directory and at most 31 additional directories")
	}
	out := []string{}
	seen := map[string]bool{}
	for _, path := range paths {
		canonical, err := probeFolderContext(ctx, path)
		if err != nil {
			return nil, err
		}
		if !seen[canonical] {
			seen[canonical] = true
			out = append(out, canonical)
		}
	}
	return out, nil
}

func (s *Server) validateFolders(paths []string) ([]string, error) {
	return validateFoldersContext(s.ctx, paths)
}

// Caller holds dispatchMu. Release the device dispatch lock while touching
// user workspace directories so a stalled mount or macOS TCC prompt cannot
// block private drain or unrelated sessions.
func (s *Server) validateFoldersOutsideDispatch(paths []string) ([]string, error) {
	s.dispatchMu.Unlock()
	defer s.dispatchMu.Lock()
	return validateFoldersContext(s.ctx, paths)
}
