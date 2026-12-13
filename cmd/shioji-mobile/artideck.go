//go:build ios || android

package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/draw"
	_ "image/jpeg"
	_ "image/png"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	xdraw "golang.org/x/image/draw"
	"shioji/internal/app"
	"shioji/internal/conversationui"
	"shioji/internal/domain"
	"shioji/internal/protocol"
	uiassets "shioji/internal/ui/assets"
)

const (
	maxMobileArtideckPreviews  = 32
	maxMobileArtideckCards     = 64
	maxMobileArtideckPending   = 12
	maxMobileArtideckSnapshots = 32
	maxMobileArtideckRetries   = 3
)

var (
	mobileArtideckBoardSymbol      = mobileSymbol(`<rect width="7" height="7" x="3" y="3" rx="1"/><rect width="7" height="7" x="14" y="3" rx="1"/><rect width="7" height="7" x="3" y="14" rx="1"/><rect width="7" height="7" x="14" y="14" rx="1"/>`)
	mobileArtideckWhiteboardSymbol = mobileSymbol(`<rect width="18" height="12" x="3" y="4" rx="2"/><path d="m8 20 4-4 4 4"/>`)
)

type mobileArtideckCardState struct {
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

type mobileArtideckCardRequest struct {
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

type mobileArtideckState struct {
	connKey         string
	epoch           string
	loaded          bool
	loading         bool
	installing      bool
	busy            bool
	status          protocol.ArtideckStatus
	mode            string // "仅 Artifacts" or "完整工作流"
	error           string
	notice          string
	listLoaded      bool
	listLoading     bool
	listRetryAt     time.Time
	listRetries     int
	listWorkspace   string
	listSession     string
	listSeq         uint64
	items           []protocol.ArtideckArtifact
	previews        map[string]ui.ImageSource
	cards           map[string]*mobileArtideckCardState
	cardUseSeq      uint64
	metaInFlight    string
	metaQueue       []mobileArtideckCardRequest
	previewInFlight string
	previewQueue    []mobileArtideckCardRequest
	prefetchSig     string
	snapMu          sync.Mutex
	snapshots       map[string]ui.ImageSource
	previewMode     bool
	previewURL      string
}

func (a *mobileApp) artideckConnKey() string {
	if a.model.ActiveConnection != "" {
		return a.model.ActiveConnection
	}
	if a.model.Snapshot.DeviceID != "" {
		return a.model.Snapshot.DeviceID
	}
	if a.controller != nil && a.controller.ExpectedDeviceID != "" {
		return a.controller.ExpectedDeviceID
	}
	return "default"
}

func (a *mobileApp) artideckDeviceID() string {
	if a.model.Snapshot.DeviceID != "" {
		return a.model.Snapshot.DeviceID
	}
	if a.controller != nil {
		return a.controller.ExpectedDeviceID
	}
	return ""
}

func (a *mobileApp) artideckState() *mobileArtideckState {
	if a.artideck == nil {
		a.artideck = &mobileArtideckState{mode: "仅 Artifacts"}
	}
	if a.artideck.previewMode {
		return a.artideck
	}
	connKey := a.artideckConnKey()
	if a.artideck.connKey != "" && a.artideck.connKey != connKey {
		a.artideck.connKey = connKey
		a.artideck.epoch = a.model.ConnectionEpoch
		a.artideck.loaded = false
		a.artideck.loading = false
		a.artideck.installing = false
		a.artideck.busy = false
		a.artideck.status = protocol.ArtideckStatus{}
		a.artideck.listLoaded = false
		a.artideck.listLoading = false
		a.artideck.listRetryAt = time.Time{}
		a.artideck.listRetries = 0
		a.artideck.listWorkspace = ""
		a.artideck.listSession = ""
		a.artideck.listSeq++
		a.artideck.items = nil
		a.artideck.previews = nil
		a.artideck.cards = nil
		a.artideck.metaInFlight = ""
		a.artideck.metaQueue = nil
		a.artideck.previewInFlight = ""
		a.artideck.previewQueue = nil
		a.artideck.prefetchSig = ""
		a.artideck.snapMu.Lock()
		a.artideck.snapshots = nil
		a.artideck.snapMu.Unlock()
		a.artideck.error = ""
		a.artideck.notice = ""
		return a.artideck
	}
	a.artideck.connKey = connKey
	if a.model.ConnectionEpoch != "" && a.artideck.epoch != a.model.ConnectionEpoch {
		a.artideck.epoch = a.model.ConnectionEpoch
		a.artideck.loaded = false
		a.artideck.loading = false
		a.artideck.installing = false
		a.artideck.busy = false
		a.artideck.listLoaded = false
		a.artideck.listLoading = false
		a.artideck.listRetryAt = time.Time{}
		a.artideck.listRetries = 0
		a.artideck.listSeq++
		a.artideck.metaInFlight = ""
		a.artideck.metaQueue = nil
		a.artideck.previewInFlight = ""
		a.artideck.previewQueue = nil
		a.artideck.prefetchSig = ""
		for _, entry := range a.artideck.cards {
			entry.retryCount = 0
			entry.nextRetryAt = time.Time{}
		}
		a.artideck.error = ""
	}
	return a.artideck
}

func (st *mobileArtideckState) decodeBase64(key, b64 string) ui.ImageSource {
	if b64 == "" {
		return nil
	}
	if st.previews == nil {
		st.previews = map[string]ui.ImageSource{}
	}
	if cached, ok := st.previews[key]; ok {
		return cached
	}
	if len(st.previews) >= maxMobileArtideckPreviews {
		clear(st.previews)
	}
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		st.previews[key] = nil
		return nil
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 4096 || cfg.Height > 4096 {
		st.previews[key] = nil
		return nil
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		st.previews[key] = nil
		return nil
	}
	b := img.Bounds()
	nrgba := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(nrgba, nrgba.Bounds(), img, b.Min, draw.Src)
	src := ui.NewBitmap(nrgba)
	st.previews[key] = src
	return src
}

func (req mobileArtideckCardRequest) inflightKey() string {
	if req.includePreview {
		return req.cardKey + "|preview|" + req.theme
	}
	return req.cardKey + "|meta"
}

func (st *mobileArtideckState) isCardInFlight(cardKey string) bool {
	prefix := cardKey + "|"
	return st.metaInFlight == cardKey || strings.HasPrefix(st.metaInFlight, prefix) ||
		st.previewInFlight == cardKey || strings.HasPrefix(st.previewInFlight, prefix)
}

func (st *mobileArtideckState) getOrCreateCard(cardKey string) *mobileArtideckCardState {
	if st.cards == nil {
		st.cards = map[string]*mobileArtideckCardState{}
	}
	st.cardUseSeq++
	if entry, ok := st.cards[cardKey]; ok {
		entry.lastUsed = st.cardUseSeq
		return entry
	}
	if len(st.cards) >= maxMobileArtideckCards {
		var victim string
		var oldest uint64
		for k, e := range st.cards {
			if st.isCardInFlight(k) {
				continue
			}
			if victim == "" || e.lastUsed < oldest {
				victim = k
				oldest = e.lastUsed
			}
		}
		if victim != "" {
			delete(st.cards, victim)
		}
	}
	entry := &mobileArtideckCardState{lastUsed: st.cardUseSeq}
	st.cards[cardKey] = entry
	return entry
}

func (a *mobileApp) enqueueMobileArtideckCardRequest(req mobileArtideckCardRequest) {
	st := a.artideckState()
	reqKey := req.inflightKey()
	isPreview := req.includePreview || req.legacyThumb
	inFlight := &st.metaInFlight
	queue := &st.metaQueue
	if isPreview {
		inFlight = &st.previewInFlight
		queue = &st.previewQueue
	}
	if *inFlight == reqKey {
		return
	}
	for i := range *queue {
		if (*queue)[i].cardKey == req.cardKey {
			if isPreview {
				(*queue)[i].theme = req.theme
			}
			return
		}
	}
	if len(*queue) >= maxMobileArtideckPending {
		return
	}
	*queue = append(*queue, req)
	a.pumpMobileArtideckCardLane(isPreview)
}

func (a *mobileApp) pumpMobileArtideckCardLane(isPreview bool) {
	st := a.artideckState()
	if st.previewMode || a.controller == nil || !a.model.Connected || a.model.WorkerMinor < protocol.ArtideckMinor {
		return
	}
	inFlight := &st.metaInFlight
	queue := &st.metaQueue
	if isPreview {
		inFlight = &st.previewInFlight
		queue = &st.previewQueue
	}
	if *inFlight != "" || len(*queue) == 0 {
		return
	}
	req := (*queue)[0]
	*queue = (*queue)[1:]
	if req.epoch != a.model.ConnectionEpoch || req.connKey != a.artideckConnKey() {
		a.pumpMobileArtideckCardLane(isPreview)
		return
	}
	entry := st.getOrCreateCard(req.cardKey)
	if entry.retryCount >= maxMobileArtideckRetries || (!entry.nextRetryAt.IsZero() && time.Now().Before(entry.nextRetryAt)) {
		a.pumpMobileArtideckCardLane(isPreview)
		return
	}
	if !req.legacyThumb {
		if !req.includePreview && entry.metaLoaded {
			a.pumpMobileArtideckCardLane(isPreview)
			return
		}
		if req.includePreview {
			loaded := entry.lightLoaded
			if req.theme == "dark" {
				loaded = entry.darkLoaded
			}
			if loaded {
				a.pumpMobileArtideckCardLane(isPreview)
				return
			}
		}
	}
	if req.artifact == "" && entry.meta != nil && entry.meta.Artifact != "" {
		req.artifact = entry.meta.Artifact
	}
	reqKey := req.inflightKey()
	*inFlight = reqKey

	onRetryableFail := func() {
		entry.retryCount++
		backoff := min(10*time.Second, time.Second<<min(entry.retryCount-1, 4))
		entry.nextRetryAt = time.Now().Add(backoff)
	}
	finish := func() {
		if *inFlight == reqKey {
			*inFlight = ""
		}
		a.pumpMobileArtideckCardLane(isPreview)
		a.refresh()
	}

	if req.legacyThumb {
		if !a.controller.Do(app.Job{
			ConnectionID: a.model.ActiveConnection,
			Method:       "artideck.thumbnail",
			Input: protocol.ArtideckThumbQuery{
				WorkspaceID: req.workspaceID,
				SessionID:   req.sessionID,
				Artifact:    req.artifact,
				Path:        req.path,
			},
			Apply: func(_ *app.Model, body json.RawMessage, err error) {
				if a.model.ConnectionEpoch != req.epoch || a.artideckConnKey() != req.connKey {
					if *inFlight == reqKey {
						*inFlight = ""
					}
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
			if *inFlight == reqKey {
				*inFlight = ""
			}
		}
		return
	}

	if !a.controller.Do(app.Job{
		ConnectionID: a.model.ActiveConnection,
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
			if a.model.ConnectionEpoch != req.epoch || a.artideckConnKey() != req.connKey {
				if *inFlight == reqKey {
					*inFlight = ""
				}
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
		if *inFlight == reqKey {
			*inFlight = ""
		}
	}
}

func (a *mobileApp) prefetchMobileSessionArtideckMeta(session domain.Session, items []domain.Item) {
	if session.ID == "" || len(items) == 0 || a.controller == nil || !a.model.Connected || a.model.WorkerMinor < protocol.ArtideckCardMinor {
		return
	}
	st := a.artideckState()
	if st.previewMode || (st.loaded && !st.status.Installed) {
		return
	}
	last := items[len(items)-1]
	sig := fmt.Sprintf("%s|%s|%s|%s|%d|%s|%d|%t", st.connKey, a.model.ConnectionEpoch, session.WorkspaceID, session.ID, len(items), last.ID, len(last.Text), last.Final)
	if st.prefetchSig == sig {
		return
	}
	st.prefetchSig = sig

	scope := st.connKey + "|" + session.WorkspaceID + "|" + session.ID
	now := time.Now()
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
		links := app.PrefetchArtideckLinks(it.Text, it.Final, st.status)
		for _, lk := range links {
			if dispatched >= maxPrefetchLinks {
				break
			}
			cardKey := scope + "|" + lk.Kind + ":" + lk.ArtifactID
			entry := st.getOrCreateCard(cardKey)
			if entry.metaLoaded || entry.retryCount >= maxMobileArtideckRetries || (!entry.nextRetryAt.IsZero() && now.Before(entry.nextRetryAt)) {
				continue
			}
			a.enqueueMobileArtideckCardRequest(mobileArtideckCardRequest{
				cardKey:        cardKey,
				connKey:        st.connKey,
				workspaceID:    session.WorkspaceID,
				sessionID:      session.ID,
				path:           lk.Path,
				includePreview: false,
				epoch:          a.model.ConnectionEpoch,
			})
			dispatched++
		}
	}
}

type mobileArtideckCardResolved struct {
	meta           *protocol.ArtideckArtifact
	thumb          ui.ImageSource
	loadingMeta    bool
	loadingPreview bool
}

func (a *mobileApp) resolveMobileArtideckCardData(session domain.Session, lk app.ArtideckLinkMatch, dark bool) mobileArtideckCardResolved {
	if lk.Cloud {
		return mobileArtideckCardResolved{}
	}
	st := a.artideckState()
	showsHero := app.ArtideckCardShowsHero(lk.Kind, lk.Cloud)
	mode := "light"
	if dark {
		mode = "dark"
	}
	scope := st.connKey + "|" + session.WorkspaceID + "|" + session.ID

	var tier1Snap ui.ImageSource
	if showsHero {
		if st.previewMode && lk.Kind == "artboard" {
			tier1Snap = uiassets.ArtideckShowcaseImage("artboard", dark)
		} else {
			snapKey := scope + "|" + lk.Path + "|" + lk.Page + "|" + mode
			st.snapMu.Lock()
			tier1Snap = st.snapshots[snapKey]
			st.snapMu.Unlock()
		}
	}

	cardKey := scope + "|" + lk.Kind + ":" + lk.ArtifactID
	entry := st.getOrCreateCard(cardKey)

	var meta *protocol.ArtideckArtifact
	if entry.meta != nil {
		meta = entry.meta
	} else if st.listWorkspace == session.WorkspaceID && (st.previewMode || st.listSession == session.ID) {
		for i := range st.items {
			it := &st.items[i]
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
	if !st.previewMode && a.controller != nil && a.model.Connected && lk.Path != "" {
		now := time.Now()
		if a.model.WorkerMinor >= protocol.ArtideckCardMinor {
			wantPreview := showsHero && tier1Snap == nil && !themeLoaded
			wantMeta := !entry.metaLoaded
			if (wantMeta || wantPreview) && entry.retryCount < maxMobileArtideckRetries && (entry.nextRetryAt.IsZero() || !now.Before(entry.nextRetryAt)) {
				artifact := ""
				if meta != nil {
					artifact = meta.Artifact
				}
				if wantMeta {
					a.enqueueMobileArtideckCardRequest(mobileArtideckCardRequest{
						cardKey:        cardKey,
						connKey:        st.connKey,
						workspaceID:    session.WorkspaceID,
						sessionID:      session.ID,
						path:           lk.Path,
						artifact:       artifact,
						theme:          mode,
						includePreview: false,
						epoch:          a.model.ConnectionEpoch,
					})
				} else if wantPreview {
					a.enqueueMobileArtideckCardRequest(mobileArtideckCardRequest{
						cardKey:        cardKey,
						connKey:        st.connKey,
						workspaceID:    session.WorkspaceID,
						sessionID:      session.ID,
						path:           lk.Path,
						artifact:       artifact,
						theme:          mode,
						includePreview: true,
						epoch:          a.model.ConnectionEpoch,
					})
				}
			}
		} else if a.model.WorkerMinor >= protocol.ArtideckMinor {
			if meta == nil && !st.listLoading && st.listRetries < maxMobileArtideckRetries && (st.listRetryAt.IsZero() || !now.Before(st.listRetryAt)) {
				a.ensureMobileArtideckList(session)
			}
			if showsHero && tier1Snap == nil && !themeLoaded && entry.retryCount < maxMobileArtideckRetries && (entry.nextRetryAt.IsZero() || !now.Before(entry.nextRetryAt)) {
				artifact := ""
				if meta != nil {
					artifact = meta.Artifact
				}
				a.enqueueMobileArtideckCardRequest(mobileArtideckCardRequest{
					cardKey:        cardKey,
					connKey:        st.connKey,
					workspaceID:    session.WorkspaceID,
					sessionID:      session.ID,
					path:           lk.Path,
					artifact:       artifact,
					theme:          mode,
					includePreview: true,
					legacyThumb:    true,
					epoch:          a.model.ConnectionEpoch,
				})
			}
		}
	}

	loadingMeta := meta == nil && !st.previewMode && a.controller != nil && a.model.Connected && lk.Path != "" &&
		a.model.WorkerMinor >= protocol.ArtideckCardMinor && !entry.metaLoaded && entry.retryCount < maxMobileArtideckRetries
	if !showsHero {
		return mobileArtideckCardResolved{meta: meta, loadingMeta: loadingMeta}
	}
	if tier1Snap != nil {
		return mobileArtideckCardResolved{meta: meta, thumb: tier1Snap, loadingMeta: loadingMeta}
	}
	b64 := entry.lightJPEG
	if dark {
		b64 = entry.darkJPEG
	}
	if b64 != "" {
		if bmp := st.decodeBase64("card|"+cardKey+"|"+mode, b64); bmp != nil {
			return mobileArtideckCardResolved{meta: meta, thumb: bmp, loadingMeta: loadingMeta}
		}
	}
	if a.model.WorkerMinor < protocol.ArtideckCardMinor && meta != nil && meta.PreviewJPEG != "" {
		if bmp := st.decodeBase64(scope+"|"+meta.Artifact+"|"+meta.ModifiedAt, meta.PreviewJPEG); bmp != nil {
			return mobileArtideckCardResolved{meta: meta, thumb: bmp, loadingMeta: loadingMeta}
		}
	}
	loadingPreview := !st.previewMode && a.controller != nil && a.model.Connected && lk.Path != "" &&
		a.model.WorkerMinor >= protocol.ArtideckMinor && !themeLoaded && entry.retryCount < maxMobileArtideckRetries
	return mobileArtideckCardResolved{meta: meta, loadingMeta: loadingMeta, loadingPreview: loadingPreview}
}

func (a *mobileApp) refreshMobileArtideckStatus(w *mygo.Window) {
	st := a.artideckState()
	if st.previewMode || st.loading || a.controller == nil || !a.model.Connected || a.model.WorkerMinor < protocol.ArtideckMinor {
		return
	}
	epoch := a.model.ConnectionEpoch
	connKey := st.connKey
	st.loading = true
	st.error = ""
	if !a.controller.Do(app.Job{
		ConnectionID: a.model.ActiveConnection,
		Method:       "artideck.status",
		Apply: func(_ *app.Model, body json.RawMessage, err error) {
			if a.model.ConnectionEpoch != epoch || a.artideckConnKey() != connKey {
				return
			}
			st.loading = false
			if err != nil {
				st.error = err.Error()
			} else {
				st.loaded = true
				var res protocol.ArtideckStatus
				if json.Unmarshal(body, &res) == nil {
					st.status = res
				}
			}
			a.bump(a.signals().artideckRev)
		},
	}) {
		st.loading = false
	}
}

func (a *mobileApp) ensureMobileArtideckList(session domain.Session) {
	st := a.artideckState()
	if st.previewMode || a.controller == nil || !a.model.Connected || a.model.WorkerMinor < protocol.ArtideckMinor {
		return
	}
	scopeChanged := st.listWorkspace != session.WorkspaceID || st.listSession != session.ID
	if !scopeChanged && st.listLoading {
		return
	}
	if scopeChanged {
		st.items = nil
		st.listLoaded = false
		st.listRetryAt = time.Time{}
		st.listRetries = 0
	}
	epoch := a.model.ConnectionEpoch
	connKey := st.connKey
	st.listSeq++
	reqSeq := st.listSeq
	st.listLoading = true
	st.listWorkspace = session.WorkspaceID
	st.listSession = session.ID
	if !a.controller.Do(app.Job{
		ConnectionID: a.model.ActiveConnection,
		Method:       "artideck.list",
		Input: protocol.ArtideckListQuery{
			WorkspaceID: session.WorkspaceID,
			SessionID:   session.ID,
		},
		Apply: func(_ *app.Model, body json.RawMessage, err error) {
			if st.listSeq != reqSeq || a.model.ConnectionEpoch != epoch || a.artideckConnKey() != connKey {
				return
			}
			st.listLoading = false
			if err != nil {
				st.listRetries++
				st.listRetryAt = time.Now().Add(min(10*time.Second, time.Second<<min(st.listRetries-1, 4)))
				a.refresh()
				return
			}
			st.listLoaded = true
			st.listRetries = 0
			st.listRetryAt = time.Now().Add(5 * time.Second)
			var res protocol.ArtideckListResult
			if json.Unmarshal(body, &res) == nil {
				st.items = res.Items
			}
			a.refresh()
		},
	}) {
		st.listLoading = false
		st.listRetries++
		st.listRetryAt = time.Now().Add(min(10*time.Second, time.Second<<min(st.listRetries-1, 4)))
	}
}

func (a *mobileApp) installMobileArtideck(w *mygo.Window, update bool) {
	st := a.artideckState()
	if st.previewMode {
		if st.installing {
			return
		}
		st.installing = true
		st.error = ""
		st.notice = ""
		a.bump(a.signals().artideckRev)
		go func() {
			time.Sleep(1100 * time.Millisecond)
			mygo.RunOnMain(func() {
				st.installing = false
				st.status = protocol.ArtideckStatus{
					Installed:        true,
					CLIVersion:       "1.120.4",
					NodeVersion:      "v22.14.0",
					NodeOK:           true,
					HubRunning:       true,
					HubPort:          27319,
					HookHarnesses:    []string{"Codex", "Claude Code", "Antigravity"},
					CallbacksChecked: true,
				}
				st.notice = "Artideck 安装完成"
				a.bump(a.signals().artideckRev)
			})
		}()
		return
	}
	if st.installing || st.busy || a.controller == nil || !a.model.Connected {
		return
	}
	epoch := a.model.ConnectionEpoch
	connKey := st.connKey
	st.installing = true
	st.error = ""
	st.notice = ""
	mode := "artifacts"
	if st.mode == "完整工作流" {
		mode = "full"
	}
	if !a.controller.Do(app.Job{
		ConnectionID: a.model.ActiveConnection,
		Method:       "artideck.install",
		Input: protocol.ArtideckInstallInput{
			Mode:   mode,
			Update: update,
		},
		Apply: func(_ *app.Model, body json.RawMessage, err error) {
			if a.model.ConnectionEpoch != epoch || a.artideckConnKey() != connKey {
				return
			}
			st.installing = false
			var res protocol.ArtideckInstallResult
			if len(body) > 0 && json.Unmarshal(body, &res) == nil {
				st.loaded = true
				st.status = res.Status
			}
			if err != nil || res.Error != "" {
				if err != nil {
					a.refreshMobileArtideckStatus(w)
					st.error = err.Error()
				} else {
					st.error = res.Error
				}
			} else if update {
				st.notice = "Artideck 已更新"
				if res.Warning != "" {
					st.notice += "（" + res.Warning + "）"
				}
			} else {
				st.notice = "Artideck 安装完成"
				if res.Warning != "" {
					st.notice += "（" + res.Warning + "）"
				}
			}
			a.bump(a.signals().artideckRev)
		},
	}) {
		st.installing = false
		st.error = "设备操作繁忙，请重试"
		a.bump(a.signals().artideckRev)
	}
}

func (a *mobileApp) setMobileArtideckAutoPublish(w *mygo.Window, on bool) {
	st := a.artideckState()
	if st.previewMode {
		st.status.AutoPublish = on
		a.bump(a.signals().artideckRev)
		return
	}
	if st.busy || a.controller == nil || !a.model.Connected {
		return
	}
	epoch := a.model.ConnectionEpoch
	connKey := st.connKey
	st.busy = true
	st.error = ""
	a.bump(a.signals().artideckRev)
	if !a.controller.Do(app.Job{
		ConnectionID: a.model.ActiveConnection,
		Method:       "artideck.config",
		Input:        protocol.ArtideckConfigInput{AutoPublish: &on},
		Apply: func(_ *app.Model, body json.RawMessage, err error) {
			if a.model.ConnectionEpoch != epoch || a.artideckConnKey() != connKey {
				return
			}
			st.busy = false
			if err != nil {
				st.error = err.Error()
			} else {
				var res protocol.ArtideckStatus
				if json.Unmarshal(body, &res) == nil {
					st.loaded = true
					st.status = res
				}
			}
			a.bump(a.signals().artideckRev)
		},
	}) {
		st.busy = false
		a.bump(a.signals().artideckRev)
	}
}

func (a *mobileApp) openDeviceArtideck(parent *mygo.Window) {
	var w *mygo.Window
	sig := a.signals()
	autoPubSig := ui.NewSignal(a.artideckState().status.AutoPublish)
	w = a.page("Artideck", func() {
		ui.Watch(func() [2]uint64 {
			return [2]uint64{sig.artideckRev.Get(), sig.devicesRev.Get()}
		}, func(_, _ [2]uint64) {
			st := a.artideckState()
			if !st.loaded && !st.loading && st.error == "" {
				a.refreshMobileArtideckStatus(w)
			}
			if autoPubSig.Peek() != st.status.AutoPublish {
				autoPubSig.Set(st.status.AutoPublish)
			}
		})
		mobilePageWithFooter(func() {
			ui.Dynamic(func() {
				sig.artideckRev.Get()
				sig.devicesRev.Get()
				st := a.artideckState()
				mobilePageContext(a.deviceName())
				if st.error != "" {
					mobileMessage(st.error)
				}
				if st.notice != "" {
					mobileMessage(st.notice)
				}
				if st.loading && !st.loaded {
					mobileMessage("正在检测 Artideck 状态…")
					return
				}
				if !st.loaded {
					return
				}
				if !st.status.Installed {
					mobileGroupHeading("尚未安装 Artideck")
					mobileMessage("建议安装以开启端内画板、设计文档与验收能力，所有产物保留在目标设备本地。")
					mobileSegments([]mobileSegment{{title: "仅 Artifacts"}, {title: "完整工作流"}}, func() string {
						sig.artideckRev.Get()
						return a.artideckState().mode
					}, func(next string) {
						a.artideckState().mode = next
						a.bump(sig.artideckRev)
					})
					envText := app.ArtideckInstallEnvironment(st.status, st.loaded)
					mobileMetadataField("运行环境", envText, "")
					return
				}

				ver := st.status.CLIVersion
				if ver == "" {
					ver = "已安装"
				} else if !strings.HasPrefix(ver, "v") {
					ver = "v" + ver
				}
				hubText := "未启动"
				if st.status.HubRunning {
					hubText = "运行中"
				}
				mobileMetadataField("版本", ver, "")
				mobileMetadataField("本地服务", hubText, "")
				mobileToggle("自动发布到 Cloud", autoPubSig, func() {
					a.setMobileArtideckAutoPublish(w, autoPubSig.Peek())
				})
			})
		}, func() {
			ui.Dynamic(func() {
				sig.artideckRev.Get()
				sig.devicesRev.Get()
				st := a.artideckState()
				if st.loading && !st.loaded {
					return
				}
				if !st.loaded {
					recheckLabel := "重新检测"
					if st.loading {
						recheckLabel = "检测中…"
					}
					primaryAction(recheckLabel, func() {
						a.refreshMobileArtideckStatus(w)
					}).Disabled(st.loading || (!a.model.Connected && !st.previewMode))
					return
				}
				if !st.status.Installed {
					btnLabel := "一键安装 Artideck"
					if st.installing {
						btnLabel = "正在安装…"
					}
					primaryAction(btnLabel, func() {
						a.installMobileArtideck(w, false)
					}).Disabled((!a.model.Connected && !st.previewMode) || st.installing || (st.loaded && !st.status.NodeOK))
					return
				}
				updateLabel := "检查更新"
				if st.installing {
					updateLabel = "更新中…"
				}
				recheckLabel := "重新检测"
				if st.loading {
					recheckLabel = "检测中…"
				}
				ui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
					secondaryAction(recheckLabel, func() {
						a.refreshMobileArtideckStatus(w)
					}).Style(s.Grow(1)).Disabled(st.loading || st.installing)
					primaryAction(updateLabel, func() {
						a.installMobileArtideck(w, true)
					}).Style(s.Grow(1)).Disabled(st.installing || (!a.model.Connected && !st.previewMode))
				})
			})
		})
	})
	a.pushNativePage(parent, w, nativePageOptions{})
}

func mobileArtideckKindLabel(kind string) string {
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
	default:
		return kind
	}
}

// splitMobileArtideckBlocks splits a reply into ordered Markdown segments and
// standalone Artideck link blocks (in-place card replacement, O(N) non-blocking).
func (a *mobileApp) splitMobileArtideckBlocks(text string, final bool) ([]app.ArtideckReplyBlock, []app.ArtideckLinkMatch, bool) {
	if text == "" || a.model.WorkerMinor < protocol.ArtideckMinor {
		return nil, nil, false
	}
	st := a.artideckState()
	if st.loaded && !st.status.Installed {
		return nil, nil, false
	}
	blocks, trailing := app.SplitArtideckReply(text, final, st.status)
	hasInPlace := false
	for _, blk := range blocks {
		if blk.Link != nil {
			hasInPlace = true
			break
		}
	}
	return blocks, trailing, hasInPlace
}

// Give preview cards more separation than surrounding transcript text.
const mobileArtideckReplyCardGap = transcriptItemGap + 4

// mobileArtideckCard renders one Artideck preview or compact card with fixed
// frame-1 geometry so async metadata and image arrival never shift row height.
func (a *mobileApp) mobileArtideckCard(parent *mygo.Window, session domain.Session, slotKey string, lk app.ArtideckLinkMatch) {
	c := ui.Current()
	if parent == nil {
		return
	}
	sig := a.signals()
	showsHero := app.ArtideckCardShowsHero(lk.Kind, lk.Cloud)

	spoiler := &conversationui.ArtideckSpoilerState{}
	footerState := &conversationui.ArtideckFooterFadeState{}
	frameTick := ui.NewSignal(uint64(0))
	var animLoop *ui.FrameLoop
	var needsFrame atomic.Bool
	ensureLoop := func() {
		if !needsFrame.Load() || animLoop != nil {
			return
		}
		animLoop = ui.OnFrame(func(ui.Frame) bool {
			frameTick.Set(frameTick.Peek() + 1)
			if !needsFrame.Load() {
				animLoop = nil
				return false
			}
			return true
		})
	}

	placeholderIcon := mobileArtideckBoardSymbol
	if lk.Kind == "whiteboard" {
		placeholderIcon = mobileArtideckWhiteboardSymbol
	}

	var currentTitle string
	openCard := func() {
		st := a.artideckState()
		t := currentTitle
		if t == "" {
			t = mobileArtideckKindLabel(lk.Kind)
		}
		if st.previewMode && st.previewURL != "" {
			a.openMobileArtideckWebPage(parent, t, st.previewURL, session, lk.Path, lk.Page)
			return
		}
		if lk.Cloud {
			a.openMobileArtideckWebPage(parent, t, lk.DisplayURL, domain.Session{}, "", "")
			return
		}
		a.openMobileArtideckWebPage(parent, t, "", session, lk.Path, lk.Page)
	}

	btn := ui.ButtonBase().Key("m-art-card:"+slotKey).Style(
		s.Width(s.Fill),
		s.MaxWidth(440),
		s.Radius(12),
		s.Background(mobilePalette.panel),
		s.BorderWidth(1),
		s.BorderColor(mobilePalette.line),
		s.Overflow(s.Clip),
	).Label("打开 " + mobileArtideckKindLabel(lk.Kind))
	applyButtonPress(btn)

	btn.Children(func() {
		ui.Dynamic(func() {
			sig.artideckRev.Get()
			sig.appearanceSig.Get()
			frameTick.Get()

			dark := c.Theme().Dark
			resolved := a.resolveMobileArtideckCardData(session, lk, dark)
			meta, thumb, loadingMeta, loadingPreview := resolved.meta, resolved.thumb, resolved.loadingMeta, resolved.loadingPreview

			title := mobileArtideckKindLabel(lk.Kind)
			if lk.Cloud {
				title = "Artideck Cloud"
			}
			if lk.Label != "" {
				title = lk.Label
			}
			subtitle := lk.DisplayURL
			if showsHero {
				subtitle = mobileArtideckKindLabel(lk.Kind)
				if lk.Page != "" {
					subtitle += " · " + lk.Page
				}
			}
			checkLabel := ""
			var badgeParts []string
			if meta != nil {
				if meta.Title != "" {
					title = meta.Title
				}
				if showsHero {
					subtitle = mobileArtideckKindLabel(lk.Kind)
					if len(meta.Pages) > 0 && meta.BoardCount > 0 {
						subtitle = fmt.Sprintf("%s · %d 页 · %d 项", mobileArtideckKindLabel(lk.Kind), len(meta.Pages), meta.BoardCount)
					} else if meta.BoardCount > 0 {
						subtitle = fmt.Sprintf("%s · %d 项", mobileArtideckKindLabel(lk.Kind), meta.BoardCount)
					} else if lk.Page != "" {
						subtitle += " · " + lk.Page
					}
				} else {
					subtitle = meta.Artifact
				}
				if meta.CheckState == "clean" {
					checkLabel = "CLEAN"
				} else if meta.CheckState == "issues" {
					checkLabel = "有告警"
				}
				if meta.PendingChoices > 0 {
					badgeParts = append(badgeParts, fmt.Sprintf("%d 待选", meta.PendingChoices))
				}
				if meta.PendingVerify > 0 {
					badgeParts = append(badgeParts, fmt.Sprintf("%d 待验", meta.PendingVerify))
				}
				if meta.UnreadComments > 0 {
					badgeParts = append(badgeParts, fmt.Sprintf("%d 评论", meta.UnreadComments))
				}
			}
			badge := strings.Join(badgeParts, " · ")
			currentTitle = title

			allowAnimate := !mobileAppBackgrounded.Load()
			reduceMotion := ui.Untrack(c.Preferences).ReduceMotion
			var spoilerFrame conversationui.ArtideckSpoilerFrame
			wantFrame := false
			if showsHero {
				spoilerFrame = spoiler.Sample(c.Now(), slotKey, thumb != nil, loadingPreview, dark, reduceMotion, allowAnimate)
				if spoilerFrame.NeedsBuildFrame {
					wantFrame = true
				}
			}
			footerFrame := footerState.Sample(c.Now(), meta != nil || lk.Cloud, loadingMeta, conversationui.ArtideckFooterContent{
				Title:      title,
				Subtitle:   subtitle,
				CheckLabel: checkLabel,
				Badge:      badge,
			}, reduceMotion, allowAnimate)
			if footerFrame.NeedsBuildFrame {
				wantFrame = true
			}
			needsFrame.Store(wantFrame)
			if wantFrame {
				ensureLoop()
			}
			fc := footerFrame.Content

			ui.Column().Style(s.Width(s.Fill)).Children(func() {
				if showsHero {
					ui.Box().Key("m-hero").Style(s.Width(s.Fill), s.Height(156), s.Background(mobilePalette.inset), s.BorderColor(mobilePalette.line), s.Overflow(s.Clip), s.BorderWidth(0, 0, 1, 0)).Children(func() {
						if spoilerFrame.IconOpacity > 0.005 {
							ui.Column().Key("m-hero-placeholder").Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
								ui.Icon(placeholderIcon).Style(s.Width(24), s.Height(24), s.TextColor(mobilePalette.secondary), s.Opacity(0.42*spoilerFrame.IconOpacity)).Role(ui.RoleNone)
							})
						}
						if thumb != nil && spoilerFrame.ShowBaseImage {
							thumbSrc := thumb
							ui.Image(func() ui.ImageSource { return thumbSrc }).Fit(ui.Cover).Key("m-hero-img").Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0))
						}
						if spoilerFrame.ShowCover {
							cover := ui.Box().Key("m-hero-spoiler-cover").Style(
								s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
								s.Opacity(spoilerFrame.CoverOpacity),
							).PassThrough(true).Role(ui.RoleNone)
							if spoilerFrame.HasHoleMask {
								cover.Mask(ui.Mask{Image: spoilerFrame.HoleMask})
							}
							cover.Children(func() {
								if spoilerFrame.BlurredOpacity < 0.995 {
									ui.Box().Key("m-hero-spoiler-bg").Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0)).PassThrough(true).Role(ui.RoleNone).
										Draw(func(painter *ui.Painter, r ui.Rect) {
											spoilerFrame.PaintBackdrop(painter, r)
										})
								}
								if thumb != nil && spoilerFrame.BlurredOpacity > 0.005 {
									thumbSrc := thumb
									ui.Image(func() ui.ImageSource { return thumbSrc }).
										Fit(ui.Cover).Key("m-hero-spoiler-blur").Style(
										s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
										s.Opacity(spoilerFrame.BlurredOpacity),
										s.Scale(spoilerFrame.BlurredScale),
									).Blur(spoilerFrame.BlurredBlur)
								}
								ui.Box().Key("m-hero-spoiler-dust").Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0)).PassThrough(true).Role(ui.RoleNone).
									Draw(func(painter *ui.Painter, r ui.Rect) {
										spoilerFrame.PaintDust(painter, r)
									})
							})
						}
					})
					ui.Column().Key("m-hero-foot").Style(s.Width(s.Fill), s.Padding(12, 14), s.Gap(4)).Children(func() {
						ui.Row().Style(s.Width(s.Fill), s.Align(s.Baseline), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
							ui.Text(fc.Title).Style(s.FontSize(14), s.FontWeight(500), s.FixedLineHeight(20), s.TextColor(mobilePalette.ink), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Grow(1), s.Opacity(footerFrame.Opacity))
							ui.Text("›").Style(s.FontSize(15), s.TextColor(mobilePalette.secondary), s.NoShrink(true))
						})
						ui.Row().Style(s.Width(s.Fill), s.Align(s.Baseline), s.Gap(8), s.Opacity(footerFrame.Opacity)).Children(func() {
							ui.Text(fc.Subtitle).Style(s.FontSize(12), s.FixedLineHeight(17), s.TextColor(mobilePalette.secondary), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1))
							if fc.CheckLabel != "" {
								checkColor := mobilePalette.active
								if fc.CheckLabel != "CLEAN" {
									checkColor = mobilePalette.warning
								}
								ui.Text(fc.CheckLabel).Style(s.FontSize(12), s.FixedLineHeight(17), s.TextColor(checkColor), s.SingleLine(true), s.NoShrink(true))
							}
							if fc.Badge != "" {
								ui.Text(fc.Badge).Style(s.FontSize(12), s.FixedLineHeight(17), s.TextColor(mobilePalette.warning), s.SingleLine(true), s.NoShrink(true))
							}
						})
					})
					return
				}

				ui.Column().Key("m-doc-card").Style(s.Width(s.Fill), s.Padding(12, 14), s.Gap(4)).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Baseline), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
						ui.Text(fc.Title).Style(s.FontSize(14), s.FontWeight(500), s.FixedLineHeight(20), s.TextColor(mobilePalette.ink), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Grow(1), s.Opacity(footerFrame.Opacity))
						ui.Text(mobileArtideckKindLabel(lk.Kind)+" ›").Style(s.FontSize(12), s.TextColor(mobilePalette.secondary), s.NoShrink(true))
					})
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Baseline), s.Gap(8), s.Opacity(footerFrame.Opacity)).Children(func() {
						ui.Text(fc.Subtitle).Style(s.FontSize(12), s.FixedLineHeight(17), s.TextColor(mobilePalette.secondary), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0), s.Shrink(1))
						if fc.CheckLabel != "" {
							checkColor := mobilePalette.active
							if fc.CheckLabel != "CLEAN" {
								checkColor = mobilePalette.warning
							}
							ui.Text(fc.CheckLabel).Style(s.FontSize(12), s.FixedLineHeight(17), s.TextColor(checkColor), s.NoShrink(true))
						}
						if fc.Badge != "" {
							ui.Text(fc.Badge).Style(s.FontSize(12), s.FixedLineHeight(17), s.TextColor(mobilePalette.warning), s.NoShrink(true))
						}
					})
				})
			})
		})
	})
	btn.OnClick(func() {
		openCard()
	})
}

func (a *mobileApp) mobileArtideckTrailingCards(parent *mygo.Window, session domain.Session, itemID string, links []app.ArtideckLinkMatch) {
	if parent == nil || len(links) == 0 {
		return
	}
	ui.Column().Key("mobile-artideck-trailing:"+itemID).Style(s.Width(s.Fill), s.Gap(mobileArtideckReplyCardGap), s.Margin(mobileArtideckReplyCardGap, 0, 0)).Children(func() {
		for _, lk := range links {
			a.mobileArtideckCard(parent, session, itemID+":trail:"+app.ArtideckLinkKey(lk), lk)
		}
	})
}

// tryOpenMobileArtideckLink intercepts recognized Artideck URLs in mobile
// conversations and opens them inside a native WKWebView routed through the
// owning Mac's encrypted loopback tunnel (no Artideck Cloud required).
func (a *mobileApp) tryOpenMobileArtideckLink(parent *mygo.Window, source domain.Session, dest string) bool {
	if a.model.WorkerMinor < protocol.ArtideckMinor {
		return false
	}
	st := a.artideckState()
	match, ok := app.MatchArtideckLink(dest, st.status)
	if !ok {
		return false
	}
	if st.previewMode && st.previewURL != "" {
		a.openMobileArtideckWebPage(parent, "Shioji × Artideck 深度整合方案", st.previewURL, source, match.Path, match.Page)
		return true
	}
	if match.Cloud {
		a.openMobileArtideckWebPage(parent, "Artideck", match.DisplayURL, domain.Session{}, "", "")
		return true
	}
	a.openMobileArtideckWebPage(parent, match.Kind+"/"+match.ArtifactID, "", source, match.Path, match.Page)
	return true
}

func mobileArtideckOrigin(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host)
}

func (a *mobileApp) openMobileArtideckWebPage(parent *mygo.Window, title, directURL string, session domain.Session, path, page string) {
	proxyURL := directURL
	loading := directURL == ""
	errText := ""
	var wv *mygo.WebView
	var loadedURL string

	var w *mygo.Window
	snapTaken := false
	var closed atomic.Bool
	snapCtx, snapCancel := context.WithCancel(context.Background())
	connKey := a.artideckConnKey()
	st := a.artideckState()

	revSig := ui.NewSignal(uint64(0))
	bumpWeb := func() { revSig.Set(revSig.Peek() + 1) }

	w = a.page(title, func() {
		c := ui.Current()
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Grow(1)).Children(func() {
			ui.Dynamic(func() {
				revSig.Get()
				dark := c.Theme().Dark
				if errText != "" {
					mobileMessage(errText)
					return
				}
				if loading {
					mobileMessage("正在通过安全隧道连接目标 Mac 的 Artideck…")
					return
				}
				if proxyURL == "" {
					mobileMessage("无法解析 Artideck 地址")
					return
				}
				if w != nil && wv == nil {
					wvSession := mygo.NewEphemeralSession()
					created, err := w.NewWebView(mygo.WebViewOptions{
						URL: proxyURL,
						Page: mygo.PageOptions{
							Untrusted: true,
							Session:   wvSession,
						},
					})
					if err != nil {
						errText = "无法创建内嵌视图：" + err.Error()
						mobileMessage(errText)
						return
					}
					allowedOrigin := mobileArtideckOrigin(proxyURL)
					created.Page().OnWillNavigate(func(e *mygo.NavigateEvent) {
						if allowedOrigin != "" && mobileArtideckOrigin(e.URL) != allowedOrigin {
							e.PreventDefault()
						}
					})
					wv = created
					loadedURL = proxyURL
					if !snapTaken && path != "" {
						snapTaken = true
						capturedWV := created
						mode := "light"
						if dark {
							mode = "dark"
						}
						snapKey := connKey + "|" + session.WorkspaceID + "|" + session.ID + "|" + path + "|" + page + "|" + mode
						go func() {
							timer := time.NewTimer(1800 * time.Millisecond)
							defer timer.Stop()
							select {
							case <-snapCtx.Done():
								return
							case <-timer.C:
							}
							if closed.Load() || snapCtx.Err() != nil {
								return
							}
							pngBytes, err := capturedWV.CapturePage()
							if err != nil || len(pngBytes) == 0 || closed.Load() || snapCtx.Err() != nil {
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
							tw, th := b.Dx(), b.Dy()
							if tw > 560 {
								th = max(1, th*560/tw)
								tw = 560
							}
							dst := image.NewNRGBA(image.Rect(0, 0, tw, th))
							xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, b, draw.Src, nil)
							bmp := ui.NewBitmap(dst)
							if closed.Load() || snapCtx.Err() != nil {
								return
							}
							st.snapMu.Lock()
							if st.snapshots == nil {
								st.snapshots = map[string]ui.ImageSource{}
							}
							if len(st.snapshots) >= maxMobileArtideckSnapshots {
								clear(st.snapshots)
							}
							st.snapshots[snapKey] = bmp
							st.snapMu.Unlock()
							mygo.RunOnMain(func() {
								a.bump(a.signals().artideckRev)
								a.refresh()
							})
						}()
					}
				} else if wv != nil && loadedURL != proxyURL {
					wv.Page().LoadURL(proxyURL)
					loadedURL = proxyURL
				}
				if wv != nil {
					ui.WebView(wv).Key("mobile-artideck-wv").Style(s.Width(s.Fill), s.Height(s.Fill), s.Grow(1), s.MinHeight(0))
				}
			})
		})
	})
	w.OnClosed(func() {
		closed.Store(true)
		snapCancel()
		if wv != nil {
			wv.Destroy()
			wv = nil
		}
	})
	a.pushNativePage(parent, w, nativePageOptions{})

	if directURL == "" && a.controller != nil {
		epoch := a.model.ConnectionEpoch
		ownerController := a.controller
		a.controller.Do(app.Job{
			ConnectionID: a.model.ActiveConnection,
			Method:       "$artideck.open",
			Input: app.ArtideckOpenInput{
				ConnectionID: a.model.ActiveConnection,
				DeviceID:     a.artideckDeviceID(),
				WorkspaceID:  session.WorkspaceID,
				SessionID:    session.ID,
				Path:         path,
				Page:         page,
			},
			Apply: func(_ *app.Model, body json.RawMessage, err error) {
				if closed.Load() || a.controller != ownerController || a.model.ConnectionEpoch != epoch {
					return
				}
				loading = false
				if err != nil {
					errText = err.Error()
				} else {
					var res app.ArtideckOpenResult
					if json.Unmarshal(body, &res) == nil {
						proxyURL = res.ProxyURL
					}
				}
				bumpWeb()
			},
		})
	}
}

func (a *mobileApp) openArtideckPreviewBoard(board string) bool {
	if !strings.HasPrefix(board, "artideck-") {
		return false
	}
	a.previewDeviceName = "Mac Studio"
	m := a.model
	m.Connected = true
	m.WorkerMinor = protocol.ArtideckMinor
	m.Snapshot.DeviceID = "mac-studio"
	ws := domain.Workspace{
		ID:       "ws-artideck",
		DeviceID: "mac-studio",
		Name:     "shioji",
		Folders:  []string{"/Users/developer/shioji"},
		Revision: 1,
	}
	m.Snapshot.Workspaces = []domain.Workspace{ws}
	m.WorkspaceID = ws.ID
	m.Readiness = domain.Readiness{
		State:       domain.RuntimeReady,
		HarnessID:   "claude",
		Models:      []domain.Model{{ID: "claude-sonnet-5-5", Name: "Claude Sonnet 5.5", Default: true}},
		Permissions: []string{"read-only", "default", "auto-approve", "yolo"},
	}

	st := a.artideckState()
	st.previewMode = true
	st.loaded = true
	st.listLoaded = true
	st.listWorkspace = ws.ID
	st.previewURL = strings.TrimSpace(os.Getenv("SHIOJI_ARTIDECK_PREVIEW_URL"))
	if st.previewURL == "" {
		st.previewURL = "data:text/html;charset=utf-8;base64," + base64.StdEncoding.EncodeToString([]byte(mobileArtideckDemoHTML))
	}

	st.items = []protocol.ArtideckArtifact{
		{
			Artifact:       "artboard/shioji-artideck-integration",
			Type:           "artboard",
			Slug:           "shioji-artideck-integration",
			ArtifactID:     "3VZr10mi5ZVmvEYYT4ABC",
			Title:          "Shioji × Artideck 深度整合方案",
			Summary:        "覆盖 8 类产物嵌入矩阵、跨设备环回隧道、端内 WKWebView 与分期路线图。",
			Path:           "/artboard/3VZr10mi5ZVmvEYYT4ABC",
			BoardCount:     38,
			CheckState:     "clean",
			PendingChoices: 2,
			UnreadComments: 3,
			Pages: []protocol.ArtideckPageRef{
				{ID: "overview", Name: "总览与架构"},
				{ID: "desktop", Name: "macOS 嵌入方案"},
				{ID: "mobile", Name: "iOS / iPadOS"},
				{ID: "roadmap", Name: "分期计划与边界"},
				{ID: "verify", Name: "Verify"},
			},
		},
		{
			Artifact:       "document/tunnel-callback-spec",
			Type:           "document",
			Slug:           "tunnel-callback-spec",
			ArtifactID:     "DOC99",
			Title:          "远端环回隧道与回调规格",
			Summary:        "控制端在 127.0.0.1 分配随机环回端口并经 SSH / Tailnet 透明转发，自动注入鉴权密钥。",
			Path:           "/document/DOC99",
			CheckState:     "clean",
			UnreadComments: 2,
		},
	}

	switch board {
	case "artideck-device-uninstalled":
		st.status = protocol.ArtideckStatus{Installed: false, NodeVersion: "v22.14.0", NodeOK: true}
		a.openDeviceArtideck(a.home)
	case "artideck-device-installed":
		st.status = protocol.ArtideckStatus{
			Installed:        true,
			CLIVersion:       "1.120.4",
			NodeVersion:      "v22.14.0",
			NodeOK:           true,
			HubRunning:       true,
			HubPort:          27319,
			HookHarnesses:    []string{"Codex", "Claude Code", "Antigravity"},
			CallbacksChecked: true,
		}
		a.openDeviceArtideck(a.home)
	default: // "artideck-chat"
		st.status = protocol.ArtideckStatus{
			Installed:        true,
			CLIVersion:       "1.120.4",
			NodeVersion:      "v22.14.0",
			NodeOK:           true,
			HubRunning:       true,
			HubPort:          27319,
			HubURLHost:       "10.75.224.28",
			HookHarnesses:    []string{"Codex", "Claude Code", "Antigravity"},
			CallbacksChecked: true,
		}
		now := time.Now().UTC()
		started := now.Add(-18 * time.Second)
		sess := domain.Session{
			ID:          "ses-artideck-ios",
			WorkspaceID: ws.ID,
			Title:       "深度整合 Artideck 方案",
			HarnessID:   "claude",
			Status:      domain.ExecutionCompleted,
			GitBranch:   "main",
			Context:     domain.LaunchContext{DeviceID: "mac-studio", CWD: ws.Folders[0], Branch: "main"},
			Config:      domain.RunConfig{Model: "claude-sonnet-5-5", Permission: "default"},
		}
		m.Snapshot.Sessions = []domain.Session{sess}
		m.SessionID = sess.ID
		m.Details[sess.ID] = domain.SessionDetail{
			Session:       sess,
			HistoryLoaded: true,
			Turns:         []domain.Turn{{ID: "t-1", Order: 1, Status: "completed", StartedAt: &started, CompletedAt: &now}},
			Items: []domain.Item{
				{ID: "u-1", TurnID: "t-1", Order: 1, Kind: "user", Final: true, Text: "把画板和隧道规格文档发我，我在手机上点选确认。"},
				{ID: "a-1", TurnID: "t-1", Order: 2, Kind: "assistant", Final: true, Text: "画板与文档均已就绪，点击卡片即可经 Tailnet 隧道免上云直连审阅：\n\nhttp://10.75.224.28:27319/artboard/3VZr10mi5ZVmvEYYT4ABC?key=secret\nhttp://10.75.224.28:27319/document/DOC99?key=secret"},
			},
		}
		a.openSession(sess.ID)
	}
	return true
}

const mobileArtideckDemoHTML = `<!doctype html><html><head><meta name="viewport" content="width=device-width,initial-scale=1"><style>body{margin:0;padding:20px;font-family:-apple-system,sans-serif;background:#fff;color:#1c1c1c}.card{border:1px solid #e3e3e3;border-radius:12px;padding:16px;margin-bottom:12px;background:#f7f7f8}.tag{display:inline-block;padding:2px 8px;border-radius:999px;font-size:12px;background:#eef7f1;color:#166534;margin-bottom:8px}h2{margin:0 0 8px;font-size:17px}p{margin:0;font-size:14px;line-height:1.5;opacity:.8}@media(prefers-color-scheme:dark){body{background:#111113;color:#e9e9e9}.card{background:#1c1c1f;border-color:#2e2e32}}</style></head><body><div class="tag">127.0.0.1 安全隧道 · 免上云</div><div class="card"><h2>方案 A · 画廊封面卡（已选定）</h2><p>顶部全宽 16:7 封面图 + 极简 2 行底栏，评论与提交直接经目标 Mac Worker 唤醒会话。</p></div><div class="card"><h2>方案 B · 极简横条名片</h2><p>单行低占位预览，适合超长对话流。</p></div></body></html>`
