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
	"shioji/internal/domain"
	"shioji/internal/portforward"
	"shioji/internal/protocol"
)

const (
	maxArtideckMemoryPreviews  = 48
	maxArtideckMemoryCards     = 96
	maxArtideckPendingPerConn  = 16
	maxArtideckMemorySnapshots = 48
	maxArtideckDiskSnapshots   = 64
	maxArtideckCardRetries     = 3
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
	stageWidth     float32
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

type artideckCardState struct {
	meta        *protocol.ArtideckArtifact
	metaLoaded  bool
	lightJPEG   string
	darkJPEG    string
	lightLoaded bool
	darkLoaded  bool
	nextRetryAt time.Time
	retryCount  int
	lastUsed    uint64
}

type artideckCardRequest struct {
	cardKey        string
	connKey        string
	workspaceID    string
	sessionID      string
	path           string
	artifact       string
	theme          string
	includePreview bool
	legacyThumb    bool
	epoch          string
}

type artideckLibraryUI struct {
	connKey      string
	workspaceID  string
	sessionID    string
	epoch        string
	listSeq      uint64
	loaded       bool
	loading      bool
	listRetryAt  time.Time
	listRetries  int
	error        string
	result       protocol.ArtideckListResult
	typeFilter   string // "", "pending", or artifact type
	moduleFilter string
	search       string
	list         n.ListState
	previews     map[string]n.ImageSource
	cards           map[string]*artideckCardState
	cardUseSeq      uint64
	metaInFlight    map[string]string
	metaQueue       map[string][]artideckCardRequest
	previewInFlight map[string]string
	previewQueue    map[string][]artideckCardRequest
	cardEpochs      map[string]string
	prefetchSig     string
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

func (lib *artideckLibraryUI) syncCardConnectionEpoch(connKey, epoch string) {
	if lib.cardEpochs == nil {
		lib.cardEpochs = map[string]string{}
	}
	if lib.cardEpochs[connKey] == epoch {
		return
	}
	lib.cardEpochs[connKey] = epoch
	if lib.metaInFlight != nil {
		delete(lib.metaInFlight, connKey)
	}
	if lib.metaQueue != nil {
		delete(lib.metaQueue, connKey)
	}
	if lib.previewInFlight != nil {
		delete(lib.previewInFlight, connKey)
	}
	if lib.previewQueue != nil {
		delete(lib.previewQueue, connKey)
	}
	prefix := connKey + "|"
	for k, entry := range lib.cards {
		if strings.HasPrefix(k, prefix) {
			entry.retryCount = 0
			entry.nextRetryAt = time.Time{}
		}
	}
}

func (req artideckCardRequest) inflightKey() string {
	if req.includePreview {
		return req.cardKey + "|preview|" + req.theme
	}
	return req.cardKey + "|meta"
}

func (lib *artideckLibraryUI) isCardInFlight(cardKey string) bool {
	prefix := cardKey + "|"
	for _, active := range lib.metaInFlight {
		if active == cardKey || strings.HasPrefix(active, prefix) {
			return true
		}
	}
	for _, active := range lib.previewInFlight {
		if active == cardKey || strings.HasPrefix(active, prefix) {
			return true
		}
	}
	return false
}

func (lib *artideckLibraryUI) getOrCreateCard(cardKey string) *artideckCardState {
	if lib.cards == nil {
		lib.cards = map[string]*artideckCardState{}
	}
	lib.cardUseSeq++
	if entry, ok := lib.cards[cardKey]; ok {
		entry.lastUsed = lib.cardUseSeq
		return entry
	}
	if len(lib.cards) >= maxArtideckMemoryCards {
		// Evict the oldest entry that is not currently in flight.
		var victim string
		var oldest uint64
		for k, e := range lib.cards {
			if lib.isCardInFlight(k) {
				continue
			}
			if victim == "" || e.lastUsed < oldest {
				victim = k
				oldest = e.lastUsed
			}
		}
		if victim != "" {
			delete(lib.cards, victim)
		}
	}
	entry := &artideckCardState{lastUsed: lib.cardUseSeq}
	lib.cards[cardKey] = entry
	return entry
}

func (v *View) enqueueArtideckCardRequest(req artideckCardRequest) {
	lib := v.artideckLibraryFor()
	reqKey := req.inflightKey()
	isPreview := req.includePreview || req.legacyThumb
	var inFlight map[string]string
	var queues *map[string][]artideckCardRequest
	if isPreview {
		if lib.previewQueue == nil {
			lib.previewQueue = map[string][]artideckCardRequest{}
		}
		inFlight = lib.previewInFlight
		queues = &lib.previewQueue
	} else {
		if lib.metaQueue == nil {
			lib.metaQueue = map[string][]artideckCardRequest{}
		}
		inFlight = lib.metaInFlight
		queues = &lib.metaQueue
	}
	if inFlight != nil && inFlight[req.connKey] == reqKey {
		return
	}
	q := (*queues)[req.connKey]
	for i := range q {
		if q[i].cardKey == req.cardKey {
			if isPreview {
				q[i].theme = req.theme
			}
			return
		}
	}
	if len(q) >= maxArtideckPendingPerConn {
		return
	}
	(*queues)[req.connKey] = append(q, req)
	v.pumpArtideckCardLane(req.connKey, isPreview)
}

func (v *View) pumpArtideckCardLane(connKey string, isPreview bool) {
	if v.Controller == nil {
		return
	}
	lib := v.artideckLibraryFor()
	var inFlight *map[string]string
	var queues *map[string][]artideckCardRequest
	if isPreview {
		if lib.previewInFlight == nil {
			lib.previewInFlight = map[string]string{}
		}
		inFlight = &lib.previewInFlight
		queues = &lib.previewQueue
	} else {
		if lib.metaInFlight == nil {
			lib.metaInFlight = map[string]string{}
		}
		inFlight = &lib.metaInFlight
		queues = &lib.metaQueue
	}
	if (*inFlight)[connKey] != "" {
		return
	}
	q := (*queues)[connKey]
	if len(q) == 0 {
		return
	}
	ds := v.deviceState(connKey)
	if ds == nil || !ds.Connected || ds.WorkerMinor < protocol.ArtideckMinor {
		return
	}
	req := q[0]
	(*queues)[connKey] = q[1:]
	if req.epoch != ds.ConnectionEpoch {
		v.pumpArtideckCardLane(connKey, isPreview)
		return
	}
	entry := lib.getOrCreateCard(req.cardKey)
	if entry.retryCount >= maxArtideckCardRetries || (!entry.nextRetryAt.IsZero() && time.Now().Before(entry.nextRetryAt)) {
		v.pumpArtideckCardLane(connKey, isPreview)
		return
	}
	if !req.legacyThumb {
		if !req.includePreview && entry.metaLoaded {
			v.pumpArtideckCardLane(connKey, isPreview)
			return
		}
		if req.includePreview {
			loaded := entry.lightLoaded
			if req.theme == "dark" {
				loaded = entry.darkLoaded
			}
			if loaded {
				v.pumpArtideckCardLane(connKey, isPreview)
				return
			}
		}
	}
	if req.artifact == "" && entry.meta != nil && entry.meta.Artifact != "" {
		req.artifact = entry.meta.Artifact
	}
	reqKey := req.inflightKey()
	(*inFlight)[connKey] = reqKey

	onRetryableFail := func() {
		entry.retryCount++
		backoff := min(10*time.Second, time.Second<<min(entry.retryCount-1, 4))
		entry.nextRetryAt = time.Now().Add(backoff)
	}
	finish := func() {
		if (*inFlight)[connKey] == reqKey {
			delete(*inFlight, connKey)
		}
		v.pumpArtideckCardLane(connKey, isPreview)
	}

	if req.legacyThumb {
		if !v.do(app.Job{
			ConnectionID: connKey,
			Method:       "artideck.thumbnail",
			Input: protocol.ArtideckThumbQuery{
				WorkspaceID: req.workspaceID,
				SessionID:   req.sessionID,
				Artifact:    req.artifact,
				Path:        req.path,
			},
			Apply: func(_ *app.Model, body json.RawMessage, err error) {
				if v.deviceState(connKey).ConnectionEpoch != req.epoch {
					finish()
					return
				}
				if err != nil {
					onRetryableFail()
					finish()
					return
				}
				var res protocol.ArtideckThumbResult
				if json.Unmarshal(body, &res) == nil {
					entry.lightJPEG = res.LightJPEG
					entry.darkJPEG = res.DarkJPEG
					entry.lightLoaded = true
					entry.darkLoaded = true
					entry.retryCount = 0
					entry.nextRetryAt = time.Time{}
				}
				finish()
			},
		}) {
			onRetryableFail()
			if (*inFlight)[connKey] == reqKey {
				delete(*inFlight, connKey)
			}
		}
		return
	}

	if !v.do(app.Job{
		ConnectionID: connKey,
		Method:       "artideck.card",
		Input: protocol.ArtideckCardQuery{
			WorkspaceID:    req.workspaceID,
			SessionID:      req.sessionID,
			Artifact:       req.artifact,
			Path:           req.path,
			Theme:          req.theme,
			IncludePreview: req.includePreview,
		},
		Apply: func(_ *app.Model, body json.RawMessage, err error) {
			if v.deviceState(connKey).ConnectionEpoch != req.epoch {
				finish()
				return
			}
			if err != nil {
				onRetryableFail()
				finish()
				return
			}
			var res protocol.ArtideckCardResult
			if json.Unmarshal(body, &res) == nil {
				entry.metaLoaded = true
				if res.Meta != nil {
					metaCopy := *res.Meta
					entry.meta = &metaCopy
				} else if !req.includePreview {
					// Worker confirmed this artifact does not exist; do not waste a preview RPC.
					entry.lightLoaded = true
					entry.darkLoaded = true
				}
				if req.includePreview {
					if req.theme == "dark" {
						entry.darkJPEG = res.PreviewJPEG
						entry.darkLoaded = true
					} else {
						entry.lightJPEG = res.PreviewJPEG
						entry.lightLoaded = true
					}
				}
				entry.retryCount = 0
				entry.nextRetryAt = time.Time{}
			}
			finish()
		},
	}) {
		onRetryableFail()
		if (*inFlight)[connKey] == reqKey {
			delete(*inFlight, connKey)
		}
	}
}

// prefetchSessionArtideckMeta warms metadata-only artideck.card reads for
// completed Artideck links in the active session's recent assistant messages
// (including in-progress streaming replies before a link promotes into a card).
func (v *View) prefetchSessionArtideckMeta(sessionID string, items []domain.Item) {
	if sessionID == "" || len(items) == 0 || v.Controller == nil || !v.hasArtideckCapability(sessionID) {
		return
	}
	key := v.sessionConnectionKey(sessionID)
	ds := v.deviceState(key)
	if ds == nil || !ds.Connected || ds.WorkerMinor < protocol.ArtideckCardMinor {
		return
	}
	wsID := v.sessionWorkspaceID(sessionID)
	last := items[len(items)-1]
	sig := fmt.Sprintf("%s|%s|%s|%s|%d|%s|%d|%t", key, ds.ConnectionEpoch, wsID, sessionID, len(items), last.ID, len(last.Text), last.Final)
	lib := v.artideckLibraryFor()
	if lib.prefetchSig == sig {
		return
	}
	lib.prefetchSig = sig
	lib.syncCardConnectionEpoch(key, ds.ConnectionEpoch)

	ad := v.artideckDeviceFor(key)
	scope := key + "|" + wsID + "|" + sessionID
	now := time.Now()

	// Scan the newest assistant messages (bounded) while preserving document
	// order inside each message so visible bottom cards hydrate immediately.
	const maxAssistantScan = 8
	const maxPrefetchLinks = 8
	scannedAssistant := 0
	dispatched := 0
	for i := len(items) - 1; i >= 0 && scannedAssistant < maxAssistantScan && dispatched < maxPrefetchLinks; i-- {
		it := items[i]
		if it.Kind != "assistant" || it.Text == "" {
			continue
		}
		scannedAssistant++
		links := app.PrefetchArtideckLinks(it.Text, it.Final, ad.status)
		for _, lk := range links {
			if dispatched >= maxPrefetchLinks {
				break
			}
			cardKey := scope + "|" + lk.Kind + ":" + lk.ArtifactID
			entry := lib.getOrCreateCard(cardKey)
			if entry.metaLoaded || entry.retryCount >= maxArtideckCardRetries || (!entry.nextRetryAt.IsZero() && now.Before(entry.nextRetryAt)) {
				continue
			}
			v.enqueueArtideckCardRequest(artideckCardRequest{
				cardKey:        cardKey,
				connKey:        key,
				workspaceID:    wsID,
				sessionID:      sessionID,
				path:           lk.Path,
				includePreview: false,
				epoch:          ds.ConnectionEpoch,
			})
			dispatched++
		}
	}
}

type artideckCardResolved struct {
	meta           *protocol.ArtideckArtifact
	thumb          n.ImageSource
	loadingMeta    bool
	loadingPreview bool
}

// resolveArtideckCardData resolves metadata and preview for one card while
// keeping network reads bounded, visible-first, and version-gated.
func (v *View) resolveArtideckCardData(sessionID string, lk app.ArtideckLinkMatch, dark bool) artideckCardResolved {
	if lk.Cloud {
		return artideckCardResolved{}
	}
	key := v.sessionConnectionKey(sessionID)
	wsID := v.sessionWorkspaceID(sessionID)
	lib := v.artideckLibraryFor()
	ds := v.deviceState(key)

	showsHero := app.ArtideckCardShowsHero(lk.Kind, lk.Cloud)
	mode := "light"
	if dark {
		mode = "dark"
	}
	scope := key + "|" + wsID + "|" + sessionID
	snapKey := scope + "|" + lk.Path + "|" + lk.Page + "|" + mode

	var tier1Snap n.ImageSource
	if showsHero {
		lib.snapMu.Lock()
		if lib.snapshots == nil {
			lib.snapshots = map[string]n.ImageSource{}
		}
		if lib.snapLoaded == nil {
			lib.snapLoaded = map[string]bool{}
		}
		if img := lib.snapshots[snapKey]; img != nil {
			tier1Snap = img
		}
		alreadyCheckedDisk := tier1Snap != nil || lib.snapLoaded[snapKey]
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
	}

	if ds != nil {
		lib.syncCardConnectionEpoch(key, ds.ConnectionEpoch)
	}
	cardKey := scope + "|" + lk.Kind + ":" + lk.ArtifactID
	entry := lib.getOrCreateCard(cardKey)

	var meta *protocol.ArtideckArtifact
	if entry.meta != nil {
		meta = entry.meta
	} else if lib.connKey == key && lib.workspaceID == wsID && lib.sessionID == sessionID {
		for i := range lib.result.Items {
			it := &lib.result.Items[i]
			if it.ArtifactID == lk.ArtifactID || it.Path == lk.Path {
				meta = it
				break
			}
		}
	}

	themeLoaded := entry.lightLoaded
	if dark {
		themeLoaded = entry.darkLoaded
	}
	if v.Controller != nil && ds != nil && ds.Connected && lk.Path != "" {
		now := time.Now()
		if ds.WorkerMinor >= protocol.ArtideckCardMinor {
			wantPreview := showsHero && tier1Snap == nil && !themeLoaded
			wantMeta := !entry.metaLoaded
			if (wantMeta || wantPreview) && entry.retryCount < maxArtideckCardRetries && (entry.nextRetryAt.IsZero() || !now.Before(entry.nextRetryAt)) {
				artifact := ""
				if meta != nil {
					artifact = meta.Artifact
				}
				if wantMeta {
					v.enqueueArtideckCardRequest(artideckCardRequest{
						cardKey:        cardKey,
						connKey:        key,
						workspaceID:    wsID,
						sessionID:      sessionID,
						path:           lk.Path,
						artifact:       artifact,
						theme:          mode,
						includePreview: false,
						epoch:          ds.ConnectionEpoch,
					})
				} else if wantPreview {
					v.enqueueArtideckCardRequest(artideckCardRequest{
						cardKey:        cardKey,
						connKey:        key,
						workspaceID:    wsID,
						sessionID:      sessionID,
						path:           lk.Path,
						artifact:       artifact,
						theme:          mode,
						includePreview: true,
						epoch:          ds.ConnectionEpoch,
					})
				}
			}
		} else if ds.WorkerMinor >= protocol.ArtideckMinor {
			// Legacy v73 worker fallback: bounded library refresh on visible miss + queued thumbnail.
			if meta == nil && !lib.loading && lib.listRetries < maxArtideckCardRetries && (lib.listRetryAt.IsZero() || !now.Before(lib.listRetryAt)) {
				v.refreshArtideckLibrary(sessionID)
			}
			if showsHero && tier1Snap == nil && !themeLoaded && entry.retryCount < maxArtideckCardRetries && (entry.nextRetryAt.IsZero() || !now.Before(entry.nextRetryAt)) {
				artifact := ""
				if meta != nil {
					artifact = meta.Artifact
				}
				v.enqueueArtideckCardRequest(artideckCardRequest{
					cardKey:        cardKey,
					connKey:        key,
					workspaceID:    wsID,
					sessionID:      sessionID,
					path:           lk.Path,
					artifact:       artifact,
					theme:          mode,
					includePreview: true,
					legacyThumb:    true,
					epoch:          ds.ConnectionEpoch,
				})
			}
		}
	}

	loadingMeta := meta == nil && v.Controller != nil && ds != nil && ds.Connected && lk.Path != "" &&
		ds.WorkerMinor >= protocol.ArtideckCardMinor && !entry.metaLoaded && entry.retryCount < maxArtideckCardRetries
	if !showsHero {
		return artideckCardResolved{meta: meta, loadingMeta: loadingMeta}
	}
	if tier1Snap != nil {
		return artideckCardResolved{meta: meta, thumb: tier1Snap, loadingMeta: loadingMeta}
	}
	b64 := entry.lightJPEG
	if dark {
		b64 = entry.darkJPEG
	}
	if b64 != "" {
		if bmp := lib.decodeBase64Preview("card-thumb|"+cardKey+"|"+mode, b64); bmp != nil {
			return artideckCardResolved{meta: meta, thumb: bmp, loadingMeta: loadingMeta}
		}
	}
	// Only fall back to list PreviewJPEG on legacy v73 workers; v74+ artideck.card
	// already resolves Hub SVG vs disk raster server-side so cards never flash Tier 3 -> Tier 2.
	if ds != nil && ds.WorkerMinor < protocol.ArtideckCardMinor && meta != nil && meta.PreviewJPEG != "" {
		if bmp := lib.previewImage(scope, *meta); bmp != nil {
			return artideckCardResolved{meta: meta, thumb: bmp, loadingMeta: loadingMeta}
		}
	}
	loadingPreview := v.Controller != nil && ds != nil && ds.Connected && lk.Path != "" &&
		ds.WorkerMinor >= protocol.ArtideckMinor && !themeLoaded && entry.retryCount < maxArtideckCardRetries
	return artideckCardResolved{meta: meta, loadingMeta: loadingMeta, loadingPreview: loadingPreview}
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
		lib.listRetryAt = time.Time{}
		lib.listRetries = 0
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
			if err != nil {
				lib.error = err.Error()
				lib.listRetries++
				lib.listRetryAt = time.Now().Add(min(10*time.Second, time.Second<<min(lib.listRetries-1, 4)))
				return
			}
			lib.loaded = true
			lib.listRetries = 0
			lib.listRetryAt = time.Now().Add(5 * time.Second)
			var res protocol.ArtideckListResult
			if json.Unmarshal(body, &res) == nil {
				lib.result = res
			}
		},
	}) {
		lib.loading = false
		lib.listRetries++
		lib.listRetryAt = time.Now().Add(min(10*time.Second, time.Second<<min(lib.listRetries-1, 4)))
	}
}

func artideckPrefersWideStage(kind string) bool {
	switch kind {
	case "artboard", "whiteboard", "storyboard", "slides", "preview":
		return true
	}
	return false
}

// artideckStageOpen reports whether the inspector for sessionID is currently
// displaying an opened Artideck artifact (as opposed to the artifact library
// or any other inspector tab).
func (v *View) artideckStageOpen(sessionID string) bool {
	if sessionID == "" {
		return false
	}
	if _, sel := v.unifiedInspectorViews(sessionID); sel != "artideck" {
		return false
	}
	stage := v.splitRoot().artideckStage
	if stage == nil || stage.showingList {
		return false
	}
	key := v.sessionConnectionKey(sessionID)
	wsID := v.sessionWorkspaceID(sessionID)
	if stage.connKey != "" && (stage.connKey != key || (wsID != "" && stage.workspaceID != "" && stage.workspaceID != wsID)) {
		return false
	}
	return true
}

// artideckStageMinWidth returns the default minimum width for an opened
// Artideck artifact stage (matching the previous temporary-widen stage width).
func artideckStageMinWidth(available, limit float32) float32 {
	if limit <= 0 {
		return 0
	}
	return min(max(available*0.66, 680), limit)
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
	}
}

func (v *View) openArtideckTarget(sessionID, artifact, kind, title, path, page string, _ bool) {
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

func (v *View) openArtideckInBrowser(c *n.Context, sessionID, artifact, path, page, cloudURL string) {
	if cloudURL != "" {
		if !n.SafeToOpen(cloudURL) {
			return
		}
		c.OpenURLThen(cloudURL, func(err error) {
			if err != nil {
				v.persistenceModel().Error = err.Error()
			}
		})
		return
	}
	if v.Controller == nil {
		return
	}
	key := v.sessionConnectionKey(sessionID)
	wsID := v.sessionWorkspaceID(sessionID)
	ds := v.deviceState(key)
	if ds == nil || !ds.Connected || ds.WorkerMinor < protocol.ArtideckMinor {
		return
	}
	epoch := ds.ConnectionEpoch
	services := c.Services()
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
		Apply: func(m *app.Model, body json.RawMessage, err error) {
			if v.deviceState(key).ConnectionEpoch != epoch {
				return
			}
			if err != nil {
				m.Error = err.Error()
				return
			}
			var res app.ArtideckOpenResult
			if json.Unmarshal(body, &res) == nil && res.ProxyURL != "" {
				ad := v.artideckDeviceFor(key)
				ad.proxyPort = res.ProxyPort
				ad.status.HubRunning = true
				ad.status.HubPort = res.HubPort
				services.OpenURL(res.ProxyURL)
			}
		},
	}) {
		v.persistenceModel().Error = "设备操作繁忙，请重试"
	}
}

func (v *View) artideckCardContextMenu(c *n.Context, menu *n.Menu, sessionID, artifact, path, page, copyURL string, cloud bool, openInStage func()) {
	key := v.sessionConnectionKey(sessionID)
	ds := v.deviceState(key)
	canOpenBrowser := cloud && n.SafeToOpen(copyURL)
	if !cloud {
		canOpenBrowser = v.Controller != nil && ds != nil && ds.Connected && ds.WorkerMinor >= protocol.ArtideckMinor
	}
	if menu.Item("在侧栏中打开").Chosen() {
		openInStage()
	}
	if menu.Item("在系统浏览器中打开").Disabled(!canOpenBrowser).Chosen() {
		cloudURL := ""
		if cloud {
			cloudURL = copyURL
		}
		v.openArtideckInBrowser(c, sessionID, artifact, path, page, cloudURL)
	}
	if copyURL != "" {
		menu.Separator()
		if menu.Item("复制链接").Chosen() {
			c.WriteClipboard(copyURL)
		}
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
	stage := v.artideckStageFor()
	stage.stageActive = false
	lib := v.artideckLibraryFor()

	if lib.connKey != key || lib.workspaceID != wsID || lib.sessionID != sessionID || lib.epoch != v.deviceState(key).ConnectionEpoch {
		v.refreshArtideckLibrary(sessionID)
	}

	// Only probe Artideck installation when the workspace library is empty and no Hub is running;
	// if artifacts or a live Hub are already present (or a stage is open), skip status probing.
	ad := v.artideckDeviceFor(key)
	if stage.showingList && lib.loaded && len(lib.result.Items) == 0 && !lib.result.HubRunning {
		ad = v.ensureArtideckStatusLoaded(key)
	}

	// If the user switched to another device/workspace, return the stage to the new workspace library
	// instead of showing an unrelated device's cached stage.
	if !stage.showingList && stage.connKey != "" && (stage.connKey != key || (wsID != "" && stage.workspaceID != "" && stage.workspaceID != wsID)) {
		stage.cancelPendingSnapshot()
		stage.showingList = true
	}

	n.Column(c.Key("artideck-inspector-body")).FillWidth().FillHeight().Grow(1).MinHeight(0).Children(func() {
		// Uninstalled fallback inside the inspector (only when no live Hub or workspace artifacts exist).
		if stage.showingList && ad.loaded && !ad.status.Installed && len(lib.result.Items) == 0 && !lib.result.HubRunning {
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
					v.splitRoot().inspectorWide = false
					v.refreshArtideckLibrary(sessionID)
				}
				n.Text(c, stage.title).FontSize(12).FontWeight(500).SingleLine().Ellipsis("…").MinWidth(0).Grow(1).TooltipWhenTruncated(stage.title)
				if stage.proxyURL != "" {
					if iconButton(c.Key("artideck-reload"), refreshIcon, "刷新当前视图").Clicked() && stage.webView != nil {
						stage.pageLoaded = false
						stage.themeApplied = false
						stage.webView.Page().Reload()
					}
					if iconButton(c.Key("artideck-open-ext"), artideckOpenExternalIcon, "在浏览器中打开").Clicked() {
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
			openLibraryItem := func() {
				v.openArtideckTarget(sessionID, it.Artifact, it.Type, it.Title, it.Path, "", artideckPrefersWideStage(it.Type))
			}
			row.ContextMenu(func(menu *n.Menu) {
				v.artideckCardContextMenu(c, menu, sessionID, it.Artifact, it.Path, "", "", false, openLibraryItem)
			})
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
				openLibraryItem()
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

// artideckCardSlot renders one Artideck inline card with fixed frame-1 geometry:
//   - visual kinds (artboard, whiteboard, slides, report, storyboard, html) always
//     reserve the 148 DIP hero preview slot + 2-row footer from frame 1 so image
//     hydration crossfades in place with zero height shift,
//   - document, verify, preview, and Cloud links always render a fixed 2-row compact
//     card with zero height shift,
//   - height ownership remains with the enclosing reply container in streaming.go.
func (v *View) artideckCardSlot(c *n.Context, t *n.Theme, sessionID, slotKey string, lk app.ArtideckLinkMatch, liveEntrance bool) {
	resolved := v.resolveArtideckCardData(sessionID, lk, t.Dark)
	meta, thumb, loadingMeta, loadingPreview := resolved.meta, resolved.thumb, resolved.loadingMeta, resolved.loadingPreview
	showsHero := app.ArtideckCardShowsHero(lk.Kind, lk.Cloud)

	title := artideckKindLabel(lk.Kind)
	if lk.Cloud {
		title = "Artideck Cloud"
	}
	if lk.Label != "" {
		title = lk.Label
	}
	subtitle := lk.DisplayURL
	badge := ""
	checkLabel := ""
	if meta != nil {
		if meta.Title != "" {
			title = meta.Title
		}
		subtitle = meta.Artifact
		badge = artideckItemBadge(*meta)
		if meta.CheckState == "clean" {
			checkLabel = "CLEAN"
		} else if meta.CheckState == "issues" {
			checkLabel = "有告警"
		}
	}

	host := n.Column(c.Key("artideck-slot:" + slotKey)).FillWidth().Clip()
	type slotAnimState struct {
		animate bool
		started bool
	}
	st := n.Local(host, "slot-anim", func() slotAnimState { return slotAnimState{} })
	reduceMotion := c.Preferences().ReduceMotion
	if liveEntrance && !reduceMotion && !st.started {
		st.animate = true
		st.started = true
	}

	p := float32(1)
	if st.animate && !reduceMotion {
		if liveEntrance {
			host.Jump("card-enter", 0)
		}
		p = host.AnimateTo("card-enter", 1, motionAnimation(c, 200*time.Millisecond))
		if p >= 0.999 {
			st.animate = false
			p = 1
		}
	}
	offsetY := 5 * (1 - p)

	var spoilerFrame conversationui.ArtideckSpoilerFrame
	if showsHero {
		spoiler := n.Local(host, "hero-spoiler", func() conversationui.ArtideckSpoilerState { return conversationui.ArtideckSpoilerState{} })
		spoilerFrame = spoiler.Sample(c.Now(), slotKey, thumb != nil, loadingPreview, t.Dark, reduceMotion, true)
		if spoilerFrame.NeedsBuildFrame {
			c.AnimationFrame()
		}
	}

	footerSub := subtitle
	if showsHero {
		footerSub = artideckKindLabel(lk.Kind)
		if meta != nil && len(meta.Pages) > 0 && meta.BoardCount > 0 {
			footerSub += fmt.Sprintf(" · %d 页 · %d 项", len(meta.Pages), meta.BoardCount)
		} else if meta != nil && meta.BoardCount > 0 {
			footerSub += fmt.Sprintf(" · %d 项", meta.BoardCount)
		} else if lk.Page != "" {
			footerSub += " · " + lk.Page
		}
	}
	footerState := n.Local(host, "card-footer-fade", func() conversationui.ArtideckFooterFadeState { return conversationui.ArtideckFooterFadeState{} })
	footerFrame := footerState.Sample(c.Now(), meta != nil || lk.Cloud, loadingMeta, conversationui.ArtideckFooterContent{
		Title:      title,
		Subtitle:   footerSub,
		CheckLabel: checkLabel,
		Badge:      badge,
	}, reduceMotion, true)
	if footerFrame.NeedsBuildFrame {
		c.AnimationFrame()
	}
	fc := footerFrame.Content

	defaultWide := artideckPrefersWideStage(lk.Kind)
	cardSurface := t.Background
	if t.Dark {
		cardSurface = t.Surface
	}
	mediaSurface := t.Surface
	if t.Dark {
		mediaSurface = t.Background
	}
	artifactRef := lk.Kind + "/" + lk.ArtifactID
	if meta != nil && meta.Artifact != "" {
		artifactRef = meta.Artifact
	}
	openCard := func() {
		if lk.Cloud {
			v.openArtideckCloudTarget(sessionID, lk, title)
			return
		}
		v.openArtideckTarget(sessionID, artifactRef, lk.Kind, title, lk.Path, lk.Page, defaultWide)
	}
	cardMenu := func(menu *n.Menu) {
		v.artideckCardContextMenu(c, menu, sessionID, artifactRef, lk.Path, lk.Page, lk.DisplayURL, lk.Cloud, openCard)
	}

	card := n.Column(c.Key("art-card:"+app.ArtideckLinkKey(lk))).FillWidth().MaxWidth(440).Radius(10).
		Background(cardSurface).Border(1, t.Border).Clip().Opacity(p).Transform(n.Translation(0, offsetY))
	card.Children(func() {
		if showsHero {
			heroTrigger := control(c.Key("open-main"), 0).FillWidth().Label("打开 " + title).ContextMenu(cardMenu)
			heroTrigger.Children(func() {
				n.Column(c).FillWidth().Children(func() {
					n.Box(c.Key("hero-media")).FillWidth().Height(148).Background(mediaSurface).
						BorderWidth(0, 0, 1, 0).BorderColor(t.Border).Clip().Children(func() {
						if spoilerFrame.IconOpacity > 0.005 {
							n.Column(c.Key("hero-placeholder")).Fill().AlignItems(n.Center).Justify(n.Center).Children(func() {
								n.Icon(c, artideckTypeIcon(lk.Kind)).Size(22, 22).TextColor(t.TextMuted).Opacity(0.42 * spoilerFrame.IconOpacity).Role(n.RoleNone)
							})
						}
						if thumb != nil && spoilerFrame.ShowBaseImage {
							n.Image(c.Key("thumb-img"), thumb).Absolute().Top(0).Left(0).Right(0).Bottom(0).Fit(n.Cover)
						}
						if spoilerFrame.ShowCover {
							cover := n.Box(c.Key("hero-spoiler-cover")).Absolute().Top(0).Left(0).Right(0).Bottom(0).PassThrough().Role(n.RoleNone)
							if spoilerFrame.CoverOpacity < 1 {
								cover.Opacity(spoilerFrame.CoverOpacity)
							}
							if spoilerFrame.HasHoleMask {
								cover.MaskRadialGradient(spoilerFrame.HoleMask)
							}
							cover.Children(func() {
								if spoilerFrame.BlurredOpacity < 0.995 {
									n.Box(c.Key("hero-spoiler-bg")).Absolute().Top(0).Left(0).Right(0).Bottom(0).PassThrough().Role(n.RoleNone).
										Draw(func(p *n.Painter, r n.Rect) {
											spoilerFrame.PaintBackdrop(p, r)
										})
								}
								if thumb != nil && spoilerFrame.BlurredOpacity > 0.005 {
									n.Image(c.Key("hero-spoiler-blur"), thumb).Absolute().Top(0).Left(0).Right(0).Bottom(0).
										Fit(n.Cover).Opacity(spoilerFrame.BlurredOpacity).
										Blur(spoilerFrame.BlurredBlur).Transform(n.Scaling(spoilerFrame.BlurredScale, spoilerFrame.BlurredScale))
								}
								n.Box(c.Key("hero-spoiler-dust")).Absolute().Top(0).Left(0).Right(0).Bottom(0).PassThrough().Role(n.RoleNone).
									Draw(func(p *n.Painter, r n.Rect) {
										spoilerFrame.PaintDust(p, r)
									})
							})
						}
					})
					n.Column(c.Key("hero-foot")).FillWidth().Padding(11, 14).Gap(4).Children(func() {
						n.Row(c).FillWidth().AlignItems(n.Baseline).Justify(n.SpaceBetween).Gap(8).Children(func() {
							n.Text(c.Key("card-title"), fc.Title).FontSize(13).FontWeight(500).FixedLineHeight(19).SingleLine().Ellipsis("…").MinWidth(0).Grow(1).
								Opacity(footerFrame.Opacity)
							inlineSymbol(c, disclosureRight, fc.Title, n.Font{Family: t.Font, Size: 13, Weight: 400}, 13, t.TextMuted)
						})
						n.Row(c.Key("hero-meta")).FillWidth().AlignItems(n.Baseline).Gap(8).Opacity(footerFrame.Opacity).Children(func() {
							n.Text(c.Key("card-meta"), fc.Subtitle).FontSize(12).FixedLineHeight(18).TextColor(t.TextMuted).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
							if fc.CheckLabel != "" {
								col := t.Success
								if fc.CheckLabel != "CLEAN" {
									col = t.Warning
								}
								n.Text(c, fc.CheckLabel).FontSize(12).FixedLineHeight(18).TextColor(col).SingleLine().Shrink(0)
							}
							if fc.Badge != "" {
								n.Text(c, fc.Badge).FontSize(12).FixedLineHeight(18).TextColor(t.Warning).SingleLine().Shrink(0)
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

		docTrigger := control(c.Key("open-main"), 0).FillWidth().Padding(11, 14).Label("打开 " + title).ContextMenu(cardMenu)
		docTrigger.Children(func() {
			n.Column(c).FillWidth().Gap(4).Children(func() {
				n.Row(c).FillWidth().AlignItems(n.Baseline).Justify(n.SpaceBetween).Gap(8).Children(func() {
					n.Text(c.Key("card-title"), fc.Title).FontSize(13).FontWeight(500).FixedLineHeight(19).SingleLine().Ellipsis("…").MinWidth(0).Grow(1).
						Opacity(footerFrame.Opacity)
					n.Row(c).AlignItems(n.Baseline).Gap(4).Shrink(0).Children(func() {
						n.Text(c, artideckKindLabel(lk.Kind)).FontSize(12).FixedLineHeight(18).TextColor(t.TextMuted)
						inlineSymbol(c, disclosureRight, artideckKindLabel(lk.Kind), n.Font{Family: t.Font, Size: 12, Weight: 400}, 12, t.TextMuted)
					})
				})
				n.Row(c.Key("doc-meta")).FillWidth().AlignItems(n.Baseline).Gap(8).Opacity(footerFrame.Opacity).Children(func() {
					n.Text(c.Key("card-sub"), fc.Subtitle).FontSize(12).FixedLineHeight(18).TextColor(t.TextMuted).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
					if fc.CheckLabel != "" {
						col := t.Success
						if fc.CheckLabel != "CLEAN" {
							col = t.Warning
						}
						n.Text(c, fc.CheckLabel).FontSize(12).FixedLineHeight(18).TextColor(col).Shrink(0)
					}
					if fc.Badge != "" {
						n.Text(c, fc.Badge).FontSize(12).FixedLineHeight(18).TextColor(t.Warning).Shrink(0)
					}
				})
			})
		})
		if docTrigger.Clicked() {
			openCard()
		}
	})
}

// artideckTrailingCards groups previews for mid-sentence Artideck links.
func (v *View) artideckTrailingCards(c *n.Context, t *n.Theme, sessionID, itemID string, links []app.ArtideckLinkMatch, stream *replyStream) {
	if len(links) == 0 {
		return
	}
	n.Column(c.Key("artideck-trailing:"+itemID)).FillWidth().Gap(artideckReplyCardGap).Padding(artideckReplyCardGap, 0, 0).Children(func() {
		for _, lk := range links {
			slotKey := itemID + ":trail:" + app.ArtideckLinkKey(lk)
			v.artideckCardSlot(c, t, sessionID, slotKey, lk, stream.claimCardEntrance(slotKey))
		}
	})
}
