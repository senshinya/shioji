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
	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/chromium"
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
	connKey     string
	workspaceID string
	sessionID   string
	artifact    string
	kind        string
	title       string
	path        string
	page        string
	proxyURL    string
	proxyPort   int
	hubPort     int
	loading     bool
	error       string
	showingList bool
	openSeq     uint64

	rendererError    string
	retriedChromium  bool
	useSystemWebView bool

	chromium       *chromium.Board
	webView        *mygo.WebView
	webViewScope   string
	webViewSession *mygo.Session
	loadedURL      string
	pageLoaded     bool
	appliedDark    bool
	themeApplied   bool
	stageActive    bool
	stageMountSeq  uint64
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
	searchSig       *n.Signal[string]
	connKey         string
	workspaceID     string
	sessionID       string
	epoch           string
	listSeq         uint64
	loaded          bool
	loading         bool
	listRetryAt     time.Time
	listRetries     int
	error           string
	result          protocol.ArtideckListResult
	typeFilter      string // "", "pending", or artifact type
	moduleFilter    string
	search          string
	previews        map[string]n.ImageSource
	cards           map[string]*conversationui.ArtideckCard
	cardUseSeq      uint64
	metaInFlight    map[string]string
	metaQueue       map[string][]artideckCardRequest
	previewInFlight map[string]string
	previewQueue    map[string][]artideckCardRequest
	cardEpochs      map[string]string
	prefetchSig     string
	snapMu          sync.Mutex
	snapshots       map[string]n.ImageSource
	snapLoaded      map[string]bool
}

func (lib *artideckLibraryUI) searchSignal() *n.Signal[string] {
	if lib.searchSig == nil {
		lib.searchSig = n.NewSignal(lib.search)
	}
	return lib.searchSig
}

func (v *View) bumpArtideck() {
	root := v.splitRoot()
	root.bump(root.signals().artideckRev, root.signals().inspectorRev)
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

func (v *View) artideckSnapshotFile(snapKey string) string {
	if v.StatePath == "" {
		return ""
	}
	// Old files can contain a blank WebView captured during navigation.
	sum := sha256.Sum256([]byte("v2|" + snapKey))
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
			entry.Reconnect()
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

func (lib *artideckLibraryUI) getOrCreateCard(cardKey string) *conversationui.ArtideckCard {
	if lib.cards == nil {
		lib.cards = map[string]*conversationui.ArtideckCard{}
	}
	lib.cardUseSeq++
	if entry, ok := lib.cards[cardKey]; ok {
		entry.LastUsed = lib.cardUseSeq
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
			if victim == "" || e.LastUsed < oldest {
				victim = k
				oldest = e.LastUsed
			}
		}
		if victim != "" {
			delete(lib.cards, victim)
		}
	}
	entry := &conversationui.ArtideckCard{LastUsed: lib.cardUseSeq}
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
	if entry.RetryCount >= maxArtideckCardRetries || (!entry.NextRetryAt.IsZero() && time.Now().Before(entry.NextRetryAt)) {
		v.pumpArtideckCardLane(connKey, isPreview)
		return
	}
	if !req.legacyThumb {
		if !req.includePreview && entry.MetaLoaded {
			v.pumpArtideckCardLane(connKey, isPreview)
			return
		}
		if req.includePreview {
			loaded := entry.LightLoaded
			if req.theme == "dark" {
				loaded = entry.DarkLoaded
			}
			if !entry.MetaLoaded || loaded {
				v.pumpArtideckCardLane(connKey, isPreview)
				return
			}
		}
	}
	if req.includePreview && req.artifact == "" && entry.Meta != nil && entry.Meta.Artifact != "" {
		req.artifact = entry.Meta.Artifact
	}
	generation := entry.Generation
	reqKey := req.inflightKey()
	(*inFlight)[connKey] = reqKey

	onRetryableFail := func() {
		entry.RetryCount++
		backoff := min(10*time.Second, time.Second<<min(entry.RetryCount-1, 4))
		entry.NextRetryAt = time.Now().Add(backoff)
	}
	finish := func() {
		if (*inFlight)[connKey] == reqKey {
			delete(*inFlight, connKey)
		}
		v.bumpArtideck()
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
					return
				}
				if entry.Generation != generation {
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
					delete(lib.previews, "card-thumb|"+req.cardKey+"|light")
					delete(lib.previews, "card-thumb|"+req.cardKey+"|dark")
					entry.LightJPEG = res.LightJPEG
					entry.DarkJPEG = res.DarkJPEG
					entry.LightLoaded = true
					entry.DarkLoaded = true
					entry.RetryCount = 0
					entry.NextRetryAt = time.Time{}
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
				return
			}
			if entry.Generation != generation {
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
				entry.Apply(res, req.includePreview, req.theme == "dark")
				if req.includePreview {
					delete(lib.previews, "card-thumb|"+req.cardKey+"|"+req.theme)
				}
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
	seen := make(map[string]bool)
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
			cardKey := scope + "|" + lk.Path
			if seen[cardKey] {
				continue
			}
			seen[cardKey] = true
			entry := lib.getOrCreateCard(cardKey)
			entry.ObserveReply(it.ID)
			if entry.MetaLoaded || entry.RetryCount >= maxArtideckCardRetries || (!entry.NextRetryAt.IsZero() && now.Before(entry.NextRetryAt)) {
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

	if ds != nil {
		lib.syncCardConnectionEpoch(key, ds.ConnectionEpoch)
	}
	cardKey := scope + "|" + lk.Path
	entry := lib.getOrCreateCard(cardKey)
	snapKey := cardKey + "|" + lk.Page + "|" + mode + "|" + entry.SnapshotVersion()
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
			if diskPath := v.artideckSnapshotFile(snapKey); diskPath != "" {
				root := v.splitRoot()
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
					root.post(func() {
						root.bumpArtideck()
					})
				}()
			}
		}
	}

	var meta *protocol.ArtideckArtifact
	if entry.Meta != nil {
		meta = entry.Meta
	} else if lib.connKey == key && lib.workspaceID == wsID && lib.sessionID == sessionID {
		for i := range lib.result.Items {
			it := &lib.result.Items[i]
			if it.ArtifactID == lk.ArtifactID || it.Path == lk.Path {
				meta = it
				break
			}
		}
	}

	themeLoaded := entry.LightLoaded
	if dark {
		themeLoaded = entry.DarkLoaded
	}
	if v.Controller != nil && ds != nil && ds.Connected && lk.Path != "" {
		now := time.Now()
		if ds.WorkerMinor >= protocol.ArtideckCardMinor {
			wantPreview := showsHero && tier1Snap == nil && !themeLoaded
			wantMeta := !entry.MetaLoaded
			if (wantMeta || wantPreview) && entry.RetryCount < maxArtideckCardRetries && (entry.NextRetryAt.IsZero() || !now.Before(entry.NextRetryAt)) {
				artifact := ""
				if !wantMeta && meta != nil {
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
			if showsHero && tier1Snap == nil && !themeLoaded && entry.RetryCount < maxArtideckCardRetries && (entry.NextRetryAt.IsZero() || !now.Before(entry.NextRetryAt)) {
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
		ds.WorkerMinor >= protocol.ArtideckCardMinor && !entry.MetaLoaded && entry.RetryCount < maxArtideckCardRetries
	if !showsHero {
		return artideckCardResolved{meta: meta, loadingMeta: loadingMeta}
	}
	if tier1Snap != nil {
		return artideckCardResolved{meta: meta, thumb: tier1Snap, loadingMeta: loadingMeta}
	}
	b64 := entry.LightJPEG
	if dark {
		b64 = entry.DarkJPEG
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
		ds.WorkerMinor >= protocol.ArtideckMinor && !themeLoaded && entry.RetryCount < maxArtideckCardRetries
	return artideckCardResolved{meta: meta, loadingMeta: loadingMeta, loadingPreview: loadingPreview}
}

func (v *View) scheduleArtideckSnapshot(stage *artideckStageUI, dark bool) {
	if stage == nil || (stage.webView == nil && stage.chromium == nil) || stage.path == "" {
		return
	}
	stage.cancelPendingSnapshot()
	seq := stage.snapSeq.Add(1)
	snapCtx, snapCancel := context.WithCancel(context.Background())
	stage.snapCancel = snapCancel

	var capture func() ([]byte, error)
	if stage.chromium != nil {
		capture = stage.chromium.CapturePage
	} else {
		capture = stage.webView.CapturePage
	}
	connKey := stage.connKey
	wsID := stage.workspaceID
	sessID := stage.sessionID
	artPath := stage.path
	page := stage.page
	root := v.splitRoot()
	lib := v.artideckLibraryFor()

	mode := "light"
	if dark {
		mode = "dark"
	}
	cardKey := connKey + "|" + wsID + "|" + sessID + "|" + artPath
	snapKey := cardKey + "|" + page + "|" + mode + "|" + lib.cards[cardKey].SnapshotVersion()
	diskPath := v.artideckSnapshotFile(snapKey)

	go func() {
		dst := conversationui.CaptureArtideckPreview(snapCtx, capture)
		if dst == nil {
			return
		}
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
		root.post(func() {
			root.bumpArtideck()
		})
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

func (v *View) hasArtideckPendingBadge(sessionID string) (s.Color, bool) {
	key := v.sessionConnectionKey(sessionID)
	wsID := v.sessionWorkspaceID(sessionID)
	lib := v.artideckLibraryFor()
	if lib.connKey == key && lib.workspaceID == wsID {
		for _, it := range lib.result.Items {
			if it.UnreadComments > 0 || it.PendingChoices > 0 || it.PendingAsks > 0 || it.PendingVerify > 0 {
				return s.Hex("#ff9f0a"), true
			}
		}
	}
	stage := v.artideckStageFor()
	if stage.connKey == key && stage.proxyURL != "" && !stage.showingList {
		return s.Hex("#32d769"), true
	}
	return s.Color{}, false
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
	v.bumpArtideck()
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
				v.bumpArtideck()
				return
			}
			lib.loaded = true
			lib.listRetries = 0
			lib.listRetryAt = time.Now().Add(5 * time.Second)
			var res protocol.ArtideckListResult
			if json.Unmarshal(body, &res) == nil {
				lib.result = res
			}
			v.bumpArtideck()
		},
	}) {
		lib.loading = false
		lib.listRetries++
		lib.listRetryAt = time.Now().Add(min(10*time.Second, time.Second<<min(lib.listRetries-1, 4)))
		v.bumpArtideck()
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

// A manual switch lives for this open only. Library round trips and
// inspector remounts retain it, even when another board shares this origin.
func (v *View) beginArtideckOpen() *artideckStageUI {
	stage := v.artideckStageFor()
	stage.cancelPendingSnapshot()
	stage.openSeq++
	if stage.useSystemWebView {
		v.splitRoot().closeArtideckWebView()
	}
	stage.useSystemWebView = false
	stage.retriedChromium = false
	stage.rendererError = ""
	return stage
}

func (v *View) openArtideckCloudTarget(sessionID string, match app.ArtideckLinkMatch, title string) {
	key := v.sessionConnectionKey(sessionID)
	stage := v.beginArtideckOpen()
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
	v.bumpArtideck()
	v.Sync()
}

func (v *View) openArtideckTarget(sessionID, artifact, kind, title, path, page string, _ bool) {
	key := v.sessionConnectionKey(sessionID)
	wsID := v.sessionWorkspaceID(sessionID)
	stage := v.beginArtideckOpen()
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
	v.bumpArtideck()
	v.Sync()

	if v.Controller == nil {
		stage.loading = false
		v.bumpArtideck()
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
				v.bumpArtideck()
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
			v.bumpArtideck()
		},
	}) {
		stage.loading = false
		stage.error = "设备操作繁忙，请重试"
		v.bumpArtideck()
	}
}

func (v *View) openArtideckInBrowser(sessionID, artifact, path, page, cloudURL string) {
	c := n.Current()
	if cloudURL != "" {
		if !n.SafeToOpen(cloudURL) {
			return
		}
		c.OpenURLThen(cloudURL, func(err error) {
			if err != nil {
				v.persistenceModel().Error = err.Error()
				v.Sync()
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
	openURL := c.OpenURL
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
				openURL(res.ProxyURL)
			}
		},
	}) {
		v.persistenceModel().Error = "设备操作繁忙，请重试"
		v.Sync()
	}
}

func (v *View) artideckCardContextMenu(menu *n.Menu, sessionID, artifact, path, page, copyURL string, cloud bool, openInStage func()) {
	c := n.Current()
	key := v.sessionConnectionKey(sessionID)
	ds := v.deviceState(key)
	canOpenBrowser := cloud && n.SafeToOpen(copyURL)
	if !cloud {
		canOpenBrowser = v.Controller != nil && ds != nil && ds.Connected && ds.WorkerMinor >= protocol.ArtideckMinor
	}
	menu.Item("在侧栏中打开").OnClick(func() {
		openInStage()
	})
	menu.Item("在系统浏览器中打开").Disabled(!canOpenBrowser).OnClick(func() {
		cloudURL := ""
		if cloud {
			cloudURL = copyURL
		}
		v.openArtideckInBrowser(sessionID, artifact, path, page, cloudURL)
	})
	if copyURL != "" {
		menu.Separator()
		menu.Item("复制链接").OnClick(func() {
			c.WriteClipboard(copyURL)
		})
	}
}

func (v *View) openArtideckPreviewForPort(item portforward.Mapping) {
	sessionID := v.Model.SessionID
	key := item.ConnectionID
	if key == "" {
		key = v.sessionConnectionKey(sessionID)
	}
	wsID := v.sessionWorkspaceID(sessionID)
	stage := v.beginArtideckOpen()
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
	v.bumpArtideck()
	v.Sync()

	if v.Controller == nil {
		stage.loading = false
		v.bumpArtideck()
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
				v.bumpArtideck()
				return
			}
			var res app.ArtideckOpenResult
			if json.Unmarshal(body, &res) == nil {
				stage.proxyURL = res.ProxyURL
				stage.proxyPort = res.ProxyPort
				stage.hubPort = res.HubPort
				stage.path = res.Path
			}
			v.bumpArtideck()
		},
	}) {
		stage.loading = false
		stage.error = "设备操作繁忙，请重试"
		v.bumpArtideck()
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
	// A Hub URL only identifies the viewer path, not the project's CLI slug.
	v.openArtideckTarget(sessionID, "", match.Kind, match.Kind+"/"+match.ArtifactID, match.Path, match.Page, artideckPrefersWideStage(match.Kind))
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

func (v *View) artideckChromiumFailed(board *chromium.Board, timeout bool) {
	stage := v.artideckStage
	if stage == nil || stage.chromium != board || board == nil {
		return
	}
	v.closeArtideckWebView()
	if stage.loading || stage.proxyURL == "" {
		// The old renderer died while the next board's proxy was opening.
		return
	}
	stage.rendererError = "Chromium 意外退出"
	if timeout {
		stage.rendererError = "Chromium 加载超时"
	} else if stage.retriedChromium {
		stage.rendererError = "Chromium 再次退出"
	}
	v.bumpArtideck()
}

func (v *View) recoverArtideckRenderer(system bool) {
	stage := v.artideckStage
	if stage == nil || stage.rendererError == "" {
		return
	}
	if stage.webView != nil {
		v.closeArtideckWebView()
	}
	stage.rendererError = ""
	stage.retriedChromium = !system
	stage.useSystemWebView = system
	v.bumpArtideck()
}

func (v *View) syncArtideckWebView(t *n.Theme, stage *artideckStageUI) {
	if stage.proxyURL == "" || stage.showingList || stage.rendererError != "" {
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

	// Never reuse a browser across devices, trust domains, or proxy origins.
	if (stage.chromium != nil || stage.webView != nil) && stage.webViewScope != desiredScope {
		v.splitRoot().closeArtideckWebView()
	}

	if !stage.useSystemWebView && stage.webView == nil && chromium.Available() && !v.engineState().fallback {
		changed := stage.chromium == nil || stage.loadedURL != stage.proxyURL || stage.appliedDark != t.Dark
		if stage.chromium == nil {
			stage.chromium = chromium.New(stage.proxyURL, t.Dark)
			root := v.splitRoot()
			if board := stage.chromium; board != nil {
				board.OnFailure(func() { root.artideckChromiumFailed(board, false) })
				stage.webViewScope = desiredScope
				stage.loadedURL = stage.proxyURL
				stage.appliedDark = t.Dark
			} else {
				stage.rendererError = "Chromium 启动失败"
				root.bumpArtideck()
				return
			}
		} else if stage.loadedURL != stage.proxyURL {
			stage.chromium.Load(stage.proxyURL)
			stage.loadedURL = stage.proxyURL
		}
		if stage.chromium != nil {
			if t.Dark != stage.appliedDark {
				stage.chromium.Theme(t.Dark)
				stage.appliedDark = t.Dark
			}
			if changed {
				bg := t.Background
				stage.chromium.SetBackground(bg.R, bg.G, bg.B)
				v.scheduleArtideckSnapshot(stage, t.Dark)
			}
			return
		}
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
			if stage.useSystemWebView {
				stage.rendererError = "系统 WebView 启动失败"
			} else {
				stage.error = "无法创建内嵌视图：" + err.Error()
			}
			v.bumpArtideck()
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
		if stage.useSystemWebView {
			wv.Page().OnDidFailLoad(func(_ *mygo.LoadError) {
				if stage.webView == capturedWV && !stage.pageLoaded {
					stage.rendererError = "系统 WebView 加载失败"
					v.bumpArtideck()
				}
			})
		}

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

func (v *View) artideckOwnsScroll(ev n.ScrollEvent) bool {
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
	if v.artideckStage.chromium != nil {
		v.artideckStage.chromium.Close()
		v.artideckStage.chromium = nil
	}
	if v.artideckStage.webView != nil {
		v.artideckStage.webView.Destroy()
	}
	v.artideckStage.webView = nil
	v.artideckStage.webViewScope = ""
	v.artideckStage.webViewSession = nil
	v.artideckStage.loadedURL = ""
	v.artideckStage.pageLoaded = false
	v.artideckStage.themeApplied = false
}

func (v *View) artideckInspectorBody(t *n.Theme, sessionID string) {
	c := n.Current()
	root := v.splitRoot()
	key := v.sessionConnectionKey(sessionID)
	wsID := v.sessionWorkspaceID(sessionID)
	stage := v.artideckStageFor()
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

	n.Column().Key("artideck-inspector-body").Style(s.Width(s.Fill), s.Height(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
		n.DynamicOn(func() bool {
			root.signals().artideckRev.Get()
			ad := v.artideckDeviceFor(key)
			if stage.showingList && lib.loaded && len(lib.result.Items) == 0 && !lib.result.HubRunning {
				ad = v.ensureArtideckStatusLoaded(key)
			}
			return stage.showingList && ad.loaded && !ad.status.Installed && len(lib.result.Items) == 0 && !lib.result.HubRunning
		}, func(uninstalled bool) {
			if uninstalled {
				n.Column().Style(s.Width(s.Fill), s.Padding(20, 16), s.Gap(10)).Children(func() {
					n.Text("此设备尚未安装 Artideck").Style(s.FontSize(13), s.FontWeight(500))
					n.Text("前往设备设置中的 Artideck 页面一键安装后，即可在此浏览画板、文档与验收报告。").Style(s.FontSize(12), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted))
					n.PrimaryButton("前往设备 Artideck 设置").Key("open-artideck-setup").Style(s.Height(28), s.Padding(0, 12, 0, 12), s.Radius(6), s.FontSize(12), s.AlignSelf(s.Start)).OnClick(func() {
						v.openDeviceArtideckSettings(key)
					})
				})
				return
			}

			// Compact 34-DIP native sub-toolbar.
			n.Row().Key("artideck-subbar").Style(s.Width(s.Fill), s.Height(34), s.NoShrink(true), s.Padding(0, 10), s.Gap(6), s.Align(s.Center), s.BorderColor(s.Palette.Border), s.BorderWidth(0, 0, 1, 0)).Children(func() {
				n.Dynamic(func() {
					root.signals().artideckRev.Get()
					if !stage.showingList {
						configurationAction("‹ 产物库").Key("artideck-back-lib").Style(s.MarginStart(-4)).OnClick(func() {
							stage.cancelPendingSnapshot()
							stage.showingList = true
							v.splitRoot().inspectorWide = false
							v.refreshArtideckLibrary(sessionID)
							v.bumpArtideck()
							v.Sync()
						})
						n.Text(stage.title).Style(s.FontSize(12), s.FontWeight(500), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Grow(1)).TooltipTruncated()
						if stage.proxyURL != "" {
							iconButton(refreshIcon, "刷新当前视图").Key("artideck-reload").OnClick(func() {
								if stage.rendererError != "" {
									root.recoverArtideckRenderer(false)
									return
								}
								if stage.chromium != nil {
									stage.chromium.Reload()
									v.scheduleArtideckSnapshot(stage, t.Dark)
									return
								}
								if stage.webView != nil {
									stage.pageLoaded = false
									stage.themeApplied = false
									stage.webView.Page().Reload()
									v.scheduleArtideckSnapshot(stage, t.Dark)
								}
							})
							iconButton(artideckOpenExternalIcon, "在浏览器中打开").Key("artideck-open-ext").OnClick(func() {
								c.OpenURL(stage.proxyURL)
							})
						}
					} else {
						n.Text("工作区产物库").Style(s.FontSize(12), s.FontWeight(500), s.Grow(1))
						if stage.proxyURL != "" && stage.connKey == key && (wsID == "" || stage.workspaceID == wsID) {
							configurationAction("返回画布").Key("artideck-return-stage").OnClick(func() {
								stage.showingList = false
								v.bumpArtideck()
								v.Sync()
							})
						}
						iconButton(refreshIcon, "刷新产物列表").Key("artideck-refresh-lib").Disabled(lib.loading).OnClick(func() {
							v.refreshArtideckLibrary(sessionID)
						})
					}
				})
			})

			n.DynamicOn(func() bool {
				root.signals().artideckRev.Get()
				return stage.showingList
			}, func(showingList bool) {
				if !showingList {
					v.artideckStageContent(t, stage)
					return
				}
				v.artideckLibraryContent(t, sessionID, lib)
			})
		})
	})
}

func (v *View) openDeviceArtideckSettings(key string) {
	v.devices = true
	v.selectedDevice = key
	v.deviceTab = "artideck"
	v.workspaceEditor = nil
	v.Sync()
}

type artideckStageContentKey struct {
	rendererError    string
	useSystemWebView bool
	errText          string
	loading          bool
	proxyURL         string
	title            string
}

func (v *View) artideckStageContent(t *n.Theme, stage *artideckStageUI) {
	c := n.Current()
	root := v.splitRoot()
	// Keep the trace moving through the handoff from proxy setup to Chromium.
	started := c.Now()
	n.OnCleanup(func() {
		if root.Model.Preferences.ChromiumOnDemand && stage.chromium != nil {
			// A layout change can remount the stage in the same update.
			c.Post(root.syncArtideckResidency)
		}
	})

	n.DynamicOn(func() artideckStageContentKey {
		root.signals().artideckRev.Get()
		return artideckStageContentKey{
			rendererError:    stage.rendererError,
			useSystemWebView: stage.useSystemWebView,
			errText:          stage.error,
			loading:          stage.loading,
			proxyURL:         stage.proxyURL,
			title:            stage.title,
		}
	}, func(key artideckStageContentKey) {
		if key.errText != "" {
			n.Column().Style(s.Width(s.Fill), s.Padding(14), s.Gap(8)).Children(func() {
				configurationInlineError("", key.errText, "", nil)
				configurationAction("重试打开").Style(s.AlignSelf(s.Start)).OnClick(func() {
					v.openArtideckTarget(v.Model.SessionID, stage.artifact, stage.kind, stage.title, stage.path, stage.page, false)
				})
			})
			return
		}
		if key.rendererError != "" {
			root.artideckRecovery(t, key.rendererError)
			return
		}
		if key.loading {
			artideckLoading(started)
			return
		}
		if key.proxyURL == "" {
			n.Column().Style(s.Width(s.Fill), s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Padding(20)).Children(func() {
				n.Text("从产物库选择画板或文档即可在此打开").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			})
			return
		}

		n.Effect(func() {
			v.signals().appearanceSig.Get()
			v.syncArtideckWebView(c.Theme(), stage)
		})

		var stageHost n.Element
		stageHost = n.Column().Key("artideck-stage-surface").Style(s.Width(s.Fill), s.Height(s.Fill), s.Grow(1), s.MinHeight(0))
		stageHost.Children(func() {
			if board := stage.chromium; board != nil {
				n.NativeView(board).Key("artideck-chromium").Style(s.Width(s.Fill), s.Height(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
					if !board.HasFrame() {
						artideckFirstFrameCover(started, board.HasFrame, func() { root.artideckChromiumFailed(board, true) })
					}
				})
				return
			}
			if wv := stage.webView; wv != nil {
				n.WebView(wv).Key("artideck-webview").Style(s.Width(s.Fill), s.Height(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
					if key.useSystemWebView && !stage.pageLoaded {
						artideckFirstFrameCover(started, func() bool { return stage.pageLoaded }, func() {
							if stage.webView == wv {
								stage.rendererError = "系统 WebView 加载超时"
								root.bumpArtideck()
							}
						})
					}
				})
				return
			}
			// Headless / non-native-window fallback (used by ui.Tester unit tests).
			n.Column().Key("artideck-headless-preview").Style(s.Width(s.Fill), s.Grow(1), s.Padding(16), s.Gap(8)).Children(func() {
				n.Text(key.title).Style(s.FontSize(13), s.FontWeight(500))
				n.Text(app.SanitizeArtideckDisplayURL(key.proxyURL)).Style(
					s.FontSize(11),
					s.Font(func() string {
						v.signals().appearanceSig.Get()
						return v.Model.Preferences.CodeFont
					}),
					s.TextColor(s.Palette.TextMuted),
				).Selectable()
				n.Text("内嵌视图已就绪（通过 127.0.0.1 安全隧道连接）").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			})
		})
		stage.stageMountSeq++
		mountSeq := stage.stageMountSeq
		stage.stageActive = true
		if b := stageHost.Bounds(); b.W > 0 && b.H > 0 {
			stage.stageBounds = b
		}
		stageHost.DrawOver(func(_ *n.Painter, r n.Rect) {
			if r.W > 0 && r.H > 0 {
				stage.stageBounds = r
				stage.stageActive = true
			}
		})
		v.setArtideckScrollOwner(func(ev n.ScrollEvent) bool {
			if b := stageHost.Bounds(); b.W > 0 && b.H > 0 {
				stage.stageBounds = b
			}
			return v.artideckOwnsScroll(ev)
		})
		n.OnCleanup(func() {
			if stage.stageMountSeq == mountSeq {
				stage.stageActive = false
				v.setArtideckScrollOwner(nil)
			}
		})
	})
}

func (v *View) artideckRecovery(t *n.Theme, title string) {
	n.Column().Key("artideck-renderer-recovery").Style(
		s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Background(s.Palette.Background),
		s.Align(s.Center), s.Justify(s.Center), s.PaddingBottom(18),
	).Children(func() {
		n.Column().Style(s.Width(112), s.Height(112)).Role(n.RoleNone).Label("Artideck 中断曲线").Draw(func(p *n.Painter, box n.Rect) {
			conversationui.PaintArtideckInterruptedCurve(p, box, p.Theme().Text)
		})
		n.Text(title).Style(s.MarginTop(6), s.FontSize(15), s.FontWeight(600), s.FixedLineHeight(22))
		n.Text("切换引擎仅影响当前画板。").Style(s.MarginTop(5), s.FontSize(12), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted))
		n.Row().Style(s.MarginTop(18), s.Gap(8), s.Align(s.Center)).Children(func() {
			button := s.Of(s.Height(30), s.Radius(7), s.Padding(0, 12), s.FontSize(12), s.FontWeight(500))
			n.PrimaryButton("").Style(button).Label("重试 Chromium").Key("artideck-retry-chromium").Children(func() {
				inlineIconText(refreshIcon, "重试", n.Font{Family: t.Font, Size: 12, Weight: 500}, 14, 5, s.Palette.AccentText)
			}).OnClick(func() { v.recoverArtideckRenderer(false) })
			switchLabel := "切换到系统 WebView"
			if v.artideckStage.useSystemWebView {
				switchLabel = "重试系统 WebView"
			}
			n.Button(switchLabel).Key("artideck-switch-webview").Style(button, s.Background(s.Palette.Background)).OnClick(func() { v.recoverArtideckRenderer(true) })
		})
	})
}

func artideckLoading(started time.Time) {
	c := n.Current()
	n.Column().Key("artideck-loading").Style(
		s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Background(s.Palette.Background),
		s.Align(s.Center), s.Justify(s.Center), s.Gap(8), s.Overflow(s.Clip),
	).Children(func() {
		n.Column().Style(s.Width(loadingCurveSize), s.Height(loadingCurveSize), s.NoShrink(true)).
			Role(n.RoleNone).Label("Artideck 加载曲线").Draw(func(p *n.Painter, box n.Rect) {
			reduced := n.Untrack(c.Preferences).ReduceMotion
			conversationui.PaintArtideckLoadingCurve(p, box, p.Theme().Text, p.Now().Sub(started), reduced)
			if !reduced {
				p.AnimationFrameRate(60)
			}
		})
		label := n.Text("正在加载 Artideck…").Style(s.FontSize(12), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted))
		shimmer(label, s.Palette.TextMuted, s.Palette.Text, started)
	})
}

// Keep the native view mounted at its final size so it can paint behind
// the cover. Check the layer independently of window redraws, which can
// pause while Chromium is the only thing painting.
func artideckFirstFrameCover(started time.Time, ready func() bool, failed func()) {
	c := n.Current()
	waiting := n.NewSignal(true)
	deadline := c.Now().Add(15 * time.Second)
	var check, cancel func()
	check = func() {
		if ready() {
			waiting.Set(false)
			return
		}
		if !c.Now().Before(deadline) {
			failed()
			return
		}
		cancel = c.After(time.Second/30, check)
	}
	cancel = c.After(time.Second/30, check)
	n.OnCleanup(func() { cancel() })
	n.Show(waiting.Get, func() { artideckLoading(started) })
}

func (v *View) artideckLibraryContent(t *n.Theme, sessionID string, lib *artideckLibraryUI) {
	root := v.splitRoot()
	searchSig := lib.searchSignal()

	n.Column().Key("artideck-library").Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Padding(10, 12), s.Gap(8)).Children(func() {
		// Search input (retained across filter/data changes so focus never drops).
		searchInput := textField(searchSig).Placeholder("搜索产物标题、ID 或模块…").OnChange(func() {
			lib.search = searchSig.Peek()
			v.bumpArtideck()
		})
		searchInput.Key("artideck-lib-search").Style(s.Width(s.Fill), s.Height(28), s.Padding(4, 8), s.Radius(6), s.FontSize(12))

		// Type filter chips.
		typeFilters := []struct{ id, label string }{
			{"", "全部"},
			{"pending", "待处理"},
			{"artboard", "画板"},
			{"document", "文档"},
			{"verify", "验收"},
			{"whiteboard", "白板"},
		}
		n.Row().Key("artideck-type-filters").Style(s.Width(s.Fill), s.Gap(4), s.Wrap(true)).Children(func() {
			for _, tf := range typeFilters {
				tf := tf
				btn := control(5).Key("art-tf:"+tf.id).Style(
					s.Height(24), s.Padding(0, 8, 0, 8), s.TextColor(s.Palette.TextMuted),
					s.Dynamic(func() s.Attr {
						root.signals().artideckRev.Get()
						if lib.typeFilter == tf.id {
							return s.Of(s.Background(s.Palette.SurfacePressed), s.TextColor(s.Palette.Text))
						}
						return s.Of()
					}),
				).Label(tf.label)
				btn.Children(func() {
					n.Text(tf.label).Style(s.FontSize(11), s.FixedLineHeight(16), s.SingleLine(true))
				})
				btn.OnClick(func() {
					lib.typeFilter = tf.id
					v.bumpArtideck()
				})
			}
		})

		// Optional modules.json filter row.
		n.Show(func() bool {
			root.signals().artideckRev.Get()
			return len(lib.result.Modules) > 0
		}, func() {
			n.Row().Key("artideck-mod-filters").Style(s.Width(s.Fill), s.Gap(4), s.Wrap(true)).Children(func() {
				n.Dynamic(func() {
					root.signals().artideckRev.Get()
					for _, mod := range lib.result.Modules {
						mod := mod
						label := fmt.Sprintf("%s (%d)", mod.Name, mod.Count)
						btn := control(5).Key("art-mod:"+mod.ID).Style(
							s.Height(22), s.Padding(0, 7, 0, 7), s.TextColor(s.Palette.TextMuted),
							s.Dynamic(func() s.Attr {
								root.signals().artideckRev.Get()
								if lib.moduleFilter == mod.ID {
									return s.Of(s.Background(s.Palette.SurfacePressed), s.TextColor(s.Palette.Text))
								}
								return s.Of()
							}),
						).Label(mod.Name)
						btn.Children(func() {
							n.Text(label).Style(s.FontSize(11), s.FixedLineHeight(16), s.SingleLine(true))
						})
						btn.OnClick(func() {
							if lib.moduleFilter == mod.ID {
								lib.moduleFilter = ""
							} else {
								lib.moduleFilter = mod.ID
							}
							v.bumpArtideck()
						})
					}
				})
			})
		})

		n.Show(func() bool {
			root.signals().artideckRev.Get()
			return lib.error != ""
		}, func() {
			n.Dynamic(func() {
				root.signals().artideckRev.Get()
				if lib.error != "" {
					configurationInlineError("", lib.error, "", nil)
				}
			})
		})

		filteredItems := func() []protocol.ArtideckArtifact {
			root.signals().artideckRev.Get()
			q := searchSig.Get()
			return filterArtideckItems(lib.result.Items, lib.typeFilter, lib.moduleFilter, q)
		}

		n.Show(func() bool {
			root.signals().artideckRev.Get()
			return lib.loading && !lib.loaded
		}, func() {
			n.Text("正在加载工作区产物…").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.Padding(8, 0))
		})

		n.Show(func() bool {
			root.signals().artideckRev.Get()
			return !(lib.loading && !lib.loaded) && len(filteredItems()) == 0
		}, func() {
			n.Text("当前工作区暂无匹配的 Artideck 产物").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.Padding(8, 0))
		})

		n.Show(func() bool {
			root.signals().artideckRev.Get()
			return !(lib.loading && !lib.loaded) && len(filteredItems()) > 0
		}, func() {
			n.List(filteredItems, func(it protocol.ArtideckArtifact) string {
				return it.Artifact
			}, func(it protocol.ArtideckArtifact, _ n.ListRow) {
				row := control(6).Style(s.Width(s.Fill), s.Padding(8, 8)).Label("打开产物：" + it.Title)
				openLibraryItem := func() {
					v.openArtideckTarget(sessionID, it.Artifact, it.Type, it.Title, it.Path, "", artideckPrefersWideStage(it.Type))
				}
				row.ContextMenu(func(menu *n.Menu) {
					v.artideckCardContextMenu(menu, sessionID, it.Artifact, it.Path, "", "", false, openLibraryItem)
				})
				row.Children(func() {
					n.Column().Style(s.Width(s.Fill), s.Gap(3)).Children(func() {
						n.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
							n.Icon(artideckTypeIcon(it.Type)).Style(s.Width(14), s.Height(14), s.TextColor(s.Palette.TextMuted), s.NoShrink(true)).Role(n.RoleNone)
							n.Text(it.Title).Style(s.FontSize(12), s.FontWeight(500), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Grow(1))
							if badge := artideckItemBadge(it); badge != "" {
								n.Text(badge).Style(s.FontSize(11), s.TextColor(s.Palette.Warning), s.NoShrink(true))
							}
						})
						meta := it.Artifact
						if len(it.Modules) > 0 {
							meta += " · " + strings.Join(it.Modules, ", ")
						}
						n.Text(meta).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Ellipsis("…"), s.Width(s.Fill))
					})
				})
				row.OnClick(func() {
					openLibraryItem()
				})
			}).Key("artideck-lib-list").Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Label("工作区 Artideck 产物列表")
		})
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

var (
	colorArtideckCardSurface  = s.LightDark(s.Hex("#ffffff"), s.Hex("#202020"))
	colorArtideckMediaSurface = s.LightDark(s.Hex("#f5f5f5"), s.Hex("#181818"))
)

// artideckCardSlot renders one Artideck inline card with fixed frame-1 geometry:
//   - visual kinds (artboard, whiteboard, slides, report, storyboard, html) always
//     reserve the 148 DIP hero preview slot + 2-row footer from frame 1 so image
//     hydration crossfades in place with zero height shift,
//   - document, verify, preview, and Cloud links always render a fixed 2-row compact
//     card with zero height shift,
//   - height ownership remains with the enclosing reply container in streaming.go.
func (v *View) artideckCardSlot(t *n.Theme, sessionID, slotKey string, lk app.ArtideckLinkMatch, liveEntrance bool) {
	c := n.Current()
	root := v.splitRoot()
	showsHero := app.ArtideckCardShowsHero(lk.Kind, lk.Cloud)
	reduceMotion := n.Untrack(c.Preferences).ReduceMotion

	initEnter := float32(1)
	if liveEntrance && !reduceMotion {
		initEnter = 0
	}
	enterAnim := n.NewAnimated(initEnter, motionAnimation(200*time.Millisecond))
	if liveEntrance && !reduceMotion {
		enterAnim.Animate(1, motionAnimation(200*time.Millisecond))
	}

	spoiler := &conversationui.ArtideckSpoilerState{}
	footerState := &conversationui.ArtideckFooterFadeState{}
	frameTick := n.NewSignal(uint64(0))
	var needsFrame atomic.Bool
	animLoop := n.OnFrame(func(n.Frame) bool {
		frameTick.Set(frameTick.Peek() + 1)
		return needsFrame.Load()
	})
	animLoop.Stop()
	ensureLoop := func() {
		if needsFrame.Load() {
			animLoop.Start()
		}
	}

	host := n.Column().Key("artideck-slot:"+slotKey).Style(s.Width(s.Fill), s.Overflow(s.Clip))
	host.Children(func() {
		n.Dynamic(func() {
			root.signals().artideckRev.Get()
			v.signals().appearanceSig.Get()

			curTheme := c.Theme()
			reduce := c.Preferences().ReduceMotion
			resolved := v.resolveArtideckCardData(sessionID, lk, curTheme.Dark)
			meta, thumb, loadingMeta, loadingPreview := resolved.meta, resolved.thumb, resolved.loadingMeta, resolved.loadingPreview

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
			footerInput := conversationui.ArtideckFooterContent{
				Title:      title,
				Subtitle:   footerSub,
				CheckLabel: checkLabel,
				Badge:      badge,
			}

			type sampledFrames struct {
				spoiler conversationui.ArtideckSpoilerFrame
				footer  conversationui.ArtideckFooterFadeFrame
			}
			sampleFrames := func() *sampledFrames {
				var sf conversationui.ArtideckSpoilerFrame
				if showsHero {
					sf = spoiler.Sample(c.Now(), slotKey, thumb != nil, loadingPreview, curTheme.Dark, reduce, true)
				}
				ff := footerState.Sample(c.Now(), meta != nil || lk.Cloud, loadingMeta, footerInput, reduce, true)
				need := sf.NeedsBuildFrame || ff.NeedsBuildFrame
				needsFrame.Store(need)
				if need {
					ensureLoop()
				}
				return &sampledFrames{spoiler: sf, footer: ff}
			}
			frameMemo := n.NewMemo(func() *sampledFrames {
				frameTick.Get()
				return sampleFrames()
			})
			// Sample once on structural mount so animLoop starts immediately if needed.
			_ = n.Untrack(frameMemo.Get)

			defaultWide := artideckPrefersWideStage(lk.Kind)
			var artifactRef string
			if meta != nil {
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
				v.artideckCardContextMenu(menu, sessionID, artifactRef, lk.Path, lk.Page, lk.DisplayURL, lk.Cloud, openCard)
			}

			card := n.Column().Key("art-card:"+app.ArtideckLinkKey(lk)).Style(
				s.Width(s.Fill), s.MaxWidth(440), s.Radius(10),
				s.Background(colorArtideckCardSurface),
				s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Overflow(s.Clip),
				s.Opacity(enterAnim.Get),
				s.Y(func() float32 { return 5 * (1 - enterAnim.Get()) }),
			)
			card.Children(func() {
				if showsHero {
					heroTrigger := control(0).Style(s.Width(s.Fill)).Label("打开 " + title).ContextMenu(cardMenu)
					heroTrigger.Children(func() {
						n.Column().Style(s.Width(s.Fill)).Children(func() {
							n.Box().Key("hero-media").Style(
								s.Width(s.Fill), s.Height(148),
								s.Background(colorArtideckMediaSurface), s.BorderColor(s.Palette.Border),
								s.Overflow(s.Clip), s.BorderWidth(0, 0, 1, 0),
							).Children(func() {
								n.Dynamic(func() {
									spoilerFrame := frameMemo.Get().spoiler
									if spoilerFrame.IconOpacity > 0.005 {
										n.Column().Key("hero-placeholder").Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
											n.Icon(artideckTypeIcon(lk.Kind)).Style(s.Width(22), s.Height(22), s.TextColor(s.Palette.TextMuted), s.Opacity(0.42*spoilerFrame.IconOpacity)).Role(n.RoleNone)
										})
									}
									if thumb != nil && spoilerFrame.ShowBaseImage {
										thumbSrc := thumb
										n.Image(func() n.ImageSource { return thumbSrc }).Fit(n.Cover).Key("thumb-img").Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0))
									}
									if spoilerFrame.ShowCover {
										cover := n.Box().Key("hero-spoiler-cover").Style(
											s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
											s.Opacity(spoilerFrame.CoverOpacity),
										).PassThrough(true).Role(n.RoleNone)
										if spoilerFrame.HasHoleMask {
											cover.Mask(n.Mask{Image: spoilerFrame.HoleMask})
										}
										cover.Children(func() {
											if spoilerFrame.BlurredOpacity < 0.995 {
												n.Box().Key("hero-spoiler-bg").Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0)).PassThrough(true).Role(n.RoleNone).
													Draw(func(p *n.Painter, r n.Rect) {
														spoilerFrame.PaintBackdrop(p, r)
													})
											}
											if thumb != nil && spoilerFrame.BlurredOpacity > 0.005 {
												thumbSrc := thumb
												n.Image(func() n.ImageSource { return thumbSrc }).Fit(n.Cover).Key("hero-spoiler-blur").Style(
													s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
													s.Opacity(spoilerFrame.BlurredOpacity),
													s.Scale(spoilerFrame.BlurredScale),
												).Blur(spoilerFrame.BlurredBlur)
											}
											n.Box().Key("hero-spoiler-dust").Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0)).PassThrough(true).Role(n.RoleNone).
												Draw(func(p *n.Painter, r n.Rect) {
													spoilerFrame.PaintDust(p, r)
												})
										})
									}
								})
							})
							n.Column().Key("hero-foot").Style(s.Width(s.Fill), s.Padding(11, 14), s.Gap(4)).Children(func() {
								n.Row().Style(s.Width(s.Fill), s.Align(s.Baseline), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
									n.Text(func() string { return frameMemo.Get().footer.Content.Title }).Key("card-title").Style(
										s.FontSize(13), s.FontWeight(500), s.FixedLineHeight(19), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Grow(1),
										s.Opacity(func() float32 { return frameMemo.Get().footer.Opacity }),
									)
									inlineSymbol(disclosureRight, title, n.Font{Family: curTheme.Font, Size: 13, Weight: 400}, 13, s.Palette.TextMuted)
								})
								n.Row().Key("hero-meta").Style(s.Width(s.Fill), s.Align(s.Baseline), s.Gap(8), s.Opacity(func() float32 { return frameMemo.Get().footer.Opacity })).Children(func() {
									n.Text(func() string { return frameMemo.Get().footer.Content.Subtitle }).Key("card-meta").Style(s.FontSize(12), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1))
									n.DynamicOn(func() [2]string {
										fc := frameMemo.Get().footer.Content
										return [2]string{fc.CheckLabel, fc.Badge}
									}, func(tags [2]string) {
										if tags[0] != "" {
											col := s.Palette.Success
											if tags[0] != "CLEAN" {
												col = s.Palette.Warning
											}
											n.Text(tags[0]).Style(s.FontSize(12), s.FixedLineHeight(18), s.TextColor(col), s.SingleLine(true), s.NoShrink(true))
										}
										if tags[1] != "" {
											n.Text(tags[1]).Style(s.FontSize(12), s.FixedLineHeight(18), s.TextColor(s.Palette.Warning), s.SingleLine(true), s.NoShrink(true))
										}
									})
								})
							})
						})
					})
					heroTrigger.OnClick(func() {
						openCard()
					})
					return
				}

				docTrigger := control(0).Style(s.Width(s.Fill), s.Padding(11, 14)).Label("打开 " + title).ContextMenu(cardMenu)
				docTrigger.Children(func() {
					n.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
						n.Row().Style(s.Width(s.Fill), s.Align(s.Baseline), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
							n.Text(func() string { return frameMemo.Get().footer.Content.Title }).Key("card-title").Style(
								s.FontSize(13), s.FontWeight(500), s.FixedLineHeight(19), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Grow(1),
								s.Opacity(func() float32 { return frameMemo.Get().footer.Opacity }),
							)
							n.Row().Style(s.Align(s.Baseline), s.Gap(4), s.NoShrink(true)).Children(func() {
								n.Text(artideckKindLabel(lk.Kind)).Style(s.FontSize(12), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted))
								inlineSymbol(disclosureRight, artideckKindLabel(lk.Kind), n.Font{Family: curTheme.Font, Size: 12, Weight: 400}, 12, s.Palette.TextMuted)
							})
						})
						n.Row().Key("doc-meta").Style(s.Width(s.Fill), s.Align(s.Baseline), s.Gap(8), s.Opacity(func() float32 { return frameMemo.Get().footer.Opacity })).Children(func() {
							n.Text(func() string { return frameMemo.Get().footer.Content.Subtitle }).Key("card-sub").Style(s.FontSize(12), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1))
							n.DynamicOn(func() [2]string {
								fc := frameMemo.Get().footer.Content
								return [2]string{fc.CheckLabel, fc.Badge}
							}, func(tags [2]string) {
								if tags[0] != "" {
									col := s.Palette.Success
									if tags[0] != "CLEAN" {
										col = s.Palette.Warning
									}
									n.Text(tags[0]).Style(s.FontSize(12), s.FixedLineHeight(18), s.TextColor(col), s.NoShrink(true))
								}
								if tags[1] != "" {
									n.Text(tags[1]).Style(s.FontSize(12), s.FixedLineHeight(18), s.TextColor(s.Palette.Warning), s.NoShrink(true))
								}
							})
						})
					})
				})
				docTrigger.OnClick(func() {
					openCard()
				})
			})
		})
	})
}

// artideckTrailingCards groups previews for mid-sentence Artideck links.
func (v *View) artideckTrailingCards(t *n.Theme, sessionID, itemID string, links []app.ArtideckLinkMatch, stream *replyStream) {
	if len(links) == 0 {
		return
	}
	n.Column().Key("artideck-trailing:"+itemID).Style(s.Width(s.Fill), s.Gap(artideckReplyCardGap), s.Padding(artideckReplyCardGap, 0, 0)).Children(func() {
		for _, lk := range links {
			slotKey := itemID + ":trail:" + app.ArtideckLinkKey(lk)
			v.artideckCardSlot(t, sessionID, slotKey, lk, stream.claimCardEntrance(slotKey))
		}
	})
}
