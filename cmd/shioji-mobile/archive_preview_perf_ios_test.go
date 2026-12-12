package main

import (
	"fmt"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"

	"shioji/internal/domain"
	"shioji/internal/mobileclient"
)

func TestArchivePreviewCacheAndRoundBudget(t *testing.T) {
	if got := previewHistoryRounds(20, 0); got != archivePreviewInitialMaxRounds {
		t.Fatalf("initial preview rounds = %d, want %d", got, archivePreviewInitialMaxRounds)
	}
	if got := previewHistoryRounds(2, 0); got != 2 {
		t.Fatalf("initial preview rounds should honor smaller user preference, got %d", got)
	}
	if got := previewHistoryRounds(20, 100); got != archivePreviewFillMaxRounds {
		t.Fatalf("fill-earlier preview rounds = %d, want %d", got, archivePreviewFillMaxRounds)
	}

	cache := newArchivePreviewCache(2)
	k1 := archivePreviewCacheKey{deviceID: "d1", sessionID: "s1", threadID: "t1", generation: "g1"}
	k2 := archivePreviewCacheKey{deviceID: "d1", sessionID: "s2", threadID: "t2", generation: "g1"}
	k3 := archivePreviewCacheKey{deviceID: "d1", sessionID: "s3", threadID: "t3", generation: "g1"}
	s1 := makeArchivePreviewStamp(domain.Session{ID: "s1", Revision: 3, Status: domain.ExecutionCompleted})
	s2 := makeArchivePreviewStamp(domain.Session{ID: "s2", Revision: 5, Status: domain.ExecutionCompleted})
	s3 := makeArchivePreviewStamp(domain.Session{ID: "s3", Revision: 7, Status: domain.ExecutionCompleted})

	cache.store(k1, s1, domain.SessionDetail{Session: domain.Session{ID: "s1"}, History: &domain.HistoryWindow{First: 1, Last: 2}})
	cache.store(k2, s2, domain.SessionDetail{Session: domain.Session{ID: "s2"}, History: &domain.HistoryWindow{First: 1, Last: 2}})

	// Touch k1 so k2 becomes LRU and gets evicted when k3 is stored.
	if detail, stamp, ok := cache.lookup(k1); !ok || detail.Session.ID != "s1" || stamp != s1 {
		t.Fatalf("expected k1 cache hit, got ok=%v detail=%+v stamp=%+v", ok, detail.Session.ID, stamp)
	}
	cache.store(k3, s3, domain.SessionDetail{Session: domain.Session{ID: "s3"}, History: &domain.HistoryWindow{First: 1, Last: 2}})
	if _, _, ok := cache.lookup(k2); ok {
		t.Fatal("expected LRU entry k2 to be evicted")
	}
	if _, _, ok := cache.lookup(k1); !ok {
		t.Fatal("expected recently accessed k1 to remain cached")
	}
	if _, _, ok := cache.lookup(k3); !ok {
		t.Fatal("expected newest entry k3 to be cached")
	}
}

func TestMobileToolTimelineCachesDisplayRowsAcrossScrollFrames(t *testing.T) {
	a, tester, detail := cachedMobileTranscript(t)
	// Add a tool group to ensure buildDisplayRows exercises group/tool expansion & caching.
	detail.Items = append(detail.Items,
		domain.Item{ID: "tool-1", Order: 41, TurnID: "t1", Kind: "tool", Name: "Read", Presentation: "file-read", Text: "a.go", ActivityOrder: 1, Final: true},
		domain.Item{ID: "tool-2", Order: 42, TurnID: "t1", Kind: "tool", Name: "Read", Presentation: "file-read", Text: "b.go", ActivityOrder: 2, Final: true},
	)
	detail.History.Last = 42
	a.model.Details[detail.Session.ID] = detail
	a.Sync()

	tester.Frame()
	tl := a.toolTimeline(detail.Session)
	if !tl.displayValid || !tl.observeValid {
		t.Fatalf("expected timeline caches to warm on settled frame, displayValid=%v observeValid=%v", tl.displayValid, tl.observeValid)
	}
	if len(tl.cachedDisplay) == 0 {
		t.Fatal("expected cached display rows to be populated")
	}
	firstSlicePtr := &tl.cachedDisplay[0]
	if _, ok := tl.projection.detailItemIDs["cached-1"]; !ok {
		t.Fatal("expected projection detailItemIDs index to contain detail items")
	}

	// Scrolling must reuse the exact cached display slice without rebuilding it.
	state := a.history[detail.Session.ID]
	state.ScrollTo(4, s.Start)
	tester.Frame()
	if !tl.displayValid || &tl.cachedDisplay[0] != firstSlicePtr {
		t.Fatal("expected scroll frame to reuse cached displayRows slice without reallocating")
	}

	// Toggling a tool group must invalidate the cached display rows.
	var groupKey string
	for _, g := range tl.projection.groups {
		groupKey = g.Key
		break
	}
	if groupKey == "" {
		t.Fatal(fmt.Sprintf("expected at least one tool group in projection, got %d rows", len(mobileclient.TranscriptRows(tl.projection.items, nil, true, detail.History))))
	}
	tl.Toggle(groupKey)
	if tl.displayValid {
		t.Fatal("expected Toggle to invalidate cached display rows")
	}
	a.bump(tl.tick)
	tester.Frame()
	// Disclosure animation settles after advancing past its duration, repopulating the cache.
	tester.Advance(time.Second)
	if !tl.displayValid {
		t.Fatal("expected display cache to repopulate after toggle settles")
	}
}
