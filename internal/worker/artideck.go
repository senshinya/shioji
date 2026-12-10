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
	"shioji/internal/protocol"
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

func artideckExpandedEnv() []string {
	home, _ := os.UserHomeDir()
	extra := []string{"/opt/homebrew/bin", "/usr/local/bin"}
	if home != "" {
		extra = append([]string{filepath.Join(home, ".local", "bin"), filepath.Join(home, ".npm-global", "bin")}, extra...)
	}
	current := os.Getenv("PATH")
	parts := append(extra, filepath.SplitList(current)...)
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
	env := os.Environ()
	out := make([]string, 0, len(env)+1)
	replaced := false
	for _, entry := range env {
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

func lookPathExpanded(names ...string) string {
	if override := strings.TrimSpace(os.Getenv("SHIOJI_ARTIDECK_BIN")); override != "" && (slices.Contains(names, "adeck") || slices.Contains(names, "ryugi")) {
		if info, err := os.Stat(override); err == nil && !info.IsDir() {
			return override
		}
	}
	home, _ := os.UserHomeDir()
	dirs := []string{}
	if home != "" {
		dirs = append(dirs, filepath.Join(home, ".local", "bin"), filepath.Join(home, ".npm-global", "bin"))
	}
	dirs = append(dirs, "/opt/homebrew/bin", "/usr/local/bin")
	dirs = append(dirs, filepath.SplitList(os.Getenv("PATH"))...)
	for _, name := range names {
		for _, dir := range dirs {
			if dir == "" {
				continue
			}
			cand := filepath.Join(dir, name)
			if info, err := os.Stat(cand); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
				return cand
			}
		}
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	return ""
}

func runArtideckCmd(ctx context.Context, dir, bin string, args ...string) (string, error) {
	cmd := artideckCommand(ctx, dir, bin, args...)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func artideckCommand(ctx context.Context, dir, bin string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, bin, args...)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Env = artideckExpandedEnv()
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
	if err := json.Unmarshal(raw, &info); err != nil || info.Port <= 0 {
		return artideckServerInfo{}, "", false
	}
	alive := false
	if info.PID > 0 {
		if err := syscall.Kill(info.PID, 0); err == nil || errors.Is(err, syscall.EPERM) {
			alive = true
		}
	}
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

func (s *Server) artideckStatus() (protocol.ArtideckStatus, error) {
	var st protocol.ArtideckStatus
	ctx, cancel := context.WithTimeout(s.ctx, 6*time.Second)
	defer cancel()

	if nodeBin := lookPathExpanded("node"); nodeBin != "" {
		if out, err := runArtideckCmd(ctx, "", nodeBin, "--version"); err == nil {
			st.NodeVersion, st.NodeOK = parseNodeVersionOK(out)
		}
	}

	cli := lookPathExpanded("adeck", "ryugi")
	if cli != "" {
		st.Installed = true
		st.CLIPath = cli
		if out, err := runArtideckCmd(ctx, "", cli, "--version"); err == nil {
			if fields := strings.Fields(out); len(fields) != 0 {
				st.CLIVersion = strings.TrimPrefix(fields[len(fields)-1], "v")
			}
		}
		if out, err := runArtideckCmd(ctx, "", cli, "config", "--json"); err == nil {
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
				st.AutoPublish = string(value) == "true" || string(value) == `"on"`
			}
		}
		inspectArtideckCallbacks(ctx, cli, &st)
	} else if st.NodeOK {
		st.InstallTargets = artideckInstallTargets(ctx)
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
	st.AgentBrowser = lookPathExpanded("agent-browser") != ""

	return st, nil
}

func (s *Server) resolveArtideckProjectDir(workspaceID, projectDir string) string {
	if strings.TrimSpace(projectDir) != "" {
		return filepath.Clean(projectDir)
	}
	if strings.TrimSpace(workspaceID) == "" {
		return ""
	}
	snap, err := s.store.Snapshot()
	if err != nil {
		return ""
	}
	for _, ws := range snap.Workspaces {
		if ws.ID == workspaceID && len(ws.Folders) > 0 {
			return filepath.Clean(ws.Folders[0])
		}
	}
	return ""
}

func (s *Server) artideckEnsureHub(in protocol.ArtideckHubInput) (protocol.ArtideckHubResult, error) {
	cli := lookPathExpanded("adeck", "ryugi")
	if cli == "" {
		return protocol.ArtideckHubResult{}, errors.New("当前设备尚未安装 Artideck CLI（adeck）")
	}
	projectDir := s.resolveArtideckProjectDir(in.WorkspaceID, in.ProjectDir)

	ctx, cancel := context.WithTimeout(s.ctx, 25*time.Second)
	defer cancel()

	if in.Restart {
		_, _ = runArtideckCmd(ctx, projectDir, cli, "stop")
		time.Sleep(150 * time.Millisecond)
	}

	info, key, alive := readArtideckServerInfo()
	needStart := !alive || info.Port <= 0 || in.Artifact != "" || projectDir != ""
	var openURL string
	if needStart {
		args := []string{"start", "--background", "--no-open", "--host", "127.0.0.1"}
		if projectDir != "" {
			args = append(args, "--project-dir", projectDir)
		}
		if strings.TrimSpace(in.Artifact) != "" {
			args = append(args, "--artifact", strings.TrimSpace(in.Artifact))
		}
		out, err := runArtideckCmd(ctx, projectDir, cli, args...)
		if err != nil {
			return protocol.ArtideckHubResult{}, fmt.Errorf("启动 Artideck Hub 失败：%s", firstNonEmptyLine(out, err.Error()))
		}
		for _, line := range strings.Split(out, "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "Open:") {
				openURL = strings.TrimSpace(strings.TrimPrefix(line, "Open:"))
				break
			}
		}
		info, key, alive = readArtideckServerInfo()
	}

	if !alive || info.Port <= 0 {
		return protocol.ArtideckHubResult{}, errors.New("Artideck Hub 未能进入运行状态")
	}

	res := protocol.ArtideckHubResult{
		Port:        info.Port,
		Key:         key,
		Version:     info.Version,
		HubHost:     info.Host,
		HubURLHost:  info.URLHost,
		CloudOrigin: info.CloudOrigin,
	}
	if openURL != "" {
		if u, err := url.Parse(openURL); err == nil {
			res.Path = u.Path
			if qk := u.Query().Get("key"); qk != "" && res.Key == "" {
				res.Key = qk
			}
			segs := strings.Split(strings.Trim(u.Path, "/"), "/")
			if len(segs) >= 2 {
				res.ArtifactID = segs[1]
			}
		}
	}
	if res.Path == "" && strings.TrimSpace(in.Artifact) != "" && projectDir != "" {
		typ, slug, ok := strings.Cut(strings.TrimSpace(in.Artifact), "/")
		if ok {
			if idBytes, err := os.ReadFile(filepath.Join(projectDir, ".artideck", "artifacts", typ, slug, ".artifact-id")); err == nil {
				aid := strings.TrimSpace(string(idBytes))
				if aid != "" {
					res.ArtifactID = aid
					res.Path = "/" + typ + "/" + aid
				}
			}
		}
	}
	return res, nil
}

var knownArtideckTypes = []string{
	"artboard", "document", "verify", "whiteboard", "html", "slides", "report", "storyboard",
}

func (s *Server) artideckList(q protocol.ArtideckListQuery) (protocol.ArtideckListResult, error) {
	projectDir := s.resolveArtideckProjectDir(q.WorkspaceID, q.ProjectDir)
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

	// Read optional business module vocabulary from <projectDir>/.artideck/modules.json.
	moduleCounts := map[string]int{}
	var vocab struct {
		Modules []protocol.ArtideckModule `json:"modules"`
	}
	if raw, err := os.ReadFile(filepath.Join(projectDir, ".artideck", "modules.json")); err == nil {
		_ = json.Unmarshal(raw, &vocab)
	}

	// Scan <projectDir>/.artideck/artifacts/<type>/<slug>/ directly on disk.
	artifactsRoot := filepath.Join(projectDir, ".artideck", "artifacts")
	for _, typ := range knownArtideckTypes {
		typeDir := filepath.Join(artifactsRoot, typ)
		entries, err := os.ReadDir(typeDir)
		if err != nil {
			continue
		}
		for _, ent := range entries {
			if !ent.IsDir() || strings.HasPrefix(ent.Name(), ".") {
				continue
			}
			slug := ent.Name()
			itemDir := filepath.Join(typeDir, slug)
			item := scanArtideckArtifactDir(artifactsRoot, typ, slug, itemDir)
			for _, m := range item.Modules {
				moduleCounts[m]++
			}
			res.Items = append(res.Items, item)
		}
	}

	sort.Slice(res.Items, func(i, j int) bool {
		if res.Items[i].ModifiedAt != res.Items[j].ModifiedAt {
			return res.Items[i].ModifiedAt > res.Items[j].ModifiedAt
		}
		return res.Items[i].Artifact < res.Items[j].Artifact
	})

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

func scanArtideckArtifactDir(artifactsRoot, typ, slug, dir string) protocol.ArtideckArtifact {
	item := protocol.ArtideckArtifact{
		Artifact: typ + "/" + slug,
		Type:     typ,
		Slug:     slug,
		Title:    slug,
	}
	if raw, err := os.ReadFile(filepath.Join(dir, ".artifact-id")); err == nil {
		item.ArtifactID = strings.TrimSpace(string(raw))
		if item.ArtifactID != "" {
			item.Path = "/" + typ + "/" + item.ArtifactID
		}
	}

	var latest time.Time
	updateMod := func(p string) {
		if info, err := os.Stat(p); err == nil && info.ModTime().After(latest) {
			latest = info.ModTime()
		}
	}
	updateMod(dir)

	var previewCandidate string

	// Read title, summary, pages, board count, and preview image candidate per artifact type.
	switch typ {
	case "artboard":
		p := filepath.Join(dir, "canvas.json")
		updateMod(p)
		if raw, err := os.ReadFile(p); err == nil {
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
				// Prefer a deterministic raster image board (e.g. verify PNG) as preview thumbnail.
				var imgSrcs []string
				for _, b := range doc.Boards {
					if b.Type == "image" && b.Src != "" {
						ext := strings.ToLower(filepath.Ext(b.Src))
						if ext == ".png" || ext == ".jpg" || ext == ".jpeg" {
							imgSrcs = append(imgSrcs, b.Src)
						}
					}
				}
				sort.Strings(imgSrcs)
				if len(imgSrcs) > 0 {
					previewCandidate = filepath.Join(dir, filepath.FromSlash(imgSrcs[0]))
				}
			}
		}
	case "document":
		p := filepath.Join(dir, "doc.xml")
		updateMod(p)
		if raw, err := os.ReadFile(p); err == nil {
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
		cand := filepath.Join(artifactsRoot, ".state", "whiteboard", slug, "render.png")
		if _, err := os.Stat(cand); err == nil {
			previewCandidate = cand
		}
		fallthrough
	default:
		for _, cand := range []string{"meta.json", "properties.json", "index.json", "verify.json", "report.json", "slides.json", "storyboard.json", "scene.json"} {
			p := filepath.Join(dir, cand)
			updateMod(p)
			if raw, err := os.ReadFile(p); err == nil {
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

	if raw, err := os.ReadFile(filepath.Join(dir, "properties.json")); err == nil {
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
	warnPath := filepath.Join(artifactsRoot, ".state", typ, slug, "warnings.json")
	if raw, err := os.ReadFile(warnPath); err == nil {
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
	if previewCandidate == "" {
		stateDir := filepath.Join(artifactsRoot, ".state", typ, slug)
		for _, fname := range []string{"render.png", "preview.png", "thumbnail.png", "preview.jpg", "thumbnail.jpg"} {
			cand := filepath.Join(stateDir, fname)
			if _, err := os.Stat(cand); err == nil {
				previewCandidate = cand
				break
			}
		}
	}

	// Encode a small JPEG preview thumbnail when a real raster exists.
	if previewCandidate != "" {
		if b64 := encodeArtideckPreviewJPEG(previewCandidate, 280); b64 != "" {
			item.PreviewJPEG = b64
		}
	}

	// Count open/unread comment threads if comments.json exists.
	if raw, err := os.ReadFile(filepath.Join(dir, "comments.json")); err == nil {
		updateMod(filepath.Join(dir, "comments.json"))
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
	return item
}

func truncateSummary(s string, maxRunes int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes-1]) + "…"
}

func encodeArtideckPreviewJPEG(path string, maxWidth int) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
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

	var bin string
	var args []string
	var command string
	if in.Update {
		bin = lookPathExpanded("adeck", "ryugi")
		if bin == "" {
			return protocol.ArtideckInstallResult{}, errors.New("未找到已安装的 adeck CLI")
		}
		args = []string{"update"}
		command = "adeck"
	} else {
		bin = lookPathExpanded("npx")
		if bin == "" {
			return protocol.ArtideckInstallResult{}, errors.New("未找到 Node.js / npx（要求 Node.js ≥ 20.12），请先安装 Node.js")
		}
		mode := strings.TrimSpace(in.Mode)
		if mode != "full" {
			mode = "artifacts"
		}
		targets := in.Harnesses
		if len(targets) == 0 {
			for _, target := range artideckInstallTargets(ctx) {
				targets = append(targets, target.ID)
			}
		}
		if len(targets) == 0 {
			targets = []string{"none"}
		}
		args = []string{"-y", "artideck", "install", "--mode", mode, "--harness", strings.Join(targets, ",")}
		command = "npx"
	}

	cmdDesc := command + " " + strings.Join(args, " ")
	report, output, err := runArtideckReport(ctx, bin, append(args, "--json")...)
	// Even a partial install may have written the CLI.
	if cli := lookPathExpanded("adeck", "ryugi"); cli != "" {
		_, _ = runArtideckCmd(ctx, "", cli, "config", "--auto-publish", "off")
	}

	st, _ := s.artideckStatus()
	res := protocol.ArtideckInstallResult{
		Status:  st,
		Command: cmdDesc,
		Log:     trimTail(output, 4000),
	}
	if err != nil {
		action := "安装"
		if in.Update {
			action = "更新"
		}
		return res, fmt.Errorf("Artideck %s失败：%s", action, report.failure(output, err))
	}
	return res, nil
}

func (s *Server) artideckConfig(in protocol.ArtideckConfigInput) (protocol.ArtideckStatus, error) {
	cli := lookPathExpanded("adeck", "ryugi")
	if cli == "" {
		return protocol.ArtideckStatus{}, errors.New("当前设备尚未安装 Artideck CLI（adeck）")
	}
	ctx, cancel := context.WithTimeout(s.ctx, 10*time.Second)
	defer cancel()
	if in.AutoPublish != nil {
		val := "off"
		if *in.AutoPublish {
			val = "on"
		}
		if out, err := runArtideckCmd(ctx, "", cli, "config", "--auto-publish", val); err != nil {
			return protocol.ArtideckStatus{}, fmt.Errorf("更新 Artideck 配置失败：%s", firstNonEmptyLine(out, err.Error()))
		}
	}
	return s.artideckStatus()
}

func (s *Server) artideckPreviewOpen(in protocol.ArtideckPreviewInput) (protocol.ArtideckPreviewResult, error) {
	rawURL := strings.TrimSpace(in.URL)
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return protocol.ArtideckPreviewResult{}, errors.New("预览地址必须是有效的本地 HTTP(S) URL")
	}
	host := strings.ToLower(u.Hostname())
	if host != "localhost" && host != "127.0.0.1" && host != "::1" {
		return protocol.ArtideckPreviewResult{}, errors.New("Live Preview 仅允许代理目标设备本机环回地址")
	}
	cli := lookPathExpanded("adeck", "ryugi")
	if cli == "" {
		return protocol.ArtideckPreviewResult{}, errors.New("当前设备尚未安装 Artideck CLI（adeck）")
	}
	projectDir := s.resolveArtideckProjectDir(in.WorkspaceID, in.ProjectDir)
	hub, err := s.artideckEnsureHub(protocol.ArtideckHubInput{WorkspaceID: in.WorkspaceID, ProjectDir: projectDir})
	if err != nil {
		return protocol.ArtideckPreviewResult{}, err
	}
	previewID := strings.TrimSpace(in.ID)
	if previewID == "" {
		previewID = "dev"
	}
	ctx, cancel := context.WithTimeout(s.ctx, 15*time.Second)
	defer cancel()
	args := []string{"preview", "open", "--url", rawURL, "--id", previewID}
	if projectDir != "" {
		args = append(args, "--project-dir", projectDir)
	}
	out, err := runArtideckCmd(ctx, projectDir, cli, args...)
	if err != nil {
		return protocol.ArtideckPreviewResult{}, fmt.Errorf("启动 Live Preview 失败：%s", firstNonEmptyLine(out, err.Error()))
	}
	return protocol.ArtideckPreviewResult{
		ID:   previewID,
		Port: hub.Port,
		Key:  hub.Key,
		Path: "/preview/" + url.PathEscape(previewID),
		URL:  rawURL,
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

	artideckThumbCacheMu sync.Mutex
	artideckThumbCache   = map[string]artideckCachedThumb{}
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
	return encodeArtideckPreviewJPEG(outPNG, maxWidth)
}

func (s *Server) artideckThumbnail(q protocol.ArtideckThumbQuery) (protocol.ArtideckThumbResult, error) {
	path := strings.TrimSpace(q.Path)
	projectDir := s.resolveArtideckProjectDir(q.WorkspaceID, q.ProjectDir)
	if path == "" && strings.TrimSpace(q.Artifact) != "" && projectDir != "" {
		if typ, slug, ok := strings.Cut(strings.TrimSpace(q.Artifact), "/"); ok {
			if idBytes, err := os.ReadFile(filepath.Join(projectDir, ".artideck", "artifacts", typ, slug, ".artifact-id")); err == nil {
				if aid := strings.TrimSpace(string(idBytes)); aid != "" {
					path = "/" + typ + "/" + aid
				}
			}
		}
	}
	if path == "" {
		return protocol.ArtideckThumbResult{}, nil
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}

	artideckThumbCacheMu.Lock()
	if cached, ok := artideckThumbCache[path]; ok && time.Since(cached.at) < 30*time.Second {
		artideckThumbCacheMu.Unlock()
		return cached.res, nil
	}
	artideckThumbCacheMu.Unlock()

	res := protocol.ArtideckThumbResult{Path: path}

	// Tier 1: Fetch real live SVG thumbnail directly from Artideck Local Hub (/api/thumbnail<path>.svg).
	if info, key, alive := readArtideckServerInfo(); alive && info.Port > 0 {
		ctx, cancel := context.WithTimeout(s.ctx, 8*time.Second)
		defer cancel()
		thumbURL := fmt.Sprintf("http://127.0.0.1:%d/api/thumbnail%s.svg", info.Port, path)
		if key != "" {
			thumbURL += "?key=" + url.QueryEscape(key)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, thumbURL, nil)
		if err == nil {
			resp, err := (&http.Client{Timeout: 6 * time.Second}).Do(req)
			if err == nil {
				defer resp.Body.Close()
				if resp.StatusCode == http.StatusOK {
					raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
					if readErr == nil && strings.Contains(string(raw), "<svg") {
						svgStr := string(raw)
						res.LightJPEG = rasterizeSVGToJPEG(ctx, resolveArtideckThumbnailSVG(svgStr, false), 560)
						res.DarkJPEG = rasterizeSVGToJPEG(ctx, resolveArtideckThumbnailSVG(svgStr, true), 560)
					}
				}
			}
		}
	}

	// Tier 2: Fall back to real on-disk raster if Hub wasn't reachable.
	if res.LightJPEG == "" && projectDir != "" && strings.TrimSpace(q.Artifact) != "" {
		if typ, slug, ok := strings.Cut(strings.TrimSpace(q.Artifact), "/"); ok {
			dir := filepath.Join(projectDir, ".artideck", "artifacts", typ, slug)
			scanned := scanArtideckArtifactDir(filepath.Join(projectDir, ".artideck", "artifacts"), typ, slug, dir)
			if scanned.PreviewJPEG != "" {
				res.LightJPEG = scanned.PreviewJPEG
				res.DarkJPEG = scanned.PreviewJPEG
			}
		}
	}

	if res.LightJPEG != "" || res.DarkJPEG != "" {
		artideckThumbCacheMu.Lock()
		if len(artideckThumbCache) > 64 {
			clear(artideckThumbCache)
		}
		artideckThumbCache[path] = artideckCachedThumb{at: time.Now(), res: res}
		artideckThumbCacheMu.Unlock()
	}
	return res, nil
}
