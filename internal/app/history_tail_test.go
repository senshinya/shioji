package app

import (
	"context"
	"shioji/internal/domain"
	"testing"
)

func TestTailHistoryPreviewIsIndependentAndChecksSnapshot(t *testing.T) {
	for _, stale := range []bool{false, true} {
		var preview domain.SessionDetail
		got, err := readHistoryChunks(context.Background(), domain.HistoryQuery{SessionID: "s", Rounds: 20, TailFirst: true}, func(_ context.Context, q domain.HistoryQuery) (domain.SessionDetail, error) {
			d := domain.SessionDetail{Session: domain.Session{ID: "s", ThreadID: "t"}, History: &domain.HistoryWindow{WindowFirst: 1, WindowLast: 4, First: 3, Last: 4}, Sequence: 10, Items: []domain.Item{{ID: "c", Order: 3}, {ID: "d", Order: 4}}}
			if q.Before != 0 {
				if q.Before != 3 || q.ThreadID != "t" || preview.History == nil {
					t.Fatal("missing preview or cursor")
				}
				d.History.First, d.History.Last = 1, 2
				d.Items = []domain.Item{{ID: "a", Order: 1}, {ID: "b", Order: 2}}
				if stale {
					d.Sequence++
				}
			}
			return d, nil
		}, func(d domain.SessionDetail) { preview = d })
		if stale {
			if err == nil {
				t.Fatal("accepted changed snapshot")
			}
			continue
		}
		if err != nil || len(got.Items) != 4 || got.Items[0].ID != "a" || got.History.First != 1 || preview.History.First != 3 || len(preview.Items) != 2 || !preview.History.Older {
			t.Fatal(got.History, preview.History, err)
		}
	}
}

func TestHistoryReadPreservesLifecycleBarriers(t *testing.T) {
	r := new(HistoryRead)
	item := domain.Event{Type: "item.upsert", Item: &domain.Item{ID: "i", Kind: "assistant"}}
	r.observe(item)
	r.observe(domain.Event{Type: "request.open"})
	r.observe(item)
	if len(r.Events) != 3 {
		t.Fatal("upsert merged across request")
	}
}

func TestOpeningTailKeepsLiveUpdatesAndDoesNotReopen(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		m := NewModel()
		m.ConnectionEpoch = "e"
		session := domain.Session{ID: "s", ThreadID: "t", Revision: 1}
		m.Snapshot.Sessions = []domain.Session{session}
		c := NewController("")
		cancel := c.queueInitialHistory(context.Background(), "s", "e", "g", true)
		(<-c.Updates)(m)
		j := <-c.Jobs
		q := j.Input.(domain.HistoryQuery)
		if !q.TailFirst || q.Rounds != 20 {
			t.Fatal(q)
		}
		tail := domain.SessionDetail{Session: session, History: &domain.HistoryWindow{First: 3, Last: 3, WindowFirst: 1, WindowLast: 3, Older: true}, Items: []domain.Item{{ID: "a", Kind: "assistant", Order: 3, Text: "snapshot"}}}
		j.historyPreview(tail)
		(<-c.Updates)(m)
		if !m.HistoryReads["s"].Preview || !m.HistoryReads["s"].Pending || !m.Details["s"].HasLoadedHistory() {
			t.Fatal("no preview")
		}
		delete(m.HistoryOpenings, "s")
		delete(m.FoldToolHistory, "s")
		if err := m.ApplyEvent(domain.Event{Sequence: 1, SessionID: "s", Type: "item.upsert", Item: &domain.Item{ID: "a", Kind: "assistant", Order: 3, Text: "live"}}); err != nil {
			t.Fatal(err)
		}
		if cancelled {
			cancel()
		}
		*j.historyResult = domain.SessionDetail{Session: session, History: &domain.HistoryWindow{First: 1, Last: 3}, Items: []domain.Item{{ID: "q", Order: 1, Kind: "user"}, {ID: "a", Order: 3, Kind: "assistant", Text: "snapshot"}}}
		j.Apply(m, nil, nil)
		cancel()
		got := m.Details["s"].Items
		if got[len(got)-1].Text != "live" || (len(got) == 1) != cancelled || m.HistoryOpenings["s"] || m.FoldToolHistory["s"] {
			t.Fatal("backfill displaced live or cancelled state", got)
		}
	}
}
