package ui

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
)

func makeLargeToolGroupDetail(sessionID string, toolCount int, payloadBytes int) domain.SessionDetail {
	payload := strings.Repeat("a", payloadBytes)
	items := make([]domain.Item, 0, toolCount+8)
	var order int64 = 1
	prompts := make([]domain.HistoryPrompt, 0, 5)

	// Earlier rounds so the outline rail is active too.
	for round := range 4 {
		turnID := fmt.Sprintf("turn-%d", round)
		uid := fmt.Sprintf("u-%d", round)
		items = append(items, domain.Item{
			ID:     uid,
			TurnID: turnID,
			Kind:   "user",
			Text:   fmt.Sprintf("Round %d prompt", round),
			Final:  true,
			Order:  order,
		})
		prompts = append(prompts, domain.HistoryPrompt{ID: uid, TurnID: turnID, Order: order, Text: fmt.Sprintf("Round %d prompt", round)})
		order++
		items = append(items, domain.Item{
			ID:     fmt.Sprintf("a-%d", round),
			TurnID: turnID,
			Kind:   "assistant",
			Text:   fmt.Sprintf("Round %d answer", round),
			Final:  true,
			Order:  order,
		})
		order++
	}

	turnID := "turn-big"
	uid := "u-big"
	items = append(items, domain.Item{
		ID:     uid,
		TurnID: turnID,
		Kind:   "user",
		Text:   "Run ultra-long tool sequence",
		Final:  true,
		Order:  order,
	})
	prompts = append(prompts, domain.HistoryPrompt{ID: uid, TurnID: turnID, Order: order, Text: "Run ultra-long tool sequence"})
	order++

	for i := range toolCount {
		id := fmt.Sprintf("tool-%04d", i)
		switch i % 4 {
		case 0:
			items = append(items, domain.Item{
				ID:           id,
				TurnID:       turnID,
				Kind:         "tool",
				Presentation: "file-edit",
				Name:         "Edit",
				Text:         fmt.Sprintf(`{"file_path":"/repo/pkg%d/file_%04d.go","old_string":"%s","new_string":"%s"}`, i%7, i, payload, payload),
				Parts:        []domain.ContentPart{{Kind: "text", Text: "updated"}},
				Status:       "completed",
				Final:        true,
				Order:        order,
			})
		case 1:
			items = append(items, domain.Item{
				ID:           id,
				TurnID:       turnID,
				Kind:         "tool",
				Presentation: "file-read",
				Name:         "Read",
				Text:         fmt.Sprintf(`{"file_path":"/repo/pkg%d/read_%04d.go","offset":1,"limit":100,"note":"%s"}`, i%5, i, payload),
				Parts:        []domain.ContentPart{{Kind: "text", Text: "package pkg"}},
				Status:       "completed",
				Final:        true,
				Order:        order,
			})
		case 2:
			items = append(items, domain.Item{
				ID:           id,
				TurnID:       turnID,
				Kind:         "tool",
				Presentation: "command",
				Name:         "Bash",
				Text:         fmt.Sprintf(`{"command":"go test ./pkg%d/...","description":"运行测试 %04d","extra":"%s"}`, i%5, i, payload),
				Parts:        []domain.ContentPart{{Kind: "text", Text: "ok"}},
				Status:       "completed",
				Final:        true,
				Order:        order,
			})
		default:
			items = append(items, domain.Item{
				ID:           id,
				TurnID:       turnID,
				Kind:         "tool",
				Presentation: "file-edit",
				Name:         "Write",
				Text:         fmt.Sprintf(`{"file_path":"/repo/pkg%d/write_%04d.go","content":"%s"}`, i%5, i, payload),
				Parts:        []domain.ContentPart{{Kind: "text", Text: "written"}},
				Status:       "completed",
				Final:        true,
				Order:        order,
			})
		}
		order++
	}

	items = append(items, domain.Item{
		ID:     "a-big",
		TurnID: turnID,
		Kind:   "assistant",
		Text:   "All tool steps finished.",
		Final:  true,
		Order:  order,
	})

	turns := []domain.Turn{
		{ID: "turn-0", Status: domain.ExecutionCompleted, Order: 1},
		{ID: "turn-1", Status: domain.ExecutionCompleted, Order: 2},
		{ID: "turn-2", Status: domain.ExecutionCompleted, Order: 3},
		{ID: "turn-3", Status: domain.ExecutionCompleted, Order: 4},
		{ID: turnID, Status: domain.ExecutionCompleted, Order: 5},
	}

	return domain.SessionDetail{
		Session: domain.Session{ID: sessionID, WorkspaceID: "w", Title: "Ultra-long tools"},
		History: &domain.HistoryWindow{First: 1, Last: order},
		Items:   items,
		Turns:   turns,
	}
}

func TestToolTitleCacheInvalidationAndIncrementalReuse(t *testing.T) {
	m := app.NewModel()
	m.SessionID = "s1"
	v := New(m, nil, "")

	items := []domain.Item{
		{ID: "a", Kind: "tool", Presentation: "file-read", Name: "Read", Text: `{"file_path":"/repo/pkg1/output.go"}`},
		{ID: "b", Kind: "tool", Presentation: "file-read", Name: "Read", Text: `{"file_path":"/repo/pkg2/other.go"}`},
	}
	first := v.disambiguateToolTitles("g1", items)
	if first["a"].Full() != "读取 output.go" || first["b"].Full() != "读取 other.go" {
		t.Fatalf("unexpected initial titles: a=%q b=%q", first["a"].Full(), first["b"].Full())
	}

	// Unchanged slice returns the exact cached map and pointer.
	second := v.disambiguateToolTitles("g1", items)
	if second["a"] != first["a"] || second["b"] != first["b"] {
		t.Fatal("expected unchanged group to reuse cached *ToolTitleInfo pointers")
	}

	// Appending a colliding basename invalidates the group and disambiguates both.
	items = append(items, domain.Item{
		ID: "c", Kind: "tool", Presentation: "file-read", Name: "Read", Text: `{"file_path":"/repo/pkg2/output.go"}`,
	})
	third := v.disambiguateToolTitles("g1", items)
	if third["a"].Full() != "读取 pkg1/output.go" || third["c"].Full() != "读取 pkg2/output.go" {
		t.Fatalf("expected disambiguated titles after append, got a=%q c=%q", third["a"].Full(), third["c"].Full())
	}

	// Modifying an item's Text invalidates the cached title.
	items[1].Text = `{"file_path":"/repo/pkg2/renamed.go"}`
	fourth := v.disambiguateToolTitles("g1", items)
	if fourth["b"].Full() != "读取 renamed.go" {
		t.Fatalf("expected updated title after Text change, got %q", fourth["b"].Full())
	}

	// Switching sessions resets the cache.
	m.SessionID = "s2"
	fifth := v.disambiguateToolTitles("g1", items[:1])
	if fifth["a"].Full() != "读取 output.go" {
		t.Fatalf("unexpected title after session switch: %q", fifth["a"].Full())
	}
	if v.toolTitles.SessionID != "s2" {
		t.Fatalf("cache SessionID = %q, want s2", v.toolTitles.SessionID)
	}
}

func TestTranscriptProjectionCacheInvalidationAndScrollNoCollapsedChurn(t *testing.T) {
	m := app.NewModel()
	m.Connected = true
	m.WorkspaceID = "w"
	m.SessionID = "s"
	m.Snapshot.Workspaces = []domain.Workspace{{ID: "w", Name: "shioji"}}
	detail := makeLargeToolGroupDetail("s", 120, 512)
	m.Snapshot.Sessions = []domain.Session{detail.Session}
	m.Details["s"] = detail
	var prompts []domain.HistoryPrompt
	for _, it := range detail.Items {
		if it.Kind == "user" {
			prompts = append(prompts, domain.HistoryPrompt{ID: it.ID, TurnID: it.TurnID, Order: it.Order, Text: it.Text})
		}
	}
	m.HistoryOutlines["s"] = domain.HistoryOutline{SessionID: "s", Prompts: prompts, Sequence: 1}

	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1200, 800)
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)

	// Open the large tool group and settle its disclosure animation.
	groupKey := "tool-group:s/tool-0000"
	m.SetToolDisclosure(groupKey, app.ToolOpenedAfterProse)
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)

	cachedBeforeScroll := v.transcriptCache
	if cachedBeforeScroll == nil {
		t.Fatal("expected steady-state transcriptCache to be populated after settling")
	}
	stateBeforeScroll, err := m.EncodeState()
	if err != nil {
		t.Fatalf("EncodeState before scroll: %v", err)
	}
	activityKeysBefore := 0
	for k := range m.Collapsed {
		if strings.HasPrefix(k, "activity:") {
			activityKeysBefore++
		}
	}
	if activityKeysBefore != 0 {
		t.Fatalf("expected 0 default activity keys in Collapsed before scroll, got %d", activityKeysBefore)
	}

	// Scroll up through the expanded 120-tool group across multiple frames.
	for range 12 {
		ui.Scroll(n.Point{X: 600, Y: 400}, 0, -120)
		ui.Frame()
	}

	if v.transcriptCache != cachedBeforeScroll {
		t.Fatal("expected steady-state scrolling to hit transcriptCache without rebuilding projection")
	}
	for k := range m.Collapsed {
		if strings.HasPrefix(k, "activity:") {
			t.Fatalf("scrolling lazily wrote default activity key %q into Model.Collapsed", k)
		}
	}
	stateAfterScroll, err := m.EncodeState()
	if err != nil {
		t.Fatalf("EncodeState after scroll: %v", err)
	}
	if !bytes.Equal(stateBeforeScroll, stateAfterScroll) {
		t.Fatal("expected EncodeState bytes to stay identical across pure scrolling")
	}

	// Clicking a visible non-command tool item must still expand and collapse it.
	var visibleRead string
	for _, txt := range ui.Texts() {
		if !strings.HasPrefix(txt, "读取 read_") {
			continue
		}
		if r, ok := ui.Find(txt); ok && r.H > 0 && r.Y >= 120 && r.Y+r.H <= 620 {
			visibleRead = txt
			break
		}
	}
	if visibleRead == "" {
		t.Fatalf("expected a visible Read tool row during scroll; got %d texts", len(ui.Texts()))
	}
	if err := ui.Click(visibleRead); err != nil {
		t.Fatalf("click %q: %v", visibleRead, err)
	}
	ui.Advance(time.Second)
	if !ui.HasText("package pkg") {
		t.Fatalf("clicking %q did not reveal activity body", visibleRead)
	}
	if err := ui.Click(visibleRead); err != nil {
		t.Fatalf("second click %q: %v", visibleRead, err)
	}
	ui.Advance(time.Second)
	if ui.HasText("package pkg") {
		t.Fatalf("second click %q did not collapse activity body", visibleRead)
	}

	// In-place item mutation must invalidate transcriptCache immediately.
	d := m.Details["s"]
	for i := range d.Items {
		if d.Items[i].Name == "Read" && strings.Contains(visibleRead, fmt.Sprintf("read_%04d.go", i-9)) {
			d.Items[i].Text = `{"file_path":"/repo/pkg0/mutated_target.go"}`
			break
		}
	}
	m.Details["s"] = d
	v.Sync()
	ui.Frame()
	if v.transcriptCache == cachedBeforeScroll {
		t.Fatal("expected in-place item mutation to invalidate transcriptCache")
	}
	if !ui.HasText("读取 mutated_target.go") {
		t.Fatal("expected mutated tool title to render after cache invalidation")
	}

	// Collapsing the tool group must also invalidate transcriptCache.
	cachedAfterMutation := v.transcriptCache
	m.SetToolDisclosure(groupKey, app.ToolClosedAfterProse)
	v.Sync()
	ui.Frame()
	if v.transcriptCache == cachedAfterMutation {
		t.Fatal("expected tool group disclosure change to invalidate transcriptCache")
	}
	if ui.HasText("读取 mutated_target.go") {
		t.Fatal("expected collapsed tool group to hide child tool rows")
	}
}

func TestTryTailStreamingUpdateGuardsMetadataAndInvalidatesOutline(t *testing.T) {
	m := app.NewModel()
	m.Connected = true
	m.WorkspaceID = "w"
	m.SessionID = "s"
	m.Snapshot.Workspaces = []domain.Workspace{{ID: "w", Name: "shioji"}}
	detail := makeLargeToolGroupDetail("s", 4, 32)
	lastIdx := len(detail.Items) - 1
	detail.Items[lastIdx].Final = false
	detail.Items[lastIdx].Text = "Initial streaming text"
	m.Snapshot.Sessions = []domain.Session{detail.Session}
	m.Details["s"] = detail

	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1200, 800)
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)

	proj := v.transcriptCache
	if proj == nil {
		t.Fatal("expected transcriptCache to be populated")
	}
	entriesBefore := proj.outlineEntriesFor(domain.HistoryOutline{}, false)
	if len(entriesBefore) == 0 || entriesBefore[len(entriesBefore)-1].Reply != "Initial streaming text" {
		t.Fatalf("unexpected initial outline entries: %+v", entriesBefore)
	}

	// Streaming text delta hits the O(1) tail fast path AND refreshes cached outline.
	d := m.Details["s"]
	d.Items = append([]domain.Item(nil), d.Items...)
	d.Items[lastIdx].Text = "Initial streaming text + more tokens"
	m.Details["s"] = d
	m.Sequence++
	v.Sync()
	ui.Frame()
	if v.transcriptCache != proj {
		t.Fatal("expected streaming text delta to take O(1) tail fast path")
	}
	entriesAfter := v.transcriptCache.outlineEntriesFor(domain.HistoryOutline{}, false)
	if entriesAfter[len(entriesAfter)-1].Reply != "Initial streaming text + more tokens" {
		t.Fatalf("expected outline reply to refresh after tail fast-path update, got %q", entriesAfter[len(entriesAfter)-1].Reply)
	}

	// Changing a non-text metadata field (e.g., Phase) must invalidate the projection.
	d2 := m.Details["s"]
	d2.Items = append([]domain.Item(nil), d2.Items...)
	d2.Items[lastIdx].Phase = "commentary"
	m.Details["s"] = d2
	m.Sequence++
	v.Sync()
	ui.Frame()
	if v.transcriptCache == proj {
		t.Fatal("expected Phase metadata change to invalidate transcriptCache")
	}
}

func TestToolDisclosureAnimationReusesTranscriptCacheAndDefersStateEncode(t *testing.T) {
	m := app.NewModel()
	m.Connected = true
	m.WorkspaceID = "w"
	m.SessionID = "s"
	m.Snapshot.Workspaces = []domain.Workspace{{ID: "w", Name: "shioji"}}
	detail := makeLargeToolGroupDetail("s", 160, 128)
	m.Snapshot.Sessions = []domain.Session{detail.Session}
	m.Details["s"] = detail

	statePath := filepath.Join(t.TempDir(), "state.json")
	v := New(m, nil, statePath)
	v.Saver.SetDebounce(350 * time.Millisecond)
	defer v.Saver.Close()

	ui := n.NewTester(v.View, 1200, 800)
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)

	// Simulate user sitting idle past the state-encode throttle before toggling.
	idleStamp := time.Now().Add(-time.Second)

	const heading = "160 次工具调用"
	if err := ui.Click(heading); err != nil {
		t.Fatalf("expand click failed: %v", err)
	}
	if !v.toolsAnimating {
		t.Fatal("expected expand click to enter toolsAnimating state")
	}
	expandCache := v.transcriptCache
	if expandCache == nil {
		t.Fatal("expected transcriptCache to stay populated during expand animation")
	}

	// Reset encode timestamp mid-animation: every animation frame must defer
	// debounced EncodeState until the animation settles, while reusing expandCache.
	v.lastQueueEncode = idleStamp
	for step := range 12 {
		ui.Advance(16 * time.Millisecond)
		if v.transcriptCache != expandCache {
			t.Fatalf("expand frame %d rebuilt transcriptCache instead of updating in place", step)
		}
		if v.toolsAnimating && !v.lastQueueEncode.Equal(idleStamp) {
			t.Fatalf("expand frame %d encoded debounced state while still animating", step)
		}
	}
	if v.toolsAnimating {
		t.Fatal("expected expand animation to settle")
	}
	if v.lastQueueEncode.Equal(idleStamp) {
		t.Fatal("expected state encoding to resume once disclosure animation settled")
	}

	// Collapsing an open group reuses the open projection across frame 0 and all
	// collapse frames, rebuilding once only on the final settle frame.
	if err := ui.Click(heading); err != nil {
		t.Fatalf("collapse click failed: %v", err)
	}
	if v.transcriptCache != expandCache {
		t.Fatal("expected collapse frame 0 to reuse the open transcriptCache")
	}
	v.lastQueueEncode = idleStamp
	for step := range 8 {
		ui.Frame()
		if v.toolsAnimating && v.transcriptCache != expandCache {
			t.Fatalf("collapse frame %d rebuilt transcriptCache mid-animation", step)
		}
		if v.toolsAnimating && !v.lastQueueEncode.Equal(idleStamp) {
			t.Fatalf("collapse frame %d encoded debounced state while still animating", step)
		}
	}
	v.Sync(

	// Mid-flight reversal back to open must keep reusing the same projection.
	)

	ui.Frame()
	if err := ui.Click(heading); err != nil {
		t.Fatalf("reversal click failed: %v", err)
	}
	if v.transcriptCache != expandCache {
		t.Fatal("expected mid-flight reversal to reuse transcriptCache")
	}
	ui.Advance(300 * time.Millisecond)
	if v.toolsAnimating || v.transcriptCache != expandCache {
		t.Fatalf("expected reversal to settle on the same open transcriptCache: anim=%v cache=%p want=%p closed=%v motions=%d",
			v.toolsAnimating, v.transcriptCache, expandCache, m.ToolDisclosure("tool-group:s/tool-0000").Closed(), len(v.toolMotions))
	}

	// Full collapse must settle and unmount child rows on the final frame.
	if err := ui.Click(heading); err != nil {
		t.Fatalf("final collapse click failed: %v", err)
	}
	ui.Advance(300 * time.Millisecond)
	if v.toolsAnimating {
		t.Fatal("expected final collapse to settle")
	}
	if v.transcriptCache == nil || v.transcriptCache == expandCache {
		t.Fatal("expected collapse settle frame to produce a compact collapsed transcriptCache")
	}
	if len(v.transcriptCache.rows) >= 160 {
		t.Fatalf("expected collapsed cache to unmount tool rows, got %d rows", len(v.transcriptCache.rows))
	}
}

func BenchmarkTranscriptRowsExpanded500_8KB(b *testing.B) {
	m := app.NewModel()
	m.Connected = true
	m.WorkspaceID = "w"
	m.SessionID = "s"
	detail := makeLargeToolGroupDetail("s", 500, 4096)
	m.Details["s"] = detail
	m.SetToolDisclosure("tool-group:s/tool-0000", app.ToolOpenedAfterProse)

	v := New(m, nil, "")
	v.frameTime = time.Now()
	// Warm once so arrival baseline and tool title cache are populated.
	_ = v.transcriptRows(detail.Items)
	v.frameTime = v.frameTime.Add(time.Second)
	_ = v.transcriptRows(detail.Items)

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		rows := v.transcriptRows(detail.Items)
		if len(rows) < 500 {
			b.Fatalf("expected expanded rows, got %d", len(rows))
		}
	}
}

func BenchmarkScrollExpanded500_16KB(b *testing.B) {
	m := app.NewModel()
	m.Connected = true
	m.WorkspaceID = "w"
	m.SessionID = "s"
	m.Snapshot.Workspaces = []domain.Workspace{{ID: "w", Name: "shioji"}}
	detail := makeLargeToolGroupDetail("s", 500, 8192)
	m.Snapshot.Sessions = []domain.Session{detail.Session}
	m.Details["s"] = detail
	var prompts []domain.HistoryPrompt
	for _, it := range detail.Items {
		if it.Kind == "user" {
			prompts = append(prompts, domain.HistoryPrompt{ID: it.ID, TurnID: it.TurnID, Order: it.Order, Text: it.Text})
		}
	}
	m.HistoryOutlines["s"] = domain.HistoryOutline{SessionID: "s", Prompts: prompts, Sequence: 1}

	v := New(m, nil, "")
	ui := n.NewTester(v.View, 1200, 800)
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)
	m.SetToolDisclosure("tool-group:s/tool-0000", app.ToolOpenedAfterProse)
	v.Sync()
	ui.Frame()
	ui.Advance(time.Second)

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		dy := float32(60)
		if (i/40)%2 == 1 {
			dy = -60
		}
		ui.Scroll(n.Point{X: 600, Y: 400}, 0, dy)
	}
}
