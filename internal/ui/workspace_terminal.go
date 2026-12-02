package ui

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"shioji/internal/domain"
)

const fallbackMacOSTerminalBundleID = "com.apple.Terminal"

func resolveDefaultTerminalBundleID(
	roleHandler func(uti string, role uint32) string,
	installed func(bundleID string) bool,
) string {
	if roleHandler != nil {
		queries := []struct {
			uti  string
			role uint32
		}{
			{"com.apple.terminal.shell-script", lsRolesShell},
			{"public.unix-executable", lsRolesShell},
			{"com.apple.terminal.shell-script", lsRolesAll},
			{"public.unix-executable", lsRolesAll},
		}
		for _, q := range queries {
			if id := strings.TrimSpace(roleHandler(q.uti, q.role)); id != "" {
				if installed == nil || installed(id) {
					return id
				}
			}
		}
	}
	return fallbackMacOSTerminalBundleID
}

func workspacePrimaryFolder(w domain.Workspace) string {
	for _, folder := range w.Folders {
		if dir := strings.TrimSpace(folder); dir != "" {
			return dir
		}
	}
	return ""
}

func resolveLocalTerminalDir(dir string) (string, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return "", errors.New("工作区没有配置目录")
	}
	if dir == "~" || strings.HasPrefix(dir, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		if dir == "~" {
			dir = home
		} else {
			dir = filepath.Join(home, dir[2:])
		}
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("工作区路径不是目录：%s", abs)
	}
	return abs, nil
}

func localSystemTerminalCommandForBundle(dir, bundleID string) (string, []string, error) {
	abs, err := resolveLocalTerminalDir(dir)
	if err != nil {
		return "", nil, err
	}
	bundleID = strings.TrimSpace(bundleID)
	if bundleID == "" {
		bundleID = fallbackMacOSTerminalBundleID
	}
	return "/usr/bin/open", []string{"-b", bundleID, abs}, nil
}

func localSystemTerminalCommand(dir string) (string, []string, error) {
	return localSystemTerminalCommandForBundle(dir, defaultLocalTerminalBundleID())
}

func openSystemTerminal(dir string) error {
	name, args, err := localSystemTerminalCommand(dir)
	if err != nil {
		return err
	}
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		if msg := strings.TrimSpace(string(out)); msg != "" {
			return errors.New(msg)
		}
		return err
	}
	return nil
}

func (v *View) canOpenWorkspaceTerminal(w domain.Workspace) bool {
	key := v.Model.WorkspaceConnection(w.ID)
	if key == "" {
		return false
	}
	if key == "local" {
		return workspacePrimaryFolder(w) != ""
	}
	return v.canOpenRemoteTerminal(key)
}

func (v *View) openWorkspaceTerminal(w domain.Workspace) bool {
	key := v.Model.WorkspaceConnection(w.ID)
	if key == "" {
		return false
	}
	dir := workspacePrimaryFolder(w)
	if key == "local" {
		return v.openLocalTerminal(dir)
	}
	return v.openRemoteTerminal(key, dir)
}

func (v *View) openLocalTerminal(dir string) bool {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return false
	}
	root := v.splitRoot()
	opener := root.localTerminalOpener
	if opener == nil {
		opener = openSystemTerminal
	}
	if root.localTerminalErrors == nil {
		root.localTerminalErrors = make(chan error, 4)
	}
	errCh := root.localTerminalErrors
	invalidate := root.services.Invalidate
	go func() {
		if err := opener(dir); err != nil {
			select {
			case errCh <- err:
			default:
			}
			if invalidate != nil {
				invalidate()
			}
		}
	}()
	return true
}

func (v *View) syncLocalTerminal() {
	root := v.splitRoot()
	if root.localTerminalErrors == nil {
		return
	}
	for {
		select {
		case err := <-root.localTerminalErrors:
			if err != nil {
				v.Model.Error = "无法打开本机终端：" + err.Error()
			}
		default:
			return
		}
	}
}
