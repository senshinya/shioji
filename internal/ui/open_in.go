package ui

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
)

type openInTarget struct {
	ID             string
	Name           string
	BundleID       string
	AppPath        string
	CLI            string
	SupportsRemote bool
	Custom         *app.CustomEditor
}

type openInRequest struct {
	Dir     string
	File    string
	Line    int
	Col     int
	Remote  bool
	SSHHost string
}

var builtinOpenInTargets = []openInTarget{
	{
		ID:             "cursor",
		Name:           "Cursor",
		BundleID:       "com.todesktop.230313mzl4w4u92",
		AppPath:        "/Applications/Cursor.app",
		CLI:            "cursor",
		SupportsRemote: true,
	},
	{
		ID:             "vscode",
		Name:           "VS Code",
		BundleID:       "com.microsoft.VSCode",
		AppPath:        "/Applications/Visual Studio Code.app",
		CLI:            "code",
		SupportsRemote: true,
	},
	{
		ID:             "zed",
		Name:           "Zed",
		BundleID:       "dev.zed.Zed",
		AppPath:        "/Applications/Zed.app",
		CLI:            "zed",
		SupportsRemote: true,
	},
	{
		ID:             "xcode",
		Name:           "Xcode",
		BundleID:       "com.apple.dt.Xcode",
		AppPath:        "/Applications/Xcode.app",
		SupportsRemote: false,
	},
	{
		ID:             "finder",
		Name:           "Finder",
		BundleID:       "com.apple.finder",
		SupportsRemote: false,
	},
}

func defaultAppInstalled(bundleID, appPath string) bool {
	if bundleID == "com.apple.finder" {
		return true
	}
	if appPath != "" {
		if _, err := os.Stat(appPath); err == nil {
			return true
		}
		if home, err := os.UserHomeDir(); err == nil {
			userApp := filepath.Join(home, "Applications", filepath.Base(appPath))
			if _, err := os.Stat(userApp); err == nil {
				return true
			}
		}
	}
	return false
}

func detectOpenInTargets(custom []app.CustomEditor, isInstalled func(bundleID, appPath string) bool) []openInTarget {
	if isInstalled == nil {
		isInstalled = defaultAppInstalled
	}
	out := make([]openInTarget, 0, len(builtinOpenInTargets)+len(custom))
	for _, t := range builtinOpenInTargets {
		if isInstalled(t.BundleID, t.AppPath) {
			out = append(out, t)
		}
	}
	for i := range custom {
		c := custom[i]
		if strings.TrimSpace(c.Name) == "" || strings.TrimSpace(c.Program) == "" {
			continue
		}
		cc := c
		id := strings.TrimSpace(c.ID)
		if id == "" {
			id = fmt.Sprintf("custom-%d", i)
		}
		out = append(out, openInTarget{
			ID:             id,
			Name:           c.Name,
			SupportsRemote: c.SupportsRemote,
			Custom:         &cc,
		})
	}
	return out
}

func buildOpenInCommand(target openInTarget, req openInRequest) (string, []string, error) {
	if req.Remote {
		if !target.SupportsRemote {
			return "", nil, fmt.Errorf("%s 仅支持本机工作区", target.Name)
		}
		host := strings.TrimSpace(req.SSHHost)
		if host == "" {
			return "", nil, errors.New("当前远程设备没有可用的 SSH 主机地址")
		}
		targetPath := strings.TrimSpace(req.File)
		if targetPath == "" {
			targetPath = strings.TrimSpace(req.Dir)
		}
		if targetPath == "" {
			return "", nil, errors.New("工作区没有配置目录")
		}
		if !strings.HasPrefix(targetPath, "/") {
			targetPath = "/" + targetPath
		}
		if target.Custom != nil {
			args := app.ExpandEditorArgs(target.Custom.Args, app.EditorVars{
				Dir:  req.Dir,
				File: req.File,
				Line: req.Line,
				Col:  req.Col,
				Host: host,
			})
			return target.Custom.Program, args, nil
		}
		uri, err := buildRemoteEditorURI(target.ID, host, targetPath, req.File != "", req.Line, req.Col)
		if err != nil {
			return "", nil, err
		}
		return "/usr/bin/open", []string{uri}, nil
	}

	if target.Custom != nil {
		dir := req.Dir
		if dir != "" {
			if abs, err := resolveLocalTerminalDir(dir); err == nil {
				dir = abs
			}
		}
		args := app.ExpandEditorArgs(target.Custom.Args, app.EditorVars{
			Dir:  dir,
			File: req.File,
			Line: req.Line,
			Col:  req.Col,
		})
		return target.Custom.Program, args, nil
	}

	targetPath := strings.TrimSpace(req.File)
	if targetPath == "" {
		abs, err := resolveLocalTerminalDir(req.Dir)
		if err != nil {
			return "", nil, err
		}
		targetPath = abs
	}

	switch target.ID {
	case "finder":
		if req.File != "" {
			return "/usr/bin/open", []string{"-R", targetPath}, nil
		}
		return "/usr/bin/open", []string{targetPath}, nil
	case "cursor", "vscode":
		if req.File != "" && req.Line > 0 {
			if cli, ok := resolveEditorCLI(target); ok {
				loc := fmt.Sprintf("%s:%d", targetPath, req.Line)
				if req.Col > 0 {
					loc = fmt.Sprintf("%s:%d", loc, req.Col)
				}
				return cli, []string{"--goto", loc}, nil
			}
		}
		return "/usr/bin/open", []string{"-b", target.BundleID, targetPath}, nil
	case "zed":
		if req.File != "" && req.Line > 0 {
			if cli, ok := resolveEditorCLI(target); ok {
				loc := fmt.Sprintf("%s:%d", targetPath, req.Line)
				if req.Col > 0 {
					loc = fmt.Sprintf("%s:%d", loc, req.Col)
				}
				return cli, []string{loc}, nil
			}
		}
		return "/usr/bin/open", []string{"-b", target.BundleID, targetPath}, nil
	case "xcode":
		return "/usr/bin/open", []string{"-b", target.BundleID, targetPath}, nil
	default:
		return "/usr/bin/open", []string{targetPath}, nil
	}
}

func resolveEditorCLI(target openInTarget) (string, bool) {
	if target.CLI != "" {
		if p, err := exec.LookPath(target.CLI); err == nil {
			return p, true
		}
		if target.AppPath != "" {
			bundled := filepath.Join(target.AppPath, "Contents", "Resources", "app", "bin", target.CLI)
			if _, err := os.Stat(bundled); err == nil {
				return bundled, true
			}
		}
	}
	return "", false
}

func buildRemoteEditorURI(editorID, host, absPath string, isFile bool, line, col int) (string, error) {
	encodedHost := url.PathEscape(host)
	escapedPath := (&url.URL{Path: absPath}).EscapedPath()
	suffix := ""
	if isFile && line > 0 {
		suffix = fmt.Sprintf(":%d", line)
		if col > 0 {
			suffix += fmt.Sprintf(":%d", col)
		}
	}
	switch editorID {
	case "cursor":
		return fmt.Sprintf("cursor://vscode-remote/ssh-remote+%s%s%s", encodedHost, escapedPath, suffix), nil
	case "vscode":
		return fmt.Sprintf("vscode://vscode-remote/ssh-remote+%s%s%s", encodedHost, escapedPath, suffix), nil
	case "zed":
		return fmt.Sprintf("zed://ssh/%s%s%s", encodedHost, escapedPath, suffix), nil
	default:
		return "", fmt.Errorf("%s 不支持远程 URI", editorID)
	}
}

func (v *View) openInRequestForWorkspace(w domain.Workspace, relFile string, line, col int) openInRequest {
	dir := workspacePrimaryFolder(w)
	connID := v.Model.WorkspaceConnection(w.ID)
	remote := connID != ""
	sshHost := ""
	if remote {
		for _, c := range v.Model.Connections {
			if c.ID == connID {
				host := strings.TrimSpace(c.SSH.Target)
				if host == "" {
					for _, r := range c.Routes {
						if t := strings.TrimSpace(r.SSH.Target); t != "" {
							host = t
							break
						}
					}
				}
				sshHost = host
				break
			}
		}
	}
	fullFile := ""
	if relFile != "" && dir != "" {
		if strings.HasPrefix(relFile, "/") {
			fullFile = relFile
		} else {
			fullFile = strings.TrimRight(dir, "/") + "/" + strings.TrimLeft(relFile, "/")
		}
	}
	return openInRequest{
		Dir:     dir,
		File:    fullFile,
		Line:    line,
		Col:     col,
		Remote:  remote,
		SSHHost: sshHost,
	}
}

func (v *View) launchOpenIn(target openInTarget, req openInRequest) {
	prog, args, err := buildOpenInCommand(target, req)
	if err != nil {
		v.Model.Error = err.Error()
		return
	}
	go func() {
		out, runErr := exec.Command(prog, args...).CombinedOutput()
		if runErr != nil {
			msg := strings.TrimSpace(string(out))
			if msg == "" {
				msg = runErr.Error()
			}
			v.reportFeedback(app.Feedback{
				ID:          "open-in:" + target.ID,
				Title:       fmt.Sprintf("无法在 %s 中打开", target.Name),
				Body:        msg,
				Kind:        app.FeedbackFailure,
				AutoDismiss: true,
			})
		}
	}()
}

func (v *View) populateOpenInMenu(menu *n.Menu, w domain.Workspace, relFile string, line, col int) {
	req := v.openInRequestForWorkspace(w, relFile, line, col)
	targets := detectOpenInTargets(v.Model.Preferences.EditorList(), nil)
	for _, target := range targets {
		label := target.Name
		disabled := req.Dir == "" || (req.Remote && (!target.SupportsRemote || req.SSHHost == ""))
		if req.Remote && !target.SupportsRemote {
			label += "（仅限本机）"
		}
		menu.Item(label).Disabled(disabled).OnClick(func() {
			v.launchOpenIn(target, req)
		})
	}
}
