package worker

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	_ "image/png"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/image/draw"
	"shioji/internal/portforward"
	"shioji/internal/protocol"
	"shioji/internal/systemexec"
)

const (
	maxArtideckMetaFileBytes    = 2 << 20 // 2 MiB max for JSON/XML metadata files
	maxArtideckIDFileBytes      = 256
	maxArtideckSourceImageBytes = 4 << 20 // 4 MiB max source raster image
	maxArtideckImageDimension   = 8192
	maxArtideckImagePixels      = 25_000_000
	defaultArtideckListLimit    = 120
	maxArtideckListLimit        = 200
	maxArtideckListPreviewBytes = 512 * 1024
	maxArtideckThumbCacheItems  = 64
	maxArtideckIDIndexItems     = 512
)

var (
	artideckSlugPattern    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
	artideckCLISlugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	artideckIDPattern      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)
)

type artideckServerInfo struct {
	Type        string `json:"type"`
	URL         string `json:"url"`
	Port        int    `json:"port"`
	Version     string `json:"version"`
	PID         int    `json:"pid"`
	Host        string `json:"host"`
	URLHost     string `json:"urlHost"`
	CloudOrigin string `json:"cloudOrigin"`
}

func artideckHomeDir() string {
	if env := strings.TrimSpace(os.Getenv("SHIOJI_ARTIDECK_HOME")); env != "" {
		return env
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".artideck")
}

type nvmVersion struct {
	major  int
	minor  int
	patch  int
	name   string
	binDir string
}

func parseNVMSemver(raw string) (major, minor, patch int, ok bool) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(strings.TrimPrefix(s, "v"), "V")
	if idx := strings.IndexAny(s, "-+"); idx >= 0 {
		s = s[:idx]
	}
	parts := strings.Split(s, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return 0, 0, 0, false
	}
	var err error
	if major, err = strconv.Atoi(parts[0]); err != nil || major < 0 {
		return 0, 0, 0, false
	}
	if minor, err = strconv.Atoi(parts[1]); err != nil || minor < 0 {
		return 0, 0, 0, false
	}
	if len(parts) == 3 {
		if patch, err = strconv.Atoi(parts[2]); err != nil || patch < 0 {
			return 0, 0, 0, false
		}
	}
	return major, minor, patch, true
}

func isExecutableFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}

func readNVMAlias(nvmDir, name string) (string, bool) {
	name = strings.TrimSpace(name)
	if name == "" || strings.Contains(name, "\\") {
		return "", false
	}
	rel := filepath.Clean(filepath.FromSlash(name))
	if !filepath.IsLocal(rel) || rel == "." {
		return "", false
	}
	aliasPath := filepath.Join(nvmDir, "alias", rel)
	info, err := os.Stat(aliasPath)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 256 {
		return "", false
	}
	raw, err := os.ReadFile(aliasPath)
	if err != nil {
		return "", false
	}
	line := firstNonEmptyLine(string(raw), "")
	return line, line != ""
}

func matchNVMVersionSpec(installed []nvmVersion, spec string) (string, bool) {
	s := strings.TrimSpace(spec)
	s = strings.TrimPrefix(strings.TrimPrefix(s, "v"), "V")
	if idx := strings.IndexAny(s, "-+"); idx >= 0 {
		s = s[:idx]
	}
	parts := strings.Split(s, ".")
	if len(parts) < 1 || len(parts) > 3 {
		return "", false
	}
	nums := make([]int, len(parts))
	for i, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return "", false
		}
		nums[i] = n
	}
	for _, v := range installed {
		if v.major != nums[0] {
			continue
		}
		if len(nums) >= 2 && v.minor != nums[1] {
			continue
		}
		if len(nums) == 3 && v.patch != nums[2] {
			continue
		}
		return v.binDir, true
	}
	return "", false
}

// nvmNodeBinDir resolves the default (or highest installed) Node.js bin
// directory inside an nvm installation so background workers can still execute
// #!/usr/bin/env node launchers when nvm is lazy-loaded or login-shell capture
// times out.
func nvmNodeBinDir(nvmDir string) (string, bool) {
	nvmDir = strings.TrimSpace(nvmDir)
	if nvmDir == "" || !filepath.IsAbs(nvmDir) {
		return "", false
	}
	versionsDir := filepath.Join(nvmDir, "versions", "node")
	entries, err := os.ReadDir(versionsDir)
	if err != nil {
		return "", false
	}
	installed := make([]nvmVersion, 0, len(entries))
	for _, ent := range entries {
		binDir := filepath.Join(versionsDir, ent.Name(), "bin")
		if !isExecutableFile(filepath.Join(binDir, "node")) {
			continue
		}
		major, minor, patch, ok := parseNVMSemver(ent.Name())
		if !ok {
			continue
		}
		installed = append(installed, nvmVersion{
			major:  major,
			minor:  minor,
			patch:  patch,
			name:   ent.Name(),
			binDir: binDir,
		})
	}
	if len(installed) == 0 {
		return "", false
	}
	sort.Slice(installed, func(i, j int) bool {
		if installed[i].major != installed[j].major {
			return installed[i].major > installed[j].major
		}
		if installed[i].minor != installed[j].minor {
			return installed[i].minor > installed[j].minor
		}
		if installed[i].patch != installed[j].patch {
			return installed[i].patch > installed[j].patch
		}
		return installed[i].name > installed[j].name
	})

	if target, ok := readNVMAlias(nvmDir, "default"); ok {
		seen := map[string]bool{}
		for range 8 {
			if target == "" || seen[target] {
				break
			}
			seen[target] = true
			switch strings.ToLower(target) {
			case "system":
				return installed[0].binDir, true
			case "node", "stable", "iojs":
				return installed[0].binDir, false
			}
			if next, ok := readNVMAlias(nvmDir, target); ok {
				target = next
				continue
			}
			if binDir, ok := matchNVMVersionSpec(installed, target); ok {
				return binDir, false
			}
			break
		}
	}
	return installed[0].binDir, false
}

var artideckCLINames = []string{"adeck", "artideck", "ryugi"}

func buildArtideckEnv(base []string) []string { return buildDeviceNodeEnv(base) }
func buildDeviceNodeEnv(base []string) []string {
	home := strings.TrimSpace(systemexec.EnvironmentValue(base, "HOME"))
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	var userLocal []string
	if home != "" {
		userLocal = []string{
			filepath.Join(home, ".local", "bin"),
			filepath.Join(home, ".npm-global", "bin"),
		}
	}
	var nvmBins []string
	if nvmBin := strings.TrimSpace(systemexec.EnvironmentValue(base, "NVM_BIN")); filepath.IsAbs(nvmBin) && isExecutableFile(filepath.Join(nvmBin, "node")) {
		nvmBins = append(nvmBins, nvmBin)
	}
	nvmDir := strings.TrimSpace(systemexec.EnvironmentValue(base, "NVM_DIR"))
	if !filepath.IsAbs(nvmDir) && home != "" {
		nvmDir = filepath.Join(home, ".nvm")
	}
	nvmDefaultBin, preferSystem := nvmNodeBinDir(nvmDir)
	if nvmDefaultBin != "" {
		nvmBins = append(nvmBins, nvmDefaultBin)
	}

	existing := filepath.SplitList(systemexec.EnvironmentValue(base, "PATH"))
	systemExtra := []string{"/opt/homebrew/bin", "/usr/local/bin"}

	parts := make([]string, 0, len(userLocal)+len(existing)+len(nvmBins)+len(systemExtra))
	parts = append(parts, userLocal...)
	parts = append(parts, existing...)
	if !preferSystem {
		parts = append(parts, nvmBins...)
	}
	parts = append(parts, systemExtra...)
	if preferSystem {
		parts = append(parts, nvmBins...)
	}

	seen := map[string]bool{}
	clean := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		clean = append(clean, p)
	}
	newPath := strings.Join(clean, string(os.PathListSeparator))

	out := make([]string, 0, len(base)+1)
	replaced := false
	for _, entry := range base {
		if strings.HasPrefix(entry, "PATH=") {
			out = append(out, "PATH="+newPath)
			replaced = true
			continue
		}
		out = append(out, entry)
	}
	if !replaced {
		out = append(out, "PATH="+newPath)
	}
	return out
}

func artideckEnv(ctx context.Context) []string {
	fast := buildArtideckEnv(os.Environ())
	if artideckLookPath(fast, "node") != "" && artideckLookPath(fast, artideckCLINames...) != "" {
		return fast
	}
	env, _ := systemexec.Environment(ctx, nil)
	return buildArtideckEnv(env)
}

func artideckLookPath(env []string, names ...string) string {
	if override := strings.TrimSpace(os.Getenv("SHIOJI_ARTIDECK_BIN")); override != "" && (slices.Contains(names, "adeck") || slices.Contains(names, "artideck") || slices.Contains(names, "ryugi")) {
		if info, err := os.Stat(override); err == nil && !info.IsDir() {
			return override
		}
	}
	for _, name := range names {
		if p, err := systemexec.LookPath(name, env); err == nil {
			return p
		}
	}
	return ""
}

func runArtideckCmd(ctx context.Context, env []string, dir, bin string, args ...string) (string, error) {
	cmd := artideckCommand(ctx, env, dir, bin, args...)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func artideckCommand(ctx context.Context, env []string, dir, bin string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, bin, args...)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = 200 * time.Millisecond
	return cmd
}

func parseNodeVersionOK(raw string) (string, bool) {
	v := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(raw), "v"))
	if v == "" {
		return "", false
	}
	parts := strings.Split(v, ".")
	if len(parts) < 2 {
		return "v" + v, false
	}
	major, err1 := strconv.Atoi(parts[0])
	minor, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil {
		return "v" + v, false
	}
	ok := major > 20 || (major == 20 && minor >= 12)
	return "v" + v, ok
}

// Use only the Hub's bind address. URLHost is for display and can point
// outside the device. Wildcard listeners are reachable over loopback.
func (info artideckServerInfo) target() portforward.Target {
	host := strings.TrimSpace(info.Host)
	switch host {
	case "", "localhost", "0.0.0.0":
		host = "127.0.0.1"
	case "::":
		host = "::1"
	}
	return portforward.Target{Host: host, Port: info.Port}
}

func (info artideckServerInfo) dial(ctx context.Context, target portforward.Target) (net.Conn, error) {
	if info.PID <= 0 {
		return nil, errors.New("Artideck Hub 进程无效")
	}
	if err := syscall.Kill(info.PID, 0); err != nil && !errors.Is(err, syscall.EPERM) {
		return nil, err
	}
	ip := net.ParseIP(target.Host)
	if ip == nil || ip.IsUnspecified() || ip.IsMulticast() {
		return nil, errors.New("Artideck Hub 监听地址无效")
	}
	// Bind the source to the same address on every connection. If the
	// interface disappears, never send authenticated traffic to a LAN peer.
	d := net.Dialer{LocalAddr: &net.TCPAddr{IP: ip}}
	return d.DialContext(ctx, "tcp", target.Address())
}

func (info artideckServerInfo) reachable() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	conn, err := info.dial(ctx, info.target())
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// Existing desktop and mobile clients dial 127.0.0.1 on the owning device.
// Keep a single worker-scoped loopback forward for a specific LAN/IPv6 bind.
// Called under artideckHubMu.
func (s *Server) artideckLoopbackPort(ctx context.Context, info artideckServerInfo) (int, error) {
	target := info.target()
	if target.Host == "127.0.0.1" {
		return info.Port, nil
	}
	if s.artideckForward == nil {
		s.artideckForward = portforward.New(s.ctx, nil)
	}
	// Leave the original port free for a Hub restart on loopback or a wildcard.
	mapping, err := s.artideckForward.Create(ctx, portforward.Request{
		DeviceID: s.store.DeviceID(), Target: target, AutoPort: true,
	}, info.dial)
	if err != nil {
		return 0, fmt.Errorf("连接 Artideck Hub 失败：%w", err)
	}
	return mapping.LocalPort, nil
}

func (s *Server) resetArtideckHub() {
	if s.artideckForward != nil {
		s.artideckForward.Close()
		s.artideckForward = nil
	}
	s.artideckRegisteredDirs = nil
	s.artideckHubPID = 0
	s.artideckHubTarget = portforward.Target{}
}

func readArtideckServerInfo() (artideckServerInfo, string, bool) {
	root := artideckHomeDir()
	if root == "" {
		return artideckServerInfo{}, "", false
	}
	raw, err := os.ReadFile(filepath.Join(root, "server", "server-info"))
	if err != nil {
		return artideckServerInfo{}, "", false
	}
	var info artideckServerInfo
	if err := json.Unmarshal(raw, &info); err != nil || info.Port <= 0 || info.Port > 65535 {
		return artideckServerInfo{}, "", false
	}
	alive := info.reachable()
	key := ""
	if keyRaw, err := os.ReadFile(filepath.Join(root, "server", "key")); err == nil {
		key = strings.TrimSpace(string(keyRaw))
	}
	if key == "" && info.URL != "" {
		if u, err := url.Parse(info.URL); err == nil {
			key = u.Query().Get("key")
		}
	}
	return info, key, alive
}

func isValidArtideckType(typ string) bool {
	return slices.Contains(knownArtideckTypes, typ)
}

func isValidArtideckSlug(slug string) bool {
	if !artideckSlugPattern.MatchString(slug) {
		return false
	}
	return slug != "." && slug != ".." && !strings.Contains(slug, "..")
}

func parseArtideckArtifactRef(raw string) (string, string, bool) {
	raw = strings.TrimSpace(raw)
	typ, slug, ok := strings.Cut(raw, "/")
	if !ok || strings.Contains(slug, "/") {
		return "", "", false
	}
	if !isValidArtideckType(typ) || !isValidArtideckSlug(slug) {
		return "", "", false
	}
	return typ, slug, true
}

func parseArtideckPath(raw string) (string, string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.ContainsAny(raw, "?#\\") {
		return "", "", false
	}
	trimmed := strings.TrimPrefix(raw, "/")
	typ, id, ok := strings.Cut(trimmed, "/")
	if !ok || strings.Contains(id, "/") {
		return "", "", false
	}
	if !isValidArtideckType(typ) || !artideckIDPattern.MatchString(id) {
		return "", "", false
	}
	return typ, id, true
}

func readRegularFileUnderRoot(root *os.Root, rel string, maxBytes int64) ([]byte, time.Time, error) {
	clean := filepath.Clean(filepath.FromSlash(rel))
	if !filepath.IsLocal(clean) || clean == "." {
		return nil, time.Time{}, errors.New("文件路径超出允许范围")
	}
	f, err := root.OpenFile(clean, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, time.Time{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, time.Time{}, err
	}
	if !info.Mode().IsRegular() {
		return nil, time.Time{}, errors.New("仅允许读取普通文件")
	}
	if info.Size() > maxBytes {
		return nil, time.Time{}, errors.New("文件超出允许大小")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, time.Time{}, err
	}
	if int64(len(data)) > maxBytes {
		return nil, time.Time{}, errors.New("文件超出允许大小")
	}
	return data, info.ModTime(), nil
}

func readArtideckArtifactID(artifactsRoot *os.Root, typ, slug string) string {
	if artifactsRoot == nil || !isValidArtideckType(typ) || !isValidArtideckSlug(slug) {
		return ""
	}
	raw, _, err := readRegularFileUnderRoot(artifactsRoot, filepath.Join(typ, slug, ".artifact-id"), maxArtideckIDFileBytes)
	if err != nil {
		return ""
	}
	aid := strings.TrimSpace(string(raw))
	if !artideckIDPattern.MatchString(aid) {
		return ""
	}
	return aid
}

func sameCleanPath(a, b string) bool {
	ca, cb := filepath.Clean(a), filepath.Clean(b)
	if ca == cb {
		return true
	}
	ra, errA := filepath.EvalSymlinks(ca)
	rb, errB := filepath.EvalSymlinks(cb)
	return errA == nil && errB == nil && ra == rb
}

const (
	artideckStatusProbeTimeout = 4 * time.Second
)

func (s *Server) artideckStatus(q protocol.ArtideckStatusQuery) (protocol.ArtideckStatus, error) {
	var st protocol.ArtideckStatus
	ctx, cancel := context.WithTimeout(s.ctx, 10*time.Second)
	defer cancel()
	env := artideckEnv(ctx)

	cli := artideckLookPath(env, artideckCLINames...)
	if cli != "" {
		st.Installed = true
		st.CLIPath = cli
	}
	if info, _, alive := readArtideckServerInfo(); alive {
		st.HubRunning = true
		st.HubPort = info.Port
		st.HubPID = info.PID
		st.HubVersion = info.Version
		st.HubHost = info.Host
		st.HubURLHost = info.URLHost
		st.CloudOrigin = info.CloudOrigin
	}
	if q.Quick {
		return st, nil
	}

	var (
		mu         sync.Mutex
		wg         sync.WaitGroup
		nodeVer    string
		nodeOK     bool
		cliVer     string
		autoPub    bool
		installTgt []protocol.ArtideckInstallTarget
	)

	if nodeBin := artideckLookPath(env, "node"); nodeBin != "" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			probe, probeCancel := context.WithTimeout(ctx, artideckStatusProbeTimeout)
			defer probeCancel()
			if out, err := runArtideckCmd(probe, env, "", nodeBin, "--version"); err == nil {
				v, ok := parseNodeVersionOK(out)
				mu.Lock()
				nodeVer, nodeOK = v, ok
				mu.Unlock()
			}
		}()
	}

	if cli != "" {
		wg.Add(2)
		go func() {
			defer wg.Done()
			probe, probeCancel := context.WithTimeout(ctx, artideckStatusProbeTimeout)
			defer probeCancel()
			if out, err := runArtideckCmd(probe, env, "", cli, "--version"); err == nil {
				if fields := strings.Fields(out); len(fields) != 0 {
					mu.Lock()
					cliVer = strings.TrimPrefix(fields[len(fields)-1], "v")
					mu.Unlock()
				}
			}
		}()
		go func() {
			defer wg.Done()
			probe, probeCancel := context.WithTimeout(ctx, artideckStatusProbeTimeout)
			defer probeCancel()
			if out, err := runArtideckCmd(probe, env, "", cli, "config", "--json"); err == nil {
				var cfg struct {
					Data struct {
						AutoPublish json.RawMessage `json:"autoPublish"`
						Effective   json.RawMessage `json:"effective"`
					} `json:"data"`
				}
				if json.Unmarshal([]byte(out), &cfg) == nil {
					value := cfg.Data.Effective
					if len(value) == 0 || string(value) == "null" {
						value = cfg.Data.AutoPublish
					}
					mu.Lock()
					autoPub = string(value) == "true" || string(value) == `"on"`
					mu.Unlock()
				}
			}
		}()
	} else {
		wg.Add(1)
		go func() {
			defer wg.Done()
			targets := artideckInstallTargets(ctx, env)
			mu.Lock()
			installTgt = targets
			mu.Unlock()
		}()
	}

	wg.Wait()
	st.NodeVersion = nodeVer
	st.NodeOK = nodeOK
	if cli != "" {
		st.CLIVersion = cliVer
		st.AutoPublish = autoPub
	} else if st.NodeOK {
		st.InstallTargets = installTgt
	}
	st.AgentBrowser = artideckLookPath(env, "agent-browser") != ""

	return st, nil
}

func (s *Server) resolveArtideckProjectDir(workspaceID, sessionID, projectDir string) (string, error) {
	workspaceID = strings.TrimSpace(workspaceID)
	sessionID = strings.TrimSpace(sessionID)
	projectDir = strings.TrimSpace(projectDir)

	if workspaceID == "" && sessionID == "" && projectDir == "" {
		return "", nil
	}
	if s.store == nil {
		return "", errors.New("工作区存储不可用")
	}

	if workspaceID == "" && sessionID != "" {
		rec, err := s.store.SessionRecord(sessionID)
		if err != nil {
			return "", err
		}
		workspaceID = rec.WorkspaceID
	}

	if workspaceID != "" {
		roots, _, err := s.referenceScope(protocol.GitQuery{WorkspaceID: workspaceID, SessionID: sessionID})
		if err != nil {
			return "", err
		}
		if len(roots) == 0 {
			return "", errors.New("工作区没有可用目录")
		}
		if projectDir != "" {
			for _, r := range roots {
				if sameCleanPath(projectDir, r) {
					return filepath.Clean(r), nil
				}
			}
			return "", errors.New("项目目录不属于当前工作区或会话")
		}
		return filepath.Clean(roots[0]), nil
	}

	// Only ProjectDir was provided: require exact match against a registered non-archived workspace or session directory.
	snap, err := s.store.Snapshot()
	if err != nil {
		return "", err
	}
	for _, ws := range snap.Workspaces {
		if ws.Archived {
			continue
		}
		for _, folder := range ws.Folders {
			if sameCleanPath(projectDir, folder) {
				return filepath.Clean(folder), nil
			}
		}
	}
	for _, sess := range snap.Sessions {
		if sess.Archived {
			continue
		}
		if sess.Context.CWD != "" && sameCleanPath(projectDir, sess.Context.CWD) {
			return filepath.Clean(sess.Context.CWD), nil
		}
		for _, extra := range sess.Context.AdditionalDirectories {
			if sameCleanPath(projectDir, extra) {
				return filepath.Clean(extra), nil
			}
		}
	}
	return "", errors.New("项目目录未在已注册工作区中")
}

func (s *Server) artideckEnsureHub(in protocol.ArtideckHubInput) (protocol.ArtideckHubResult, error) {
	ctx, cancel := context.WithTimeout(s.ctx, 25*time.Second)
	defer cancel()
	env := artideckEnv(ctx)
	cli := artideckLookPath(env, artideckCLINames...)
	if cli == "" {
		return protocol.ArtideckHubResult{}, errors.New("当前设备尚未安装 Artideck CLI（adeck）")
	}
	projectDir, err := s.resolveArtideckProjectDir(in.WorkspaceID, in.SessionID, in.ProjectDir)
	if err != nil {
		return protocol.ArtideckHubResult{}, err
	}
	artifactRef := strings.TrimSpace(in.Artifact)
	var artifactTyp, artifactSlug string
	if artifactRef != "" {
		var ok bool
		artifactTyp, artifactSlug, ok = parseArtideckArtifactRef(artifactRef)
		if !ok {
			return protocol.ArtideckHubResult{}, errors.New("产物标识格式无效")
		}
		// Older clients passed a Hub URL's opaque ID as --artifact. Only
		// resolve it through the owning project's .artifact-id files.
		if !artideckCLISlugPattern.MatchString(artifactSlug) {
			if projectDir == "" || !artideckIDPattern.MatchString(artifactSlug) {
				return protocol.ArtideckHubResult{}, errors.New("产物标识格式无效")
			}
			root, err := os.OpenRoot(filepath.Join(projectDir, ".artideck", "artifacts"))
			if err != nil {
				return protocol.ArtideckHubResult{}, errors.New("无法读取当前项目的 Artideck 产物目录")
			}
			artifactSlug, _, ok = s.resolveArtideckArtifactCached(projectDir, root, artifactTyp, artifactSlug, "")
			_ = root.Close()
			if !ok || !artideckCLISlugPattern.MatchString(artifactSlug) {
				return protocol.ArtideckHubResult{}, errors.New("当前项目中未找到该 Artideck 链接对应的产物")
			}
		}
		artifactRef = artifactTyp + "/" + artifactSlug
	}

	s.artideckHubMu.Lock()
	defer s.artideckHubMu.Unlock()

	info, key, alive := readArtideckServerInfo()
	prevInfo, prevAlive := info, alive
	if in.Restart || !alive || info.PID != s.artideckHubPID || info.target() != s.artideckHubTarget {
		s.resetArtideckHub()
	}
	if in.Restart {
		stopOut, stopErr := runArtideckCmd(ctx, env, projectDir, cli, "stop")
		if prevAlive {
			deadline := time.Now().Add(2 * time.Second)
			for time.Now().Before(deadline) {
				if !prevInfo.reachable() {
					break
				}
				time.Sleep(50 * time.Millisecond)
			}
			if stopErr != nil && prevInfo.reachable() {
				return protocol.ArtideckHubResult{}, fmt.Errorf("停止 Artideck Hub 失败：%s", firstNonEmptyLine(stopOut, stopErr.Error()))
			}
		}
		info, key, alive = readArtideckServerInfo()
	}
	alreadyRegistered := projectDir == "" || s.artideckRegisteredDirs[projectDir]
	needStart := !alive || info.Port <= 0 || in.Restart || artifactRef != "" || !alreadyRegistered
	var openURL string
	if needStart {
		args := []string{"start", "--background", "--no-open", "--json"}
		// With no address flags the CLI inherits the running Hub's listener.
		// An explicit restart must carry those settings across the stop.
		if in.Restart && prevAlive {
			if prevInfo.Host != "" {
				args = append(args, "--host", prevInfo.Host)
			}
			if prevInfo.URLHost != "" {
				args = append(args, "--url-host", prevInfo.URLHost)
			}
		} else if !alive {
			args = append(args, "--host", "127.0.0.1")
		}
		if projectDir != "" {
			args = append(args, "--project-dir", projectDir)
		}
		if artifactRef != "" {
			args = append(args, "--artifact", artifactRef)
		}
		report, output, err := runArtideckReport(ctx, env, cli, args...)
		if err != nil {
			return protocol.ArtideckHubResult{}, fmt.Errorf("启动 Artideck Hub 失败：%s", report.failure(output, err))
		}
		openURL = report.Data.URL
		if openURL == "" {
			for _, line := range strings.Split(output, "\n") {
				if link, found := strings.CutPrefix(strings.TrimSpace(line), "Open:"); found {
					openURL = strings.TrimSpace(link)
					break
				}
			}
		}
		info, key, alive = readArtideckServerInfo()
		if !alive && info.Port > 0 {
			deadline := time.Now().Add(1500 * time.Millisecond)
			for time.Now().Before(deadline) {
				info, key, alive = readArtideckServerInfo()
				if alive {
					break
				}
				time.Sleep(50 * time.Millisecond)
			}
		}
	}

	if !alive || info.Port <= 0 {
		s.resetArtideckHub()
		return protocol.ArtideckHubResult{}, errors.New("Artideck Hub 未能进入运行状态")
	}
	if s.artideckHubPID != info.PID || s.artideckHubTarget != info.target() {
		s.resetArtideckHub()
		s.artideckHubPID = info.PID
		s.artideckHubTarget = info.target()
	}
	port, err := s.artideckLoopbackPort(ctx, info)
	if err != nil {
		return protocol.ArtideckHubResult{}, err
	}
	if projectDir != "" {
		if s.artideckRegisteredDirs == nil {
			s.artideckRegisteredDirs = map[string]bool{}
		}
		s.artideckRegisteredDirs[projectDir] = true
	}

	res := protocol.ArtideckHubResult{
		Port:         port,
		ListenerPort: info.Port,
		Key:          key,
		Version:      info.Version,
		HubHost:      info.Host,
		HubURLHost:   info.URLHost,
		CloudOrigin:  info.CloudOrigin,
	}
	if openURL != "" {
		if u, err := url.Parse(openURL); err == nil {
			if pTyp, pID, ok := parseArtideckPath(u.Path); ok {
				res.Path = "/" + pTyp + "/" + pID
				res.ArtifactID = pID
			} else if strings.HasPrefix(u.Path, "/preview/") {
				res.Path = u.Path
			}
			if qk := u.Query().Get("key"); qk != "" && res.Key == "" {
				res.Key = qk
			}
		}
	}
	if res.Path == "" && artifactRef != "" && projectDir != "" {
		if root, err := os.OpenRoot(filepath.Join(projectDir, ".artideck", "artifacts")); err == nil {
			if aid := readArtideckArtifactID(root, artifactTyp, artifactSlug); aid != "" {
				res.ArtifactID = aid
				res.Path = "/" + artifactTyp + "/" + aid
			}
			_ = root.Close()
		}
	}
	return res, nil
}

var knownArtideckTypes = []string{
	"artboard", "document", "verify", "whiteboard", "html", "slides", "report", "storyboard",
}

type scannedArtideckArtifact struct {
	item             protocol.ArtideckArtifact
	previewRelInRoot string
}

func (s *Server) artideckList(q protocol.ArtideckListQuery) (protocol.ArtideckListResult, error) {
	projectDir, err := s.resolveArtideckProjectDir(q.WorkspaceID, q.SessionID, q.ProjectDir)
	if err != nil {
		return protocol.ArtideckListResult{}, err
	}
	res := protocol.ArtideckListResult{
		ProjectDir: projectDir,
		Items:      []protocol.ArtideckArtifact{},
	}
	if info, _, alive := readArtideckServerInfo(); alive {
		res.HubRunning = true
		res.HubPort = info.Port
	}
	if projectDir == "" {
		return res, nil
	}

	limit := q.Limit
	if limit <= 0 {
		limit = defaultArtideckListLimit
	}
	if limit > maxArtideckListLimit {
		limit = maxArtideckListLimit
	}

	artideckDirRoot, err := os.OpenRoot(filepath.Join(projectDir, ".artideck"))
	if err != nil {
		return res, nil
	}
	defer artideckDirRoot.Close()

	// Read optional business module vocabulary from <projectDir>/.artideck/modules.json.
	moduleCounts := map[string]int{}
	var vocab struct {
		Modules []protocol.ArtideckModule `json:"modules"`
	}
	if raw, _, err := readRegularFileUnderRoot(artideckDirRoot, "modules.json", maxArtideckMetaFileBytes); err == nil {
		_ = json.Unmarshal(raw, &vocab)
	}

	artifactsRoot, err := artideckDirRoot.OpenRoot("artifacts")
	if err != nil {
		res.Modules = vocab.Modules
		return res, nil
	}
	defer artifactsRoot.Close()

	var scanned []scannedArtideckArtifact
	for _, typ := range knownArtideckTypes {
		typeDirFile, err := artifactsRoot.Open(typ)
		if err != nil {
			continue
		}
		entries, err := typeDirFile.ReadDir(maxArtideckListLimit + 1)
		_ = typeDirFile.Close()
		if err != nil {
			continue
		}
		for _, ent := range entries {
			if !ent.IsDir() || strings.HasPrefix(ent.Name(), ".") || !isValidArtideckSlug(ent.Name()) {
				continue
			}
			slug := ent.Name()
			sItem := scanArtideckArtifactUnderRoot(artifactsRoot, typ, slug)
			for _, m := range sItem.item.Modules {
				moduleCounts[m]++
			}
			scanned = append(scanned, sItem)
		}
	}

	sort.Slice(scanned, func(i, j int) bool {
		if scanned[i].item.ModifiedAt != scanned[j].item.ModifiedAt {
			return scanned[i].item.ModifiedAt > scanned[j].item.ModifiedAt
		}
		return scanned[i].item.Artifact < scanned[j].item.Artifact
	})

	if len(scanned) > limit {
		res.Truncated = true
		scanned = scanned[:limit]
	}

	previewBudget := maxArtideckListPreviewBytes
	for i := range scanned {
		if previewBudget > 0 && scanned[i].previewRelInRoot != "" {
			if b64 := encodeArtideckPreviewJPEGFromRoot(artifactsRoot, scanned[i].previewRelInRoot, 280); b64 != "" && len(b64) <= previewBudget {
				scanned[i].item.PreviewJPEG = b64
				previewBudget -= len(b64)
			}
		}
		if scanned[i].item.ArtifactID != "" && scanned[i].item.Slug != "" {
			s.rememberArtideckSlug(projectDir, scanned[i].item.Type, scanned[i].item.ArtifactID, scanned[i].item.Slug)
		}
		res.Items = append(res.Items, scanned[i].item)
	}

	for i := range vocab.Modules {
		vocab.Modules[i].Count = moduleCounts[vocab.Modules[i].ID]
	}
	res.Modules = vocab.Modules
	return res, nil
}

var (
	xmlTitlePattern = regexp.MustCompile(`<title[^>]*>([^<]+)</title>|<h1[^>]*>([^<]+)</h1>`)
	xmlParaPattern  = regexp.MustCompile(`(?s)<p[^>]*>(.*?)</p>`)
	xmlTagStrip     = regexp.MustCompile(`<[^>]+>`)
)

func scanArtideckArtifactUnderRoot(artifactsRoot *os.Root, typ, slug string) scannedArtideckArtifact {
	item := protocol.ArtideckArtifact{
		Artifact: typ + "/" + slug,
		Type:     typ,
		Slug:     slug,
		Title:    slug,
	}
	if aid := readArtideckArtifactID(artifactsRoot, typ, slug); aid != "" {
		item.ArtifactID = aid
		item.Path = "/" + typ + "/" + aid
	}

	relDir := filepath.Join(typ, slug)
	var latest time.Time
	recordMod := func(t time.Time) {
		if t.After(latest) {
			latest = t
		}
	}
	if fi, err := artifactsRoot.Lstat(relDir); err == nil {
		recordMod(fi.ModTime())
	}

	var previewRel string

	switch typ {
	case "artboard":
		if raw, mod, err := readRegularFileUnderRoot(artifactsRoot, filepath.Join(relDir, "canvas.json"), maxArtideckMetaFileBytes); err == nil {
			recordMod(mod)
			var doc struct {
				Title string `json:"title"`
				Pages []struct {
					ID   string `json:"id"`
					Name string `json:"name"`
				} `json:"pages"`
				Boards map[string]struct {
					Type  string `json:"type"`
					Src   string `json:"src"`
					Title string `json:"title"`
				} `json:"boards"`
				Groups map[string]struct {
					Choose bool `json:"choose"`
					Verify bool `json:"verify"`
				} `json:"groups"`
				Notes map[string]struct {
					Kind        string `json:"kind"`
					Description string `json:"description"`
					Text        string `json:"text"`
				} `json:"notes"`
			}
			if json.Unmarshal(raw, &doc) == nil {
				if strings.TrimSpace(doc.Title) != "" {
					item.Title = strings.TrimSpace(doc.Title)
				}
				for _, pg := range doc.Pages {
					if pg.ID != "" {
						name := strings.TrimSpace(pg.Name)
						if name == "" {
							name = pg.ID
						}
						item.Pages = append(item.Pages, protocol.ArtideckPageRef{ID: pg.ID, Name: name})
					}
				}
				item.BoardCount = len(doc.Boards)
				for _, g := range doc.Groups {
					if g.Choose {
						item.PendingChoices++
					}
					if g.Verify {
						item.PendingVerify++
					}
				}
				for _, nt := range doc.Notes {
					if nt.Kind == "title" && strings.TrimSpace(nt.Description) != "" {
						item.Summary = truncateSummary(nt.Description, 110)
						break
					}
				}
				var imgSrcs []string
				for _, b := range doc.Boards {
					if b.Type == "image" && b.Src != "" {
						cleanSrc := filepath.Clean(filepath.FromSlash(b.Src))
						if !filepath.IsLocal(cleanSrc) || cleanSrc == "." {
							continue
						}
						ext := strings.ToLower(filepath.Ext(cleanSrc))
						if ext == ".png" || ext == ".jpg" || ext == ".jpeg" {
							imgSrcs = append(imgSrcs, cleanSrc)
						}
					}
				}
				sort.Strings(imgSrcs)
				if len(imgSrcs) > 0 {
					previewRel = filepath.Join(relDir, imgSrcs[0])
				}
			}
		}
	case "document":
		if raw, mod, err := readRegularFileUnderRoot(artifactsRoot, filepath.Join(relDir, "doc.xml"), maxArtideckMetaFileBytes); err == nil {
			recordMod(mod)
			if m := xmlTitlePattern.FindSubmatch(raw); len(m) > 0 {
				t := strings.TrimSpace(string(m[1]))
				if t == "" && len(m) > 2 {
					t = strings.TrimSpace(string(m[2]))
				}
				if t != "" {
					item.Title = t
				}
			}
			if pm := xmlParaPattern.FindSubmatch(raw); len(pm) > 1 {
				plain := strings.Join(strings.Fields(xmlTagStrip.ReplaceAllString(string(pm[1]), " ")), " ")
				if plain != "" {
					item.Summary = truncateSummary(plain, 110)
				}
			}
		}
	case "whiteboard":
		cand := filepath.Join(".state", "whiteboard", slug, "render.png")
		if fi, err := artifactsRoot.Lstat(cand); err == nil && fi.Mode().IsRegular() {
			previewRel = cand
		}
		fallthrough
	default:
		for _, cand := range []string{"meta.json", "properties.json", "index.json", "verify.json", "report.json", "slides.json", "storyboard.json", "scene.json"} {
			if raw, mod, err := readRegularFileUnderRoot(artifactsRoot, filepath.Join(relDir, cand), maxArtideckMetaFileBytes); err == nil {
				recordMod(mod)
				var meta struct {
					Title       string   `json:"title"`
					Description string   `json:"description"`
					Summary     string   `json:"summary"`
					Modules     []string `json:"modules"`
				}
				if json.Unmarshal(raw, &meta) == nil {
					if strings.TrimSpace(meta.Title) != "" && item.Title == slug {
						item.Title = strings.TrimSpace(meta.Title)
					}
					if item.Summary == "" {
						if s := strings.TrimSpace(meta.Summary); s != "" {
							item.Summary = truncateSummary(s, 110)
						} else if d := strings.TrimSpace(meta.Description); d != "" {
							item.Summary = truncateSummary(d, 110)
						}
					}
					if len(meta.Modules) > 0 && len(item.Modules) == 0 {
						item.Modules = meta.Modules
					}
				}
			}
		}
	}

	if raw, _, err := readRegularFileUnderRoot(artifactsRoot, filepath.Join(relDir, "properties.json"), maxArtideckMetaFileBytes); err == nil {
		var props struct {
			Title   string   `json:"title"`
			Modules []string `json:"modules"`
		}
		if json.Unmarshal(raw, &props) == nil {
			if strings.TrimSpace(props.Title) != "" && item.Title == slug {
				item.Title = strings.TrimSpace(props.Title)
			}
			if len(props.Modules) > 0 {
				item.Modules = props.Modules
			}
		}
	}

	// Read server-owned Check warnings state if available.
	warnRel := filepath.Join(".state", typ, slug, "warnings.json")
	if raw, _, err := readRegularFileUnderRoot(artifactsRoot, warnRel, maxArtideckMetaFileBytes); err == nil {
		var w struct {
			Warnings []any `json:"warnings"`
			Pending  []any `json:"pending"`
		}
		if json.Unmarshal(raw, &w) == nil {
			switch {
			case len(w.Warnings) > 0:
				item.CheckState = "issues"
			case len(w.Pending) > 0:
				item.CheckState = "pending"
			default:
				item.CheckState = "clean"
			}
		}
	}

	// Check server-owned rendered preview images if no media board thumbnail was found.
	if previewRel == "" {
		stateRel := filepath.Join(".state", typ, slug)
		for _, fname := range []string{"render.png", "preview.png", "thumbnail.png", "preview.jpg", "thumbnail.jpg"} {
			cand := filepath.Join(stateRel, fname)
			if fi, err := artifactsRoot.Lstat(cand); err == nil && fi.Mode().IsRegular() {
				previewRel = cand
				break
			}
		}
	}

	// Count open/unread comment threads if comments.json exists.
	if raw, mod, err := readRegularFileUnderRoot(artifactsRoot, filepath.Join(relDir, "comments.json"), maxArtideckMetaFileBytes); err == nil {
		recordMod(mod)
		var doc struct {
			Threads []struct {
				Status string `json:"status"`
			} `json:"threads"`
		}
		if json.Unmarshal(raw, &doc) == nil {
			for _, th := range doc.Threads {
				if th.Status == "" || th.Status == "open" {
					item.UnreadComments++
				}
			}
		}
	}

	if !latest.IsZero() {
		item.ModifiedAt = latest.UTC().Format(time.RFC3339)
	}
	return scannedArtideckArtifact{
		item:             item,
		previewRelInRoot: previewRel,
	}
}

func truncateSummary(s string, maxRunes int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes-1]) + "…"
}

func encodeArtideckPreviewJPEGFromRoot(root *os.Root, rel string, maxWidth int) string {
	if root == nil {
		return ""
	}
	clean := filepath.Clean(filepath.FromSlash(rel))
	if !filepath.IsLocal(clean) || clean == "." {
		return ""
	}
	f, err := root.OpenFile(clean, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_NOCTTY, 0)
	if err != nil {
		return ""
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxArtideckSourceImageBytes {
		return ""
	}
	cfg, _, err := image.DecodeConfig(f)
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 ||
		cfg.Width > maxArtideckImageDimension || cfg.Height > maxArtideckImageDimension ||
		int64(cfg.Width)*int64(cfg.Height) > maxArtideckImagePixels {
		return ""
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return ""
	}
	img, _, err := image.Decode(f)
	if err != nil {
		return ""
	}
	b := img.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 {
		return ""
	}
	w, h := b.Dx(), b.Dy()
	if w > maxWidth {
		h = max(1, h*maxWidth/w)
		w = maxWidth
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.ApproxBiLinear.Scale(dst, dst.Bounds(), img, b, draw.Src, nil)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 78}); err != nil || buf.Len() > 32*1024 {
		return ""
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

func (s *Server) artideckInstall(in protocol.ArtideckInstallInput) (protocol.ArtideckInstallResult, error) {
	if !s.artideckInstallMu.TryLock() {
		return protocol.ArtideckInstallResult{}, errors.New("此设备正在安装或更新 Artideck")
	}
	defer s.artideckInstallMu.Unlock()

	ctx, cancel := context.WithTimeout(s.ctx, 3*time.Minute)
	defer cancel()
	env := artideckEnv(ctx)

	var bin string
	var args []string
	var command string
	if in.Update {
		bin = artideckLookPath(env, artideckCLINames...)
		if bin == "" {
			return protocol.ArtideckInstallResult{}, errors.New("未找到已安装的 adeck CLI")
		}
		projectDir := artideckUpdateProjectDir(env)
		if !filepath.IsAbs(projectDir) || filepath.Clean(projectDir) == "/" {
			return protocol.ArtideckInstallResult{}, errors.New("找不到 Artideck 更新所需的本机目录")
		}
		args = []string{"update", "--project-dir", projectDir}
		command = "adeck"
	} else {
		bin = artideckLookPath(env, "npx")
		if bin == "" {
			return protocol.ArtideckInstallResult{}, errors.New("未找到 Node.js / npx（要求 Node.js ≥ 20.12），请先安装 Node.js")
		}
		mode := strings.TrimSpace(in.Mode)
		if mode == "" {
			mode = "artifacts"
		}
		if mode != "artifacts" && mode != "full" {
			return protocol.ArtideckInstallResult{}, fmt.Errorf("不支持的 Artideck 安装模式：%s", mode)
		}
		var targets []string
		if len(in.Harnesses) == 0 {
			for _, target := range artideckInstallTargets(ctx, env) {
				targets = append(targets, target.ID)
			}
		} else {
			codexConfigured := codexArtideckConfigured()
			seen := map[string]bool{}
			for _, raw := range in.Harnesses {
				id := strings.TrimSpace(raw)
				if !isValidArtideckInstallHarness(id) {
					return protocol.ArtideckInstallResult{}, fmt.Errorf("不支持的 Artideck 安装目标：%s", id)
				}
				if id == "codex" && codexConfigured {
					continue
				}
				if !seen[id] {
					seen[id] = true
					targets = append(targets, id)
				}
			}
		}
		if len(targets) == 0 {
			targets = []string{"none"}
		}
		args = []string{"-y", "artideck", "install", "--mode", mode, "--harness", strings.Join(targets, ",")}
		command = "npx"
	}

	cmdDesc := command + " " + strings.Join(args, " ")
	report, output, err := runArtideckReport(ctx, env, bin, append(args, "--json")...)
	// Even a partial install may have written the CLI; enforce default local-only mode and report failure explicitly.
	var warning string
	if cli := artideckLookPath(env, artideckCLINames...); cli != "" {
		if cfgOut, cfgErr := runArtideckCmd(ctx, env, "", cli, "config", "--auto-publish", "off"); cfgErr != nil {
			warning = fmt.Sprintf("未能确认关闭默认自动发布：%s", firstNonEmptyLine(cfgOut, cfgErr.Error()))
		}
	}

	st, _ := s.artideckStatus(protocol.ArtideckStatusQuery{})
	res := protocol.ArtideckInstallResult{
		Status:  st,
		Command: cmdDesc,
		Log:     trimTail(output, 4000),
		Warning: warning,
	}
	if err != nil {
		action := "安装"
		if in.Update {
			action = "更新"
		}
		// Return structured result with res.Error so Command, Log, and partial Status reach the client over the wire.
		res.Error = fmt.Sprintf("Artideck %s失败：%s", action, report.failure(output, err))
		return res, nil
	}
	return res, nil
}

func (s *Server) artideckConfig(in protocol.ArtideckConfigInput) (protocol.ArtideckStatus, error) {
	ctx, cancel := context.WithTimeout(s.ctx, 10*time.Second)
	defer cancel()
	env := artideckEnv(ctx)
	cli := artideckLookPath(env, artideckCLINames...)
	if cli == "" {
		return protocol.ArtideckStatus{}, errors.New("当前设备尚未安装 Artideck CLI（adeck）")
	}
	if in.AutoPublish != nil {
		val := "off"
		if *in.AutoPublish {
			val = "on"
		}
		if out, err := runArtideckCmd(ctx, env, "", cli, "config", "--auto-publish", val); err != nil {
			return protocol.ArtideckStatus{}, fmt.Errorf("更新 Artideck 配置失败：%s", firstNonEmptyLine(out, err.Error()))
		}
	}
	return s.artideckStatus(protocol.ArtideckStatusQuery{})
}

func (s *Server) artideckPreviewOpen(in protocol.ArtideckPreviewInput) (protocol.ArtideckPreviewResult, error) {
	rawURL := strings.TrimSpace(in.URL)
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
		return protocol.ArtideckPreviewResult{}, errors.New("预览地址必须是有效的本地 HTTP(S) URL")
	}
	host := strings.ToLower(u.Hostname())
	if host != "localhost" && host != "127.0.0.1" && host != "::1" {
		return protocol.ArtideckPreviewResult{}, errors.New("Live Preview 仅允许代理目标设备本机环回地址")
	}
	if portStr := u.Port(); portStr != "" {
		if p, pErr := strconv.Atoi(portStr); pErr != nil || p <= 0 || p > 65535 {
			return protocol.ArtideckPreviewResult{}, errors.New("预览端口无效")
		}
	}
	previewID := strings.TrimSpace(in.ID)
	if previewID == "" {
		previewID = "dev"
	}
	if !artideckIDPattern.MatchString(previewID) {
		return protocol.ArtideckPreviewResult{}, errors.New("预览标识仅允许字母、数字、下划线和连字符")
	}
	env := artideckEnv(s.ctx)
	cli := artideckLookPath(env, artideckCLINames...)
	if cli == "" {
		return protocol.ArtideckPreviewResult{}, errors.New("当前设备尚未安装 Artideck CLI（adeck）")
	}
	projectDir, err := s.resolveArtideckProjectDir(in.WorkspaceID, in.SessionID, in.ProjectDir)
	if err != nil {
		return protocol.ArtideckPreviewResult{}, err
	}
	hub, err := s.artideckEnsureHub(protocol.ArtideckHubInput{
		WorkspaceID: in.WorkspaceID,
		SessionID:   in.SessionID,
		ProjectDir:  projectDir,
	})
	if err != nil {
		return protocol.ArtideckPreviewResult{}, err
	}
	ctx, cancel := context.WithTimeout(s.ctx, 15*time.Second)
	defer cancel()
	args := []string{"preview", "open", "--url", rawURL, "--id", previewID}
	if projectDir != "" {
		args = append(args, "--project-dir", projectDir)
	}
	out, err := runArtideckCmd(ctx, env, projectDir, cli, args...)
	if err != nil {
		return protocol.ArtideckPreviewResult{}, fmt.Errorf("启动 Live Preview 失败：%s", firstNonEmptyLine(out, err.Error()))
	}
	return protocol.ArtideckPreviewResult{
		ID:           previewID,
		Port:         hub.Port,
		ListenerPort: hub.ListenerPort,
		Key:          hub.Key,
		Path:         "/preview/" + url.PathEscape(previewID),
		URL:          rawURL,
	}, nil
}

func firstNonEmptyLine(text, fallback string) string {
	for _, line := range strings.Split(text, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			return t
		}
	}
	return fallback
}

func trimTail(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[len(s)-maxLen:]
}

var (
	svgStyleBlockPattern = regexp.MustCompile(`(?s)<style[^>]*>(.*?)</style>`)
	svgCSSVarDeclPattern = regexp.MustCompile(`(--[a-zA-Z0-9_-]+)\s*:\s*([^;}\s]+)`)
	svgCSSVarUsePattern  = regexp.MustCompile(`var\((--[a-zA-Z0-9_-]+)\)`)
)

type artideckCachedThumb struct {
	at  time.Time
	res protocol.ArtideckThumbResult
}

// resolveArtideckThumbnailSVG inlines CSS custom properties from Artideck's
// /api/thumbnail/<type>/<id>.svg for either light or dark mode so native
// rasterizers (sips / CoreGraphics) render accurate light & dark previews.
func resolveArtideckThumbnailSVG(raw string, dark bool) string {
	vars := map[string]string{}
	if m := svgStyleBlockPattern.FindStringSubmatch(raw); len(m) == 2 {
		css := m[1]
		lightPart, darkPart, hasDark := strings.Cut(css, "@media")
		for _, decl := range svgCSSVarDeclPattern.FindAllStringSubmatch(lightPart, -1) {
			vars[decl[1]] = decl[2]
		}
		if dark && hasDark {
			for _, decl := range svgCSSVarDeclPattern.FindAllStringSubmatch(darkPart, -1) {
				vars[decl[1]] = decl[2]
			}
		}
	}
	if len(vars) == 0 {
		return raw
	}
	return svgCSSVarUsePattern.ReplaceAllStringFunc(raw, func(match string) string {
		sub := svgCSSVarUsePattern.FindStringSubmatch(match)
		if len(sub) == 2 {
			if val, ok := vars[sub[1]]; ok {
				return val
			}
		}
		return "#888888"
	})
}

func rasterizeSVGToJPEG(ctx context.Context, svgText string, maxWidth int) string {
	dir, err := os.MkdirTemp("", "shioji-artideck-thumb-")
	if err != nil {
		return ""
	}
	defer os.RemoveAll(dir)
	inSVG := filepath.Join(dir, "thumb.svg")
	outPNG := filepath.Join(dir, "thumb.png")
	if err := os.WriteFile(inSVG, []byte(svgText), 0o600); err != nil {
		return ""
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/sips", "-s", "format", "png", inSVG, "--out", outPNG)
	if _, err := cmd.CombinedOutput(); err != nil {
		return ""
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return ""
	}
	defer root.Close()
	return encodeArtideckPreviewJPEGFromRoot(root, "thumb.png", maxWidth)
}

func (s *Server) lookupArtideckSlugCache(projectDir, typ, id string) string {
	if s == nil || projectDir == "" || typ == "" || id == "" {
		return ""
	}
	s.artideckThumbMu.Lock()
	slug := s.artideckIDIndex[projectDir+"|"+typ+"|"+id]
	s.artideckThumbMu.Unlock()
	return slug
}

func (s *Server) rememberArtideckSlug(projectDir, typ, id, slug string) {
	if s == nil || projectDir == "" || typ == "" || id == "" || slug == "" {
		return
	}
	s.artideckThumbMu.Lock()
	if s.artideckIDIndex == nil {
		s.artideckIDIndex = map[string]string{}
	}
	if len(s.artideckIDIndex) >= maxArtideckIDIndexItems {
		clear(s.artideckIDIndex)
	}
	s.artideckIDIndex[projectDir+"|"+typ+"|"+id] = slug
	s.artideckThumbMu.Unlock()
}

func (s *Server) forgetArtideckSlug(projectDir, typ, id string) {
	if s == nil || projectDir == "" || typ == "" || id == "" {
		return
	}
	s.artideckThumbMu.Lock()
	delete(s.artideckIDIndex, projectDir+"|"+typ+"|"+id)
	s.artideckThumbMu.Unlock()
}

func (s *Server) resolveArtideckArtifactCached(projectDir string, artifactsRoot *os.Root, typ, id, artSlug string) (string, string, bool) {
	if artSlug == "" && id != "" {
		if cachedSlug := s.lookupArtideckSlugCache(projectDir, typ, id); cachedSlug != "" {
			if slug, aid, ok := resolveArtideckArtifactInRoot(artifactsRoot, typ, id, cachedSlug); ok {
				return slug, aid, true
			}
			s.forgetArtideckSlug(projectDir, typ, id)
		}
	}
	slug, aid, ok := resolveArtideckArtifactInRoot(artifactsRoot, typ, id, artSlug)
	if ok && aid != "" && slug != "" {
		s.rememberArtideckSlug(projectDir, typ, aid, slug)
	}
	return slug, aid, ok
}

func resolveArtideckArtifactInRoot(artifactsRoot *os.Root, typ, id, slug string) (string, string, bool) {
	if artifactsRoot == nil || !isValidArtideckType(typ) {
		return "", "", false
	}
	if slug != "" {
		if !isValidArtideckSlug(slug) {
			return "", "", false
		}
		fi, err := artifactsRoot.Lstat(filepath.Join(typ, slug))
		if err != nil || !fi.IsDir() {
			return "", "", false
		}
		aid := readArtideckArtifactID(artifactsRoot, typ, slug)
		if id != "" && aid != id {
			return "", "", false
		}
		return slug, aid, true
	}
	if id == "" || !artideckIDPattern.MatchString(id) {
		return "", "", false
	}
	typeDirFile, err := artifactsRoot.Open(typ)
	if err != nil {
		return "", "", false
	}
	entries, err := typeDirFile.ReadDir(maxArtideckListLimit + 1)
	_ = typeDirFile.Close()
	if err != nil {
		return "", "", false
	}
	for _, ent := range entries {
		if !ent.IsDir() || strings.HasPrefix(ent.Name(), ".") || !isValidArtideckSlug(ent.Name()) {
			continue
		}
		if readArtideckArtifactID(artifactsRoot, typ, ent.Name()) == id {
			return ent.Name(), id, true
		}
	}
	return "", "", false
}

func fetchArtideckHubSVG(ctx context.Context, typ, id string, httpTimeout time.Duration) string {
	info, key, alive := readArtideckServerInfo()
	if !alive || info.Port <= 0 || typ == "" || id == "" {
		return ""
	}
	u := &url.URL{
		Scheme: "http",
		Host:   info.target().Address(),
		Path:   "/api/thumbnail/" + typ + "/" + id + ".svg",
	}
	if key != "" {
		qv := url.Values{}
		qv.Set("key", key)
		u.RawQuery = qv.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return ""
	}
	client := &http.Client{
		Timeout: httpTimeout,
		Transport: &http.Transport{
			DisableKeepAlives: true,
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return info.dial(ctx, info.target())
			},
		},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if err != nil || !strings.Contains(string(raw), "<svg") {
		return ""
	}
	return string(raw)
}

func (s *Server) artideckCard(q protocol.ArtideckCardQuery) (protocol.ArtideckCardResult, error) {
	projectDir, err := s.resolveArtideckProjectDir(q.WorkspaceID, q.SessionID, q.ProjectDir)
	if err != nil {
		return protocol.ArtideckCardResult{}, err
	}

	var typ, id string
	if rawPath := strings.TrimSpace(q.Path); rawPath != "" {
		var ok bool
		typ, id, ok = parseArtideckPath(rawPath)
		if !ok {
			return protocol.ArtideckCardResult{}, errors.New("产物路径无效")
		}
	}
	var artTyp, artSlug string
	if rawArt := strings.TrimSpace(q.Artifact); rawArt != "" {
		var ok bool
		artTyp, artSlug, ok = parseArtideckArtifactRef(rawArt)
		if !ok {
			return protocol.ArtideckCardResult{}, errors.New("产物标识格式无效")
		}
		if typ != "" && typ != artTyp {
			return protocol.ArtideckCardResult{}, errors.New("产物类型与路径不一致")
		}
		if typ == "" {
			typ = artTyp
		}
	}
	if typ == "" || projectDir == "" {
		return protocol.ArtideckCardResult{}, nil
	}

	artifactsRoot, err := os.OpenRoot(filepath.Join(projectDir, ".artideck", "artifacts"))
	if err != nil {
		return protocol.ArtideckCardResult{}, nil
	}
	defer artifactsRoot.Close()

	resolvedSlug, resolvedID, ok := s.resolveArtideckArtifactCached(projectDir, artifactsRoot, typ, id, artSlug)
	if !ok {
		return protocol.ArtideckCardResult{}, nil
	}

	scanned := scanArtideckArtifactUnderRoot(artifactsRoot, typ, resolvedSlug)
	meta := scanned.item
	if resolvedID != "" {
		meta.ArtifactID = resolvedID
		meta.Path = "/" + typ + "/" + resolvedID
	}
	res := protocol.ArtideckCardResult{
		Path: meta.Path,
		Meta: &meta,
	}
	if !q.IncludePreview {
		return res, nil
	}

	dark := strings.EqualFold(strings.TrimSpace(q.Theme), "dark")
	theme := "light"
	if dark {
		theme = "dark"
	}
	res.Theme = theme

	cacheKey := "card|" + projectDir + "|" + meta.Artifact + "|" + meta.Path + "|" + theme + "|" + meta.ModifiedAt
	s.artideckThumbMu.Lock()
	if cached, hit := s.artideckThumbCache[cacheKey]; hit && time.Since(cached.at) < 30*time.Second {
		s.artideckThumbMu.Unlock()
		if dark {
			res.PreviewJPEG = cached.res.DarkJPEG
		} else {
			res.PreviewJPEG = cached.res.LightJPEG
		}
		return res, nil
	}
	s.artideckThumbMu.Unlock()

	if resolvedID != "" {
		// Short bounded budget so a slow/stalled Hub never holds back metadata or disk preview.
		ctx, cancel := context.WithTimeout(s.ctx, 4500*time.Millisecond)
		defer cancel()
		if svgStr := fetchArtideckHubSVG(ctx, typ, resolvedID, 3500*time.Millisecond); svgStr != "" {
			res.PreviewJPEG = rasterizeSVGToJPEG(ctx, resolveArtideckThumbnailSVG(svgStr, dark), 560)
		}
	}
	if res.PreviewJPEG == "" && scanned.previewRelInRoot != "" {
		res.PreviewJPEG = encodeArtideckPreviewJPEGFromRoot(artifactsRoot, scanned.previewRelInRoot, 560)
	}
	if res.PreviewJPEG != "" {
		var entry protocol.ArtideckThumbResult
		if dark {
			entry.DarkJPEG = res.PreviewJPEG
		} else {
			entry.LightJPEG = res.PreviewJPEG
		}
		s.artideckThumbMu.Lock()
		if s.artideckThumbCache == nil {
			s.artideckThumbCache = map[string]artideckCachedThumb{}
		}
		if len(s.artideckThumbCache) >= maxArtideckThumbCacheItems {
			clear(s.artideckThumbCache)
		}
		s.artideckThumbCache[cacheKey] = artideckCachedThumb{at: time.Now(), res: entry}
		s.artideckThumbMu.Unlock()
	}
	return res, nil
}

func (s *Server) artideckThumbnail(q protocol.ArtideckThumbQuery) (protocol.ArtideckThumbResult, error) {
	projectDir, err := s.resolveArtideckProjectDir(q.WorkspaceID, q.SessionID, q.ProjectDir)
	if err != nil {
		return protocol.ArtideckThumbResult{}, err
	}

	var typ, id string
	if rawPath := strings.TrimSpace(q.Path); rawPath != "" {
		var ok bool
		typ, id, ok = parseArtideckPath(rawPath)
		if !ok {
			return protocol.ArtideckThumbResult{}, errors.New("缩略图路径无效")
		}
	}

	var artTyp, artSlug string
	if rawArt := strings.TrimSpace(q.Artifact); rawArt != "" {
		var ok bool
		artTyp, artSlug, ok = parseArtideckArtifactRef(rawArt)
		if !ok {
			return protocol.ArtideckThumbResult{}, errors.New("产物标识格式无效")
		}
	}

	if typ == "" && artTyp != "" && projectDir != "" {
		if root, err := os.OpenRoot(filepath.Join(projectDir, ".artideck", "artifacts")); err == nil {
			if aid := readArtideckArtifactID(root, artTyp, artSlug); aid != "" {
				typ, id = artTyp, aid
			}
			_ = root.Close()
		}
	}
	if typ == "" || id == "" {
		return protocol.ArtideckThumbResult{}, nil
	}
	canonicalPath := "/" + typ + "/" + id
	cacheKey := projectDir + "|" + canonicalPath

	s.artideckThumbMu.Lock()
	if cached, ok := s.artideckThumbCache[cacheKey]; ok && time.Since(cached.at) < 30*time.Second {
		s.artideckThumbMu.Unlock()
		return cached.res, nil
	}
	s.artideckThumbMu.Unlock()

	res := protocol.ArtideckThumbResult{Path: canonicalPath}

	// Tier 1: Fetch real live SVG thumbnail directly from Artideck Local Hub (/api/thumbnail/<type>/<id>.svg).
	ctx, cancel := context.WithTimeout(s.ctx, 8*time.Second)
	defer cancel()
	if svgStr := fetchArtideckHubSVG(ctx, typ, id, 6*time.Second); svgStr != "" {
		res.LightJPEG = rasterizeSVGToJPEG(ctx, resolveArtideckThumbnailSVG(svgStr, false), 560)
		res.DarkJPEG = rasterizeSVGToJPEG(ctx, resolveArtideckThumbnailSVG(svgStr, true), 560)
	}

	// Tier 2: Fall back to real on-disk raster inside the validated workspace artifact root if Hub wasn't reachable.
	if res.LightJPEG == "" && projectDir != "" && artTyp != "" {
		if root, err := os.OpenRoot(filepath.Join(projectDir, ".artideck", "artifacts")); err == nil {
			scanned := scanArtideckArtifactUnderRoot(root, artTyp, artSlug)
			if scanned.previewRelInRoot != "" {
				if b64 := encodeArtideckPreviewJPEGFromRoot(root, scanned.previewRelInRoot, 280); b64 != "" {
					res.LightJPEG = b64
					res.DarkJPEG = b64
				}
			}
			_ = root.Close()
		}
	}

	if res.LightJPEG != "" || res.DarkJPEG != "" {
		s.artideckThumbMu.Lock()
		if s.artideckThumbCache == nil {
			s.artideckThumbCache = map[string]artideckCachedThumb{}
		}
		if len(s.artideckThumbCache) >= maxArtideckThumbCacheItems {
			clear(s.artideckThumbCache)
		}
		s.artideckThumbCache[cacheKey] = artideckCachedThumb{at: time.Now(), res: res}
		s.artideckThumbMu.Unlock()
	}
	return res, nil
}
