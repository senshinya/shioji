package ui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	_ "image/png"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	n "github.com/egoist/mygo/ui"
	xdraw "golang.org/x/image/draw"
	"shioji/internal/app"
	"shioji/internal/conversationui"
	"shioji/internal/portforward"
	"shioji/internal/protocol"
)

const (
	maxArtideckMemoryPreviews  = 48
	maxArtideckMemoryThumbs    = 64
	maxArtideckMemorySnapshots = 48
	maxArtideckDiskSnapshots   = 64
)

type artideckStageUI struct {
	connKey        string
	workspaceID    string
	sessionID      string
	artifact       string
	kind           string
	title          string
	path           string
	page           string
	proxyURL       string
	proxyPort      int
	hubPort        int
	loading        bool
	error          string
	showingList    bool
	openSeq        uint64
	webView        *mygo.WebView
	webViewScope   string
	webViewSession *mygo.Session
	loadedURL      string
	pageLoaded     bool
	appliedDark    bool
	themeApplied   bool
	stageActive    bool
	stageBounds    n.Rect
	snapSeq        atomic.Uint64
	snapCancel     context.CancelFunc
}

func (stage *artideckStageUI) cancelPendingSnapshot() {
	if stage == nil {
		return
	}
	stage.snapSeq.Add(1)
	if stage.snapCancel != nil {
		stage.snapCancel()
		stage.snapCancel = nil
	}
}

type artideckThumbState struct {
	loading   bool
	loaded    bool
	lightJPEG string
	darkJPEG  string
}

type artideckLibraryUI struct {
	connKey      string
	workspaceID  string
	sessionID    string
	epoch        string
	listSeq      uint64
	loaded       bool
	loading      bool
	error        string
	result       protocol.ArtideckListResult
	typeFilter   string // "", "pending", or artifact type
	moduleFilter string
	search       string
	list         n.ListState
	previews     map[string]n.ImageSource
	thumbs       map[string]*artideckThumbState
	snapMu       sync.Mutex
	snapshots    map[string]n.ImageSource
	snapLoaded   map[string]bool
}

func (lib *artideckLibraryUI) previewImage(scope string, it protocol.ArtideckArtifact) n.ImageSource {
	if it.PreviewJPEG == "" {
		return nil
	}
	return lib.decodeBase64Preview(scope+"|"+it.Artifact+"|"+it.ModifiedAt, it.PreviewJPEG)
}

func (lib *artideckLibraryUI) decodeBase64Preview(cacheKey, b64 string) n.ImageSource {
	if b64 == "" {
		return nil
	}
	if lib.previews == nil {
		lib.previews = map[string]n.ImageSource{}
	}
	if cached, ok := lib.previews[cacheKey]; ok {
		return cached
	}
	if len(lib.previews) >= maxArtideckMemoryPreviews {
		clear(lib.previews)
	}
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		lib.previews[cacheKey] = nil
		return nil
	}
	src := decodeBytesToBitmap(raw)
	lib.previews[cacheKey] = src
	return src
}

func decodeBytesToBitmap(raw []byte) n.ImageSource {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 4096 || cfg.Height > 4096 {
		return nil
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil
	}
	b := img.Bounds()
	nrgba := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(nrgba, nrgba.Bounds(), img, b.Min, draw.Src)
	return n.NewBitmap(nrgba)
}

func (v *View) artideckSnapshotFile(connKey, workspaceID, sessionID, artPath, page string, dark bool) string {
	if v.StatePath == "" || artPath == "" {
		return ""
	}
	mode := "light"
	if dark {
		mode = "dark"
	}
	sum := sha256.Sum256([]byte(connKey + "|" + workspaceID + "|" + sessionID + "|" + artPath + "|" + page + "|" + mode))
	return filepath.Join(filepath.Dir(v.StatePath), "cache", "artideck-snapshots", hex.EncodeToString(sum[:12])+".jpg")
}

func pruneArtideckDiskCache(dir string, maxFiles int) {
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) <= maxFiles {
		return
	}
	type fileInfo struct {
		name string
		mod  time.Time
	}
	files := make([]fileInfo, 0, len(entries))
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		if fi, err := ent.Info(); err == nil {
			files = append(files, fileInfo{name: ent.Name(), mod: fi.ModTime()})
		}
	}
	if len(files) <= maxFiles {
		return
	}
	sort.Slice(files, func(i, j int) bool { return files[i].mod.Before(files[j].mod) })
	for i := 0; i < len(files)-maxFiles; i++ {
		_ = os.Remove(filepath.Join(dir, files[i].name))
	}
}

func artideckURLOrigin(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host)
}

// resolveArtideckCardThumb picks the highest-fidelity real preview available:
//  1. Cached real WKWebView.CapturePage() pixel snapshot (memory, hydrated asynchronously from disk)
//  2. Real Artideck Hub /api/thumbnail<path>.svg (light/dark) fetched via Worker
//  3. Real on-disk raster thumbnail (meta.PreviewJPEG)
func (v *View) resolveArtideckCardThumb(sessionID string, lk app.ArtideckLinkMatch, meta *protocol.ArtideckArtifact, dark bool) n.ImageSource {
	key := v.sessionConnectionKey(sessionID)
	wsID := v.sessionWorkspaceID(sessionID)
	lib := v.artideckLibraryFor()

	mode := "light"
	if dark {
		mode = "dark"
	}
	scope := key + "|" + wsID + "|" + sessionID
	snapKey := scope + "|" + lk.Path + "|" + lk.Page + "|" + mode

	// Tier 1: Real WKWebView pixel snapshot (memory; disk reads happen off the UI thread).
	lib.snapMu.Lock()
	if lib.snapshots == nil {
		lib.snapshots = map[string]n.ImageSource{}
	}
	if lib.snapLoaded == nil {
		lib.snapLoaded = map[string]bool{}
	}
	if img := lib.snapshots[snapKey]; img != nil {
		lib.snapMu.Unlock()
		return img
	}
	alreadyCheckedDisk := lib.snapLoaded[snapKey]
	if !alreadyCheckedDisk {
		if len(lib.snapLoaded) >= maxArtideckMemorySnapshots*3 {
			clear(lib.snapLoaded)
		}
		lib.snapLoaded[snapKey] = true
	}
	lib.snapMu.Unlock()

	if !alreadyCheckedDisk {
		if diskPath := v.artideckSnapshotFile(key, wsID, sessionID, lk.Path, lk.Page, dark); diskPath != "" {
			win := v.splitRoot().nativeWindow
			go func() {
				raw, err := os.ReadFile(diskPath)
				if err != nil || len(raw) == 0 {
					return
				}
				bmp := decodeBytesToBitmap(raw)
				if bmp == nil {
					return
				}
				lib.snapMu.Lock()
				if lib.snapshots == nil {
					lib.snapshots = map[string]n.ImageSource{}
				}
				if len(lib.snapshots) >= maxArtideckMemorySnapshots {
					clear(lib.snapshots)
				}
				lib.snapshots[snapKey] = bmp
				lib.snapMu.Unlock()
				if win != nil && !win.IsDestroyed() {
					win.Invalidate()
				}
			}()
		}
	}

	// Tier 2: Real Artideck Hub /api/thumbnail<path>.svg via Worker RPC.
	if !lk.Cloud && lk.Path != "" {
		if lib.thumbs == nil {
			lib.thumbs = map[string]*artideckThumbState{}
		}
		if len(lib.thumbs) >= maxArtideckMemoryThumbs {
			clear(lib.thumbs)
		}
		tKey := scope + "|" + lk.Path
		ts := lib.thumbs[tKey]
		if ts == nil {
			ts = &artideckThumbState{}
			lib.thumbs[tKey] = ts
		}
		if !ts.loaded && !ts.loading && v.Controller != nil {
			ds := v.deviceState(key)
			if ds != nil && ds.Connected && ds.WorkerMinor >= protocol.ArtideckMinor {
				ts.loading = true
				epoch := ds.ConnectionEpoch
				artifact := ""
				if meta != nil {
					artifact = meta.Artifact
				}
				if !v.do(app.Job{
					ConnectionID: key,
					Method:       "artideck.thumbnail",
					Input: protocol.ArtideckThumbQuery{
						WorkspaceID: wsID,
						SessionID:   sessionID,
						Artifact:    artifact,
						Path:        lk.Path,
					},
					Apply: func(_ *app.Model, body json.RawMessage, err error) {
						if v.deviceState(key).ConnectionEpoch != epoch {
							ts.loading = false
							return
						}
						ts.loading = false
						ts.loaded = true
						if err == nil {
							var res protocol.ArtideckThumbResult
							if json.Unmarshal(body, &res) == nil {
								ts.lightJPEG = res.LightJPEG
								ts.darkJPEG = res.DarkJPEG
							}
						}
					},
				}) {
					ts.loading = false
				}
			}
		}
		b64 := ts.lightJPEG
		if dark && ts.darkJPEG != "" {
			b64 = ts.darkJPEG
		}
		if b64 != "" {
			if bmp := lib.decodeBase64Preview("hub-thumb|"+tKey+"|"+mode, b64); bmp != nil {
				return bmp
			}
		}
	}

	// Tier 3: Real on-disk raster thumbnail (e.g. Verify PNG or Whiteboard render.png).
	if meta != nil && meta.PreviewJPEG != "" {
		return lib.previewImage(scope, *meta)
	}
	return nil
}

func (v *View) scheduleArtideckSnapshot(stage *artideckStageUI, dark bool) {
	if stage == nil || stage.webView == nil || stage.path == "" {
		return
	}
	stage.cancelPendingSnapshot()
	seq := stage.snapSeq.Add(1)
	snapCtx, snapCancel := context.WithCancel(context.Background())
	stage.snapCancel = snapCancel

	wv := stage.webView
	connKey := stage.connKey
	wsID := stage.workspaceID
	sessID := stage.sessionID
	artPath := stage.path
	page := stage.page
	win := v.splitRoot().nativeWindow
	lib := v.artideckLibraryFor()
	diskPath := v.artideckSnapshotFile(connKey, wsID, sessID, artPath, page, dark)
	mode := "light"
	if dark {
		mode = "dark"
	}
	snapKey := connKey + "|" + wsID + "|" + sessID + "|" + artPath + "|" + page + "|" + mode

	go func() {
		timer := time.NewTimer(1800 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-snapCtx.Done():
			return
		case <-timer.C:
		}
		if snapCtx.Err() != nil || stage.snapSeq.Load() != seq {
			return
		}
		pngBytes, err := wv.CapturePage()
		if err != nil || len(pngBytes) == 0 || snapCtx.Err() != nil || stage.snapSeq.Load() != seq {
			return
		}
		src, _, err := image.Decode(bytes.NewReader(pngBytes))
		if err != nil {
			return
		}
		b := src.Bounds()
		if b.Dx() <= 0 || b.Dy() <= 0 {
			return
		}
		w, h := b.Dx(), b.Dy()
		const maxW = 560
		if w > maxW {
			h = max(1, h*maxW/w)
			w = maxW
		}
		dst := image.NewNRGBA(image.Rect(0, 0, w, h))
		xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, b, draw.Src, nil)
		bmp := n.NewBitmap(dst)

		if snapCtx.Err() != nil || stage.snapSeq.Load() != seq {
			return
		}
		lib.snapMu.Lock()
		if lib.snapshots == nil {
			lib.snapshots = map[string]n.ImageSource{}
		}
		if len(lib.snapshots) >= maxArtideckMemorySnapshots {
			clear(lib.snapshots)
		}
		lib.snapshots[snapKey] = bmp
		lib.snapMu.Unlock()

		if diskPath != "" {
			dir := filepath.Dir(diskPath)
			if err := os.MkdirAll(dir, 0o700); err == nil {
				var buf bytes.Buffer
				if jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 82}) == nil {
					_ = os.WriteFile(diskPath, buf.Bytes(), 0o600)
					pruneArtideckDiskCache(dir, maxArtideckDiskSnapshots)
				}
			}
		}
		if win != nil && !win.IsDestroyed() {
			win.Invalidate()
		}
	}()
}

func (v *View) artideckStageFor() *artideckStageUI {
	root := v.splitRoot()
	if root.artideckStage == nil {
		root.artideckStage = &artideckStageUI{showingList: true}
	}
	return root.artideckStage
}

func (v *View) artideckLibraryFor() *artideckLibraryUI {
	root := v.splitRoot()
	if root.artideckLibrary == nil {
		root.artideckLibrary = &artideckLibraryUI{}
	}
	return root.artideckLibrary
}

func (v *View) sessionConnectionKey(sessionID string) string {
	if sessionID != "" {
		if d, ok := v.Model.Details[sessionID]; ok {
			if ws := d.Session.WorkspaceID; ws != "" {
				if key := v.workspaceConnectionKey(ws); key != "" {
					return key
				}
			}
		}
	}
	if key := v.Model.ConnectionID(); key != "" {
		return key
	}
	return "local"
}

func (v *View) workspaceConnectionKey(workspaceID string) string {
	for _, ws := range v.Model.Snapshot.Workspaces {
		if ws.ID == workspaceID {
			if ws.DeviceID == "" || ws.DeviceID == v.Model.LocalDeviceID {
				return "local"
			}
			for _, conn := range v.Model.Connections {
				if conn.DeviceID == ws.DeviceID {
					return conn.ID
				}
			}
		}
	}
	return ""
}

func (v *View) sessionWorkspaceID(sessionID string) string {
	if sessionID != "" {
		if d, ok := v.Model.Details[sessionID]; ok && d.Session.WorkspaceID != "" {
			return d.Session.WorkspaceID
		}
	}
	return v.Model.WorkspaceID
}

func (v *View) hasArtideckCapability(sessionID string) bool {
	key := v.sessionConnectionKey(sessionID)
	ds := v.deviceState(key)
	if ds == nil || ds.WorkerMinor < protocol.ArtideckMinor {
		return false
	}
	ad := v.artideckDeviceFor(key)
	// Hide the inspector tab on devices explicitly confirmed not to have Artideck installed.
	if ad.loaded && !ad.status.Installed {
		return false
	}
	return true
}

func (v *View) hasArtideckPendingBadge(sessionID string) (n.Color, bool) {
	key := v.sessionConnectionKey(sessionID)
	wsID := v.sessionWorkspaceID(sessionID)
	lib := v.artideckLibraryFor()
	if lib.connKey == key && lib.workspaceID == wsID {
		for _, it := range lib.result.Items {
			if it.UnreadComments > 0 || it.PendingChoices > 0 || it.PendingAsks > 0 || it.PendingVerify > 0 {
				return n.Hex("#ff9f0a"), true
			}
		}
	}
	stage := v.artideckStageFor()
	if stage.connKey == key && stage.proxyURL != "" && !stage.showingList {
		return n.Hex("#32d769"), true
	}
	return n.Color{}, false
}

func (v *View) refreshArtideckLibrary(sessionID string) {
	lib := v.artideckLibraryFor()
	key := v.sessionConnectionKey(sessionID)
	wsID := v.sessionWorkspaceID(sessionID)
	ds := v.deviceState(key)
	if ds == nil || !ds.Connected || ds.WorkerMinor < protocol.ArtideckMinor || v.Controller == nil {
		return
	}
	epoch := ds.ConnectionEpoch
	scopeChanged := lib.connKey != key || lib.workspaceID != wsID || lib.sessionID != sessionID || lib.epoch != epoch
	if !scopeChanged && lib.loading {
		return
	}
	if scopeChanged {
		lib.result = protocol.ArtideckListResult{}
		lib.loaded = false
	}
	lib.listSeq++
	reqSeq := lib.listSeq
	lib.connKey = key
	lib.workspaceID = wsID
	lib.sessionID = sessionID
	lib.epoch = epoch
	lib.loading = true
	lib.error = ""
	if !v.do(app.Job{
		ConnectionID: key,
		Method:       "artideck.list",
		Input: protocol.ArtideckListQuery{
			WorkspaceID: wsID,
			SessionID:   sessionID,
		},
		Apply: func(_ *app.Model, body json.RawMessage, err error) {
			if lib.listSeq != reqSeq || lib.connKey != key || lib.workspaceID != wsID || lib.sessionID != sessionID || v.deviceState(key).ConnectionEpoch != epoch {
				return
			}
			lib.loading = false
			lib.loaded = true
			if err != nil {
				lib.error = err.Error()
				return
			}
			var res protocol.ArtideckListResult
			if json.Unmarshal(body, &res) == nil {
				lib.result = res
			}
		},
	}) {
		lib.loading = false
	}
}

func artideckPrefersWideStage(kind string) bool {
	switch kind {
	case "artboard", "whiteboard", "storyboard", "slides", "preview":
		return true
	}
	return false
}

func (v *View) openArtideckCloudTarget(sessionID string, match app.ArtideckLinkMatch, title string) {
	key := v.sessionConnectionKey(sessionID)
	stage := v.artideckStageFor()
	stage.cancelPendingSnapshot()
	stage.openSeq++
	stage.connKey = key
	stage.workspaceID = v.sessionWorkspaceID(sessionID)
	stage.sessionID = sessionID
	stage.artifact = "cloud/" + match.ArtifactID
	stage.kind = "cloud"
	if title != "" {
		stage.title = title
	} else {
		stage.title = "Artideck Cloud · " + match.ArtifactID
	}
	stage.path = match.Path
	stage.page = match.Page
	stage.proxyURL = match.DisplayURL
	stage.proxyPort = 0
	stage.hubPort = 0
	stage.showingList = false
	stage.loading = false
	stage.error = ""
	if sessionID != "" {
		v.selectUnifiedInspectorTab(sessionID, "artideck")
		v.Model.Inspectors[sessionID] = true
		v.splitRoot().inspectorWide = true
	}
}

func (v *View) openArtideckTarget(sessionID, artifact, kind, title, path, page string, widen bool) {
	key := v.sessionConnectionKey(sessionID)
	wsID := v.sessionWorkspaceID(sessionID)
	stage := v.artideckStageFor()
	stage.cancelPendingSnapshot()
	stage.openSeq++
	reqSeq := stage.openSeq
	stage.connKey = key
	stage.workspaceID = wsID
	stage.sessionID = sessionID
	stage.artifact = artifact
	stage.kind = kind
	if title != "" {
		stage.title = title
	} else if artifact != "" {
		stage.title = artifact
	} else {
		stage.title = "Artideck"
	}
	stage.path = path
	stage.page = page
	stage.proxyURL = ""
	stage.showingList = false
	stage.loading = true
	stage.error = ""

	if sessionID != "" {
		v.selectUnifiedInspectorTab(sessionID, "artideck")
		v.Model.Inspectors[sessionID] = true
		if widen || artideckPrefersWideStage(kind) {
			v.splitRoot().inspectorWide = true
		}
	}

	if v.Controller == nil {
		stage.loading = false
		return
	}
	epoch := v.deviceState(key).ConnectionEpoch
	if !v.do(app.Job{
		ConnectionID: key,
		Method:       "$artideck.open",
		Input: app.ArtideckOpenInput{
			ConnectionID: key,
			DeviceID:     v.connectionDeviceID(key),
			WorkspaceID:  wsID,
			SessionID:    sessionID,
			Artifact:     artifact,
			Path:         path,
			Page:         page,
		},
		Apply: func(_ *app.Model, body json.RawMessage, err error) {
			if stage.openSeq != reqSeq || stage.connKey != key || v.deviceState(key).ConnectionEpoch != epoch {
				return
			}
			stage.loading = false
			if err != nil {
				stage.error = err.Error()
				return
			}
			var res app.ArtideckOpenResult
			if json.Unmarshal(body, &res) == nil {
				stage.proxyURL = res.ProxyURL
				stage.proxyPort = res.ProxyPort
				stage.hubPort = res.HubPort
				if res.Path != "" {
					stage.path = res.Path
				}
				ad := v.artideckDeviceFor(key)
				ad.proxyPort = res.ProxyPort
				ad.status.HubRunning = true
				ad.status.HubPort = res.HubPort
			}
		},
	}) {
		stage.loading = false
		stage.error = "设备操作繁忙，请重试"
	}
}

func (v *View) openArtideckPreviewForPort(item portforward.Mapping) {
	sessionID := v.Model.SessionID
	key := item.ConnectionID
	if key == "" {
		key = v.sessionConnectionKey(sessionID)
	}
	wsID := v.sessionWorkspaceID(sessionID)
	stage := v.artideckStageFor()
	stage.cancelPendingSnapshot()
	stage.openSeq++
	reqSeq := stage.openSeq
	stage.connKey = key
	stage.workspaceID = wsID
	stage.sessionID = sessionID
	stage.artifact = "preview/dev"
	stage.kind = "preview"
	stage.title = fmt.Sprintf("Live Preview · %s", item.Target.Address())
	stage.page = ""
	stage.proxyURL = ""
	stage.showingList = false
	stage.loading = true
	stage.error = ""

	if sessionID != "" {
		v.selectUnifiedInspectorTab(sessionID, "artideck")
		v.Model.Inspectors[sessionID] = true
		v.splitRoot().inspectorWide = true
	}

	if v.Controller == nil {
		stage.loading = false
		return
	}
	targetURL := fmt.Sprintf("http://127.0.0.1:%d", item.Target.Port)
	previewID := fmt.Sprintf("port-%d", item.Target.Port)
	epoch := v.deviceState(key).ConnectionEpoch
	if !v.do(app.Job{
		ConnectionID: key,
		Method:       "$artideck.open",
		Input: app.ArtideckOpenInput{
			ConnectionID: key,
			DeviceID:     item.DeviceID,
			WorkspaceID:  wsID,
			SessionID:    sessionID,
			PreviewURL:   targetURL,
			PreviewID:    previewID,
		},
		Apply: func(_ *app.Model, body json.RawMessage, err error) {
			if stage.openSeq != reqSeq || stage.connKey != key || v.deviceState(key).ConnectionEpoch != epoch {
				return
			}
			stage.loading = false
			if err != nil {
				stage.error = err.Error()
				return
			}
			var res app.ArtideckOpenResult
			if json.Unmarshal(body, &res) == nil {
				stage.proxyURL = res.ProxyURL
				stage.proxyPort = res.ProxyPort
				stage.hubPort = res.HubPort
				stage.path = res.Path
			}
		},
	}) {
		stage.loading = false
		stage.error = "设备操作繁忙，请重试"
	}
}

// tryOpenArtideckLink intercepts Artideck Hub / Cloud links clicked inside
// Markdown messages and opens them directly inside Shioji's embedded viewer.
func (v *View) tryOpenArtideckLink(dest string) bool {
	sessionID := v.Model.SessionID
	key := v.sessionConnectionKey(sessionID)
	ds := v.deviceState(key)
	if ds == nil || ds.WorkerMinor < protocol.ArtideckMinor {
		return false
	}
	ad := v.artideckDeviceFor(key)
	match, ok := app.MatchArtideckLink(dest, ad.status)
	if !ok {
		return false
	}
	if match.Cloud {
		v.openArtideckCloudTarget(sessionID, match, "")
		return true
	}
	v.openArtideckTarget(sessionID, match.Kind+"/"+match.ArtifactID, match.Kind, match.Kind+"/"+match.ArtifactID, match.Path, match.Page, artideckPrefersWideStage(match.Kind))
	return true
}

func applyArtideckWebViewTheme(wv *mygo.WebView, dark bool) {
	if wv == nil {
		return
	}
	mode := "light"
	if dark {
		mode = "dark"
	}
	wv.Page().Eval(fmt.Sprintf(`try{document.documentElement.dataset.theme=%q;document.documentElement.dataset.appearance=%q;}catch(_){}`, mode, mode))
}

func (v *View) syncArtideckWebView(t *n.Theme, stage *artideckStageUI) {
	if stage.proxyURL == "" || stage.showingList {
		return
	}
	win := v.splitRoot().nativeWindow
	if win == nil {
		return
	}
	origin := artideckURLOrigin(stage.proxyURL)
	modeBucket := "hub"
	if stage.kind == "cloud" || stage.kind == "preview" {
		modeBucket = stage.kind
	}
	desiredScope := stage.connKey + "|" + modeBucket + "|" + origin

	// Never reuse a WKWebView across devices, trust domains, or proxy origins.
	if stage.webView != nil && stage.webViewScope != desiredScope {
		v.closeArtideckWebView()
	}

	needsSnap := false
	if stage.webView == nil {
		session := mygo.NewEphemeralSession()
		wv, err := win.NewWebView(mygo.WebViewOptions{
			URL: stage.proxyURL,
			Page: mygo.PageOptions{
				Untrusted: true,
				Session:   session,
			},
		})
		if err != nil {
			stage.error = "无法创建内嵌视图：" + err.Error()
			return
		}
		allowedOrigin := origin
		wv.Page().OnWillNavigate(func(e *mygo.NavigateEvent) {
			if allowedOrigin != "" && artideckURLOrigin(e.URL) != allowedOrigin {
				e.PreventDefault()
			}
		})
		capturedWV := wv
		applyLoadedTheme := func() {
			if stage.webView != capturedWV {
				return
			}
			stage.pageLoaded = true
			applyArtideckWebViewTheme(capturedWV, stage.appliedDark)
			stage.themeApplied = true
		}
		wv.Page().OnDOMReady(applyLoadedTheme)
		wv.Page().OnDidFinishLoad(applyLoadedTheme)

		stage.webView = wv
		stage.webViewScope = desiredScope
		stage.webViewSession = session
		stage.loadedURL = stage.proxyURL
		stage.pageLoaded = false
		stage.appliedDark = t.Dark
		stage.themeApplied = false
		needsSnap = true
	} else if stage.loadedURL != stage.proxyURL {
		stage.webView.Page().LoadURL(stage.proxyURL)
		stage.loadedURL = stage.proxyURL
		stage.pageLoaded = false
		stage.appliedDark = t.Dark
		stage.themeApplied = false
		needsSnap = true
	}
	if stage.webView != nil && stage.appliedDark != t.Dark {
		stage.appliedDark = t.Dark
		stage.themeApplied = false
		if stage.pageLoaded {
			applyArtideckWebViewTheme(stage.webView, t.Dark)
			stage.themeApplied = true
			needsSnap = true
		}
	}
	if needsSnap {
		v.scheduleArtideckSnapshot(stage, t.Dark)
	}
}

func (v *View) artideckOwnsScroll(ev n.InputEvent) bool {
	if ev.Mods != n.Cmd {
		return false
	}
	root := v.splitRoot()
	if root.artideckStage == nil || !root.artideckStage.stageActive {
		return false
	}
	r := root.artideckStage.stageBounds
	if r.W <= 0 || r.H <= 0 {
		return false
	}
	return ev.X >= r.X && ev.X <= r.X+r.W && ev.Y >= r.Y && ev.Y <= r.Y+r.H
}

func (v *View) closeArtideckWebView() {
	if v == nil || v.artideckStage == nil {
		return
	}
	v.artideckStage.cancelPendingSnapshot()
	if v.artideckStage.webView == nil {
		return
	}
	v.artideckStage.webView.Destroy()
	v.artideckStage.webView = nil
	v.artideckStage.webViewScope = ""
	v.artideckStage.webViewSession = nil
	v.artideckStage.loadedURL = ""
	v.artideckStage.pageLoaded = false
	v.artideckStage.themeApplied = false
}

func (v *View) artideckInspectorBody(c *n.Context, t *n.Theme, sessionID string) {
	key := v.sessionConnectionKey(sessionID)
	wsID := v.sessionWorkspaceID(sessionID)
	ad := v.ensureArtideckStatusLoaded(key)
	stage := v.artideckStageFor()
	stage.stageActive = false
	lib := v.artideckLibraryFor()

	if lib.connKey != key || lib.workspaceID != wsID || lib.sessionID != sessionID || lib.epoch != v.deviceState(key).ConnectionEpoch {
		v.refreshArtideckLibrary(sessionID)
	}

	// If the user switched to another device/workspace, return the stage to the new workspace library
	// instead of showing an unrelated device's cached stage.
	if !stage.showingList && stage.connKey != "" && (stage.connKey != key || (wsID != "" && stage.workspaceID != "" && stage.workspaceID != wsID)) {
		stage.cancelPendingSnapshot()
		stage.showingList = true
	}

	n.Column(c.Key("artideck-inspector-body")).FillWidth().FillHeight().Grow(1).MinHeight(0).Children(func() {
		// Uninstalled fallback inside the inspector.
		if ad.loaded && !ad.status.Installed {
			n.Column(c).FillWidth().Padding(20, 16).Gap(10).Children(func() {
				n.Text(c, "此设备尚未安装 Artideck").FontSize(13).FontWeight(500)
				n.Text(c, "前往设备设置中的 Artideck 页面一键安装后，即可在此浏览画板、文档与验收报告。").FontSize(12).FixedLineHeight(18).TextColor(t.TextMuted)
				if n.PrimaryButton(c.Key("open-artideck-setup"), "前往设备 Artideck 设置").Height(28).PaddingX(12).Radius(6).FontSize(12).AlignSelf(n.Start).Clicked() {
					v.openDeviceArtideckSettings(key)
				}
			})
			return
		}

		// Compact 34-DIP native sub-toolbar.
		n.Row(c.Key("artideck-subbar")).FillWidth().Height(34).Shrink(0).Padding(0, 10).Gap(6).AlignItems(n.Center).BorderWidth(0, 0, 1, 0).BorderColor(t.Border).Children(func() {
			if !stage.showingList {
				if configurationAction(c.Key("artideck-back-list"), "‹ 产物库").MarginStart(-4).Clicked() {
					stage.cancelPendingSnapshot()
					stage.showingList = true
					v.refreshArtideckLibrary(sessionID)
				}
				n.Text(c, stage.title).FontSize(12).FontWeight(500).SingleLine().Ellipsis("…").MinWidth(0).Grow(1).TooltipWhenTruncated(stage.title)
				if stage.proxyURL != "" {
					if iconButton(c.Key("artideck-reload"), refreshIcon, "刷新当前视图").Clicked() && stage.webView != nil {
						stage.pageLoaded = false
						stage.themeApplied = false
						stage.webView.Page().Reload()
					}
					if iconButton(c.Key("artideck-open-ext"), quickExternalIcon, "在浏览器中打开").Clicked() {
						c.Services().OpenURL(stage.proxyURL)
					}
				}
			} else {
				n.Text(c, "工作区产物库").FontSize(12).FontWeight(500).Grow(1)
				if stage.proxyURL != "" && stage.connKey == key && (wsID == "" || stage.workspaceID == wsID) {
					if configurationAction(c.Key("artideck-return-stage"), "返回画布").Clicked() {
						stage.showingList = false
					}
				}
				if iconButton(c.Key("artideck-lib-refresh"), refreshIcon, "刷新产物列表").Disabled(lib.loading).Clicked() {
					v.refreshArtideckLibrary(sessionID)
				}
			}
		})

		if !stage.showingList {
			v.artideckStageContent(c, t, stage)
			return
		}
		v.artideckLibraryContent(c, t, sessionID, lib)
	})
}

func (v *View) openDeviceArtideckSettings(key string) {
	v.devices = true
	v.selectedDevice = key
	v.deviceTab = "artideck"
	v.workspaceEditor = nil
}

func (v *View) artideckStageContent(c *n.Context, t *n.Theme, stage *artideckStageUI) {
	if stage.error != "" {
		n.Column(c).FillWidth().Padding(14).Gap(8).Children(func() {
			configurationInlineError(c.Key("artideck-stage-err"), "", stage.error, "", nil)
			if configurationAction(c.Key("artideck-stage-retry"), "重试打开").AlignSelf(n.Start).Clicked() {
				v.openArtideckTarget(v.Model.SessionID, stage.artifact, stage.kind, stage.title, stage.path, stage.page, false)
			}
		})
		return
	}
	if stage.loading {
		n.Column(c).FillWidth().Grow(1).AlignItems(n.Center).Justify(n.Center).Padding(20).Children(func() {
			n.Text(c, "正在建立安全环回隧道并加载 Artideck…").FontSize(12).TextColor(t.TextMuted)
		})
		return
	}
	if stage.proxyURL == "" {
		n.Column(c).FillWidth().Grow(1).AlignItems(n.Center).Justify(n.Center).Padding(20).Children(func() {
			n.Text(c, "从产物库选择画板或文档即可在此打开").FontSize(12).TextColor(t.TextMuted)
		})
		return
	}

	v.syncArtideckWebView(t, stage)
	stageHost := n.Column(c.Key("artideck-stage-surface")).FillWidth().FillHeight().Grow(1).MinHeight(0)
	stageHost.Children(func() {
		if stage.webView != nil {
			n.WebView(c.Key("artideck-webview"), stage.webView).FillWidth().FillHeight().Grow(1).MinHeight(0)
			return
		}
		// Headless / non-native-window fallback (used by ui.Tester unit tests).
		n.Column(c.Key("artideck-headless-preview")).FillWidth().Grow(1).Padding(16).Gap(8).Children(func() {
			n.Text(c, stage.title).FontSize(13).FontWeight(500)
			n.Text(c, app.SanitizeArtideckDisplayURL(stage.proxyURL)).FontSize(11).Font(v.Model.Preferences.CodeFont).TextColor(t.TextMuted).Selectable()
			n.Text(c, "内嵌视图已就绪（通过 127.0.0.1 安全隧道连接）").FontSize(12).TextColor(t.TextMuted)
		})
	})
	stage.stageActive = true
	stage.stageBounds = stageHost.Bounds()
}

func (v *View) artideckLibraryContent(c *n.Context, t *n.Theme, sessionID string, lib *artideckLibraryUI) {
	n.Column(c.Key("artideck-library")).FillWidth().Grow(1).MinHeight(0).Padding(10, 12).Gap(8).Children(func() {
		// Search input.
		textField(c.Key("artideck-lib-search"), &lib.search).FillWidth().Height(28).Padding(4, 8).Radius(6).FontSize(12).Placeholder("搜索产物标题、ID 或模块…")

		// Type filter chips.
		typeFilters := []struct{ id, label string }{
			{"", "全部"},
			{"pending", "待处理"},
			{"artboard", "画板"},
			{"document", "文档"},
			{"verify", "验收"},
			{"whiteboard", "白板"},
		}
		n.Row(c.Key("artideck-type-filters")).FillWidth().Gap(4).Wrap().Children(func() {
			for _, tf := range typeFilters {
				tf := tf
				btn := control(c.Key("tf:"+tf.id), 5).Height(24).PaddingX(8).Label(tf.label).TextColor(t.TextMuted)
				if lib.typeFilter == tf.id {
					btn.Background(t.SurfacePressed).TextColor(t.Text)
				}
				btn.Children(func() {
					n.Text(c, tf.label).FontSize(11).FixedLineHeight(16).SingleLine()
				})
				if btn.Clicked() {
					lib.typeFilter = tf.id
				}
			}
		})

		// Optional modules.json filter row.
		if len(lib.result.Modules) > 0 {
			n.Row(c.Key("artideck-mod-filters")).FillWidth().Gap(4).Wrap().Children(func() {
				for _, mod := range lib.result.Modules {
					mod := mod
					label := fmt.Sprintf("%s (%d)", mod.Name, mod.Count)
					btn := control(c.Key("mod:"+mod.ID), 5).Height(22).PaddingX(7).Label(mod.Name).TextColor(t.TextMuted)
					if lib.moduleFilter == mod.ID {
						btn.Background(t.SurfacePressed).TextColor(t.Text)
					}
					btn.Children(func() {
						n.Text(c, label).FontSize(11).FixedLineHeight(16).SingleLine()
					})
					if btn.Clicked() {
						if lib.moduleFilter == mod.ID {
							lib.moduleFilter = ""
						} else {
							lib.moduleFilter = mod.ID
						}
					}
				}
			})
		}

		if lib.error != "" {
			configurationInlineError(c.Key("artideck-lib-err"), "", lib.error, "", nil)
		}

		filtered := filterArtideckItems(lib.result.Items, lib.typeFilter, lib.moduleFilter, lib.search)
		if lib.loading && !lib.loaded {
			n.Text(c, "正在加载工作区产物…").FontSize(12).TextColor(t.TextMuted).Padding(8, 0)
			return
		}
		if len(filtered) == 0 {
			n.Text(c, "当前工作区暂无匹配的 Artideck 产物").FontSize(12).TextColor(t.TextMuted).Padding(8, 0)
			return
		}

		lib.list.Key = func(i int) any { return filtered[i].Artifact }
		n.List(c.Key("artideck-lib-list"), &lib.list, len(filtered), func(i int) {
			it := filtered[i]
			row := control(c.Key("art-row:"+it.Artifact), 6).FillWidth().Padding(8, 8).Label("打开产物：" + it.Title)
			row.Children(func() {
				n.Column(c).FillWidth().Gap(3).Children(func() {
					n.Row(c).FillWidth().AlignItems(n.Center).Gap(6).Children(func() {
						n.Icon(c, artideckTypeIcon(it.Type)).Size(14, 14).TextColor(t.TextMuted).Shrink(0).Role(n.RoleNone)
						n.Text(c, it.Title).FontSize(12).FontWeight(500).SingleLine().Ellipsis("…").MinWidth(0).Grow(1)
						if badge := artideckItemBadge(it); badge != "" {
							n.Text(c, badge).FontSize(11).TextColor(t.Warning).Shrink(0)
						}
					})
					meta := it.Artifact
					if len(it.Modules) > 0 {
						meta += " · " + strings.Join(it.Modules, ", ")
					}
					n.Text(c, meta).FontSize(11).TextColor(t.TextMuted).SingleLine().Ellipsis("…").FillWidth()
				})
			})
			if row.Clicked() {
				v.openArtideckTarget(sessionID, it.Artifact, it.Type, it.Title, it.Path, "", artideckPrefersWideStage(it.Type))
			}
		}).FillWidth().Grow(1).MinHeight(0).Label("工作区 Artideck 产物列表")
	})
}

func filterArtideckItems(items []protocol.ArtideckArtifact, typeFilter, moduleFilter, search string) []protocol.ArtideckArtifact {
	q := strings.ToLower(strings.TrimSpace(search))
	out := make([]protocol.ArtideckArtifact, 0, len(items))
	for _, it := range items {
		if typeFilter == "pending" {
			if it.UnreadComments == 0 && it.PendingChoices == 0 && it.PendingAsks == 0 && it.PendingVerify == 0 {
				continue
			}
		} else if typeFilter != "" && it.Type != typeFilter {
			continue
		}
		if moduleFilter != "" && !slices.Contains(it.Modules, moduleFilter) {
			continue
		}
		if q != "" {
			hay := strings.ToLower(it.Title + " " + it.Artifact + " " + strings.Join(it.Modules, " "))
			if !strings.Contains(hay, q) {
				continue
			}
		}
		out = append(out, it)
	}
	return out
}

func artideckTypeIcon(typ string) *n.SVG {
	switch typ {
	case "document":
		return artideckDocIcon
	case "whiteboard":
		return artideckWhiteboardIcon
	case "verify":
		return artideckVerifyIcon
	default:
		return artideckTabIcon
	}
}

func artideckItemBadge(it protocol.ArtideckArtifact) string {
	var parts []string
	if it.PendingChoices > 0 {
		parts = append(parts, fmt.Sprintf("%d 待选", it.PendingChoices))
	}
	if it.PendingVerify > 0 {
		parts = append(parts, fmt.Sprintf("%d 待验", it.PendingVerify))
	}
	if it.UnreadComments > 0 {
		parts = append(parts, fmt.Sprintf("%d 评论", it.UnreadComments))
	}
	return strings.Join(parts, " · ")
}

var urlExtractPattern = regexp.MustCompile(`https?://[^\s<>)\]"']+`)

// extractArtideckLinks scans an assistant reply's Markdown for recognized
// Artideck Hub or Cloud URLs so Shioji can attach compact inline artifact cards.
func extractArtideckLinks(text string, status protocol.ArtideckStatus) []app.ArtideckLinkMatch {
	raws := urlExtractPattern.FindAllString(text, 8)
	if len(raws) == 0 {
		return nil
	}
	seen := map[string]bool{}
	var out []app.ArtideckLinkMatch
	for _, raw := range raws {
		raw = strings.TrimRight(raw, ".,;:!?。，；：")
		m, ok := app.MatchArtideckLink(raw, status)
		if !ok {
			continue
		}
		dedupeKey := m.Kind + ":" + m.ArtifactID
		if seen[dedupeKey] {
			continue
		}
		seen[dedupeKey] = true
		out = append(out, m)
	}
	return out
}

func artideckKindLabel(kind string) string {
	switch kind {
	case "artboard":
		return "画板"
	case "document":
		return "文档"
	case "verify":
		return "验收"
	case "whiteboard":
		return "白板"
	case "html":
		return "HTML"
	case "slides":
		return "演示"
	case "report":
		return "报告"
	case "storyboard":
		return "分镜"
	case "preview":
		return "预览"
	case "cloud":
		return "Cloud"
	default:
		return kind
	}
}

// splitArtideckReplyBlocks returns ordered Markdown and in-place Artideck link
// blocks when the current session's device supports Artideck.
func (v *View) splitArtideckReplyBlocks(sessionID, text string, final bool) ([]app.ArtideckReplyBlock, []app.ArtideckLinkMatch, bool) {
	if text == "" || !v.hasArtideckCapability(sessionID) {
		return nil, nil, false
	}
	key := v.sessionConnectionKey(sessionID)
	ad := v.artideckDeviceFor(key)
	blocks, trailing := app.SplitArtideckReply(text, final, ad.status)
	hasInPlace := false
	for _, blk := range blocks {
		if blk.Link != nil {
			hasInPlace = true
			break
		}
	}
	return blocks, trailing, hasInPlace
}

// Give preview cards 4 DIP more separation than reply paragraphs.
const artideckReplyCardGap = 12

// artideckCardSlot renders one Plan A Artideck inline card with:
//   - automatic asynchronous metadata/thumbnail hydration (never blocks prose),
//   - smooth single-line link -> card morph transition when replacing a standalone
//     URL line live (22px link fades out as real card height springs open),
//   - outer spacing owned by the reply container.
func (v *View) artideckCardSlot(c *n.Context, t *n.Theme, sessionID, slotKey string, lk app.ArtideckLinkMatch, liveArrival, replacedLink bool) float32 {
	key := v.sessionConnectionKey(sessionID)
	wsID := v.sessionWorkspaceID(sessionID)
	lib := v.artideckLibraryFor()
	if (!lib.loaded || lib.connKey != key || lib.workspaceID != wsID || lib.sessionID != sessionID) && !lib.loading {
		v.refreshArtideckLibrary(sessionID)
	}

	var meta *protocol.ArtideckArtifact
	if lib.connKey == key && lib.workspaceID == wsID && lib.sessionID == sessionID {
		for i := range lib.result.Items {
			it := &lib.result.Items[i]
			if it.ArtifactID == lk.ArtifactID || it.Path == lk.Path {
				meta = it
				break
			}
		}
	}
	title := lk.Kind + "/" + lk.ArtifactID
	subtitle := lk.DisplayURL
	summary := ""
	badge := ""
	checkLabel := ""
	var thumb n.ImageSource
	if meta != nil {
		if meta.Title != "" {
			title = meta.Title
		}
		subtitle = meta.Artifact
		if len(meta.Pages) > 0 && meta.BoardCount > 0 {
			subtitle += fmt.Sprintf(" · %d 页 · %d 项", len(meta.Pages), meta.BoardCount)
		} else if meta.BoardCount > 0 {
			subtitle += fmt.Sprintf(" · %d 项", meta.BoardCount)
		}
		summary = meta.Summary
		badge = artideckItemBadge(*meta)
		if meta.CheckState == "clean" {
			checkLabel = "CLEAN"
		} else if meta.CheckState == "issues" {
			checkLabel = "有告警"
		}
	}
	thumb = v.resolveArtideckCardThumb(sessionID, lk, meta, t.Dark)

	host := n.Column(c.Key("artideck-slot:" + slotKey)).FillWidth().Clip()
	type slotAnimState struct {
		seen    bool
		animate bool
	}
	st := n.Local(host, "slot-anim", func() slotAnimState { return slotAnimState{} })
	firstAppear := false
	if !st.seen {
		st.seen = true
		st.animate = liveArrival && !c.Preferences().ReduceMotion
		firstAppear = st.animate
	}
	anim := &conversationFollowAnimation
	if !st.animate {
		anim = nil
	}

	defaultWide := artideckPrefersWideStage(lk.Kind)
	cardSurface := t.Background
	if t.Dark {
		cardSurface = t.Surface
	}
	openCard := func() {
		if lk.Cloud {
			v.openArtideckCloudTarget(sessionID, lk, title)
			return
		}
		v.openArtideckTarget(sessionID, lk.Kind+"/"+lk.ArtifactID, lk.Kind, title, lk.Path, lk.Page, defaultWide)
	}

	// On first live frame of replacing a standalone URL line, seed height from the
	// 1-line link height (22 DIP) using AnimatedContentHeight's tracked height key.
	if firstAppear && replacedLink {
		conversationui.SyncAnimatedContentHeight(host, 22, 22)
	}

	return conversationui.AnimatedContentHeightWith(c, host, true, st.animate, anim, func() float32 {
		p := float32(1)
		if st.animate {
			if firstAppear {
				host.Jump("link-to-card", 0)
			}
			p = host.AnimateTo("link-to-card", 1, motionAnimation(c, 260*time.Millisecond))
		}
		offsetY := 5 * (1 - p)

		n.Box(c.Key("morph-wrap")).FillWidth().Children(func() {
			// Departing single-line link cross-fades out during the opening 45% of the morph.
			if st.animate && replacedLink && p < 0.45 {
				linkAlpha := max(0, 1-p/0.45)
				n.Text(c.Key("departing-link"), lk.DisplayURL).Absolute().Top(0).Left(0).Right(0).
					FontSize(float32(v.Model.Preferences.ReplySize)).FixedLineHeight(22).
					TextColor(t.TextMuted).SingleLine().Ellipsis("…").Opacity(linkAlpha).PassThrough()
			}

			card := n.Column(c.Key("art-card:"+lk.Kind+":"+lk.ArtifactID)).FillWidth().MaxWidth(440).Radius(10).
				Background(cardSurface).Border(1, t.Border).Clip().Opacity(p).Transform(n.Translation(0, offsetY))
			card.Children(func() {
				if thumb != nil {
					heroTrigger := control(c.Key("open-main"), 0).FillWidth().Label("打开 " + title)
					heroTrigger.Children(func() {
						n.Column(c).FillWidth().Children(func() {
							n.Box(c.Key("hero-media")).FillWidth().Height(148).Background(t.Surface).
								BorderWidth(0, 0, 1, 0).BorderColor(t.Border).Clip().Children(func() {
								n.Image(c.Key("thumb-img"), thumb).Fill().Fit(n.Cover)
							})
							n.Column(c.Key("hero-foot")).FillWidth().Padding(11, 14).Gap(4).Children(func() {
								n.Row(c).FillWidth().AlignItems(n.Baseline).Justify(n.SpaceBetween).Gap(8).Children(func() {
									n.Text(c.Key("card-title"), title).FontSize(13).FontWeight(500).FixedLineHeight(19).SingleLine().Ellipsis("…").MinWidth(0).Grow(1).
										ContentTransition(n.ContentTransition{Animation: animationPointer(c, 160*time.Millisecond)})
									inlineSymbol(c, disclosureRight, title, n.Font{Family: t.Font, Size: 13, Weight: 400}, 13, t.TextMuted)
								})
								n.Row(c.Key("hero-meta")).FillWidth().AlignItems(n.Baseline).Gap(8).Children(func() {
									metaText := artideckKindLabel(lk.Kind)
									if meta != nil && len(meta.Pages) > 0 && meta.BoardCount > 0 {
										metaText += fmt.Sprintf(" · %d 页 · %d 项", len(meta.Pages), meta.BoardCount)
									} else if meta != nil && meta.BoardCount > 0 {
										metaText += fmt.Sprintf(" · %d 项", meta.BoardCount)
									}
									n.Text(c.Key("card-meta"), metaText).FontSize(12).FixedLineHeight(18).TextColor(t.TextMuted).SingleLine()
									if checkLabel != "" {
										col := t.Success
										if checkLabel != "CLEAN" {
											col = t.Warning
										}
										n.Text(c, checkLabel).FontSize(12).FixedLineHeight(18).TextColor(col).SingleLine()
									}
									if badge != "" {
										n.Text(c, badge).FontSize(12).FixedLineHeight(18).TextColor(t.Warning).SingleLine()
									}
								})
							})
						})
					})
					if heroTrigger.Clicked() {
						openCard()
					}
					return
				}

				docTrigger := control(c.Key("open-main"), 0).FillWidth().Padding(11, 14).Label("打开 " + title)
				docTrigger.Children(func() {
					n.Column(c).FillWidth().Gap(5).Children(func() {
						n.Row(c).FillWidth().AlignItems(n.Baseline).Justify(n.SpaceBetween).Gap(8).Children(func() {
							n.Text(c.Key("card-title"), title).FontSize(13).FontWeight(500).FixedLineHeight(19).SingleLine().Ellipsis("…").MinWidth(0).Grow(1).
								ContentTransition(n.ContentTransition{Animation: animationPointer(c, 160*time.Millisecond)})
							n.Row(c).AlignItems(n.Baseline).Gap(4).Shrink(0).Children(func() {
								n.Text(c, artideckKindLabel(lk.Kind)).FontSize(12).FixedLineHeight(18).TextColor(t.TextMuted)
								inlineSymbol(c, disclosureRight, artideckKindLabel(lk.Kind), n.Font{Family: t.Font, Size: 12, Weight: 400}, 12, t.TextMuted)
							})
						})
						if summary != "" {
							n.Text(c.Key("card-summary"), summary).FillWidth().FontSize(12).FixedLineHeight(18).TextColor(t.TextMuted)
						}
						n.Row(c.Key("doc-meta")).FillWidth().AlignItems(n.Baseline).Gap(8).Children(func() {
							n.Text(c.Key("card-sub"), subtitle).FontSize(12).FixedLineHeight(18).TextColor(t.TextMuted).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
							if checkLabel != "" {
								col := t.Success
								if checkLabel != "CLEAN" {
									col = t.Warning
								}
								n.Text(c, checkLabel).FontSize(12).FixedLineHeight(18).TextColor(col).Shrink(0)
							}
							if badge != "" {
								n.Text(c, badge).FontSize(12).FixedLineHeight(18).TextColor(t.Warning).Shrink(0)
							}
						})
					})
				})
				if docTrigger.Clicked() {
					openCard()
				}
			})
		})
		return 0
	})
}

// artideckTrailingCards groups previews for mid-sentence Artideck links.
func (v *View) artideckTrailingCards(c *n.Context, t *n.Theme, sessionID, itemID string, links []app.ArtideckLinkMatch, liveArrival bool) float32 {
	if len(links) == 0 {
		return 0
	}
	var delta float32
	n.Column(c.Key("artideck-trailing:"+itemID)).FillWidth().Gap(artideckReplyCardGap).Padding(artideckReplyCardGap, 0, 0).Children(func() {
		for _, lk := range links {
			delta += v.artideckCardSlot(c, t, sessionID, itemID+":trail:"+lk.Kind+":"+lk.ArtifactID, lk, liveArrival, false)
		}
	})
	return delta
}
