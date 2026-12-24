package worker

import (
	"testing"

	"shioji/internal/domain"
)

func TestCoalesceEventsCollapsesSupersededItemUpsertsAndPreservesBarriers(t *testing.T) {
	resetOrder := int64(1)
	events := []domain.Event{
		{Sequence: 1, SessionID: "s1", Type: "item.upsert", Item: &domain.Item{ID: "a1", Kind: "assistant", Text: "h"}},
		{Sequence: 2, SessionID: "s1", Type: "item.upsert", Item: &domain.Item{ID: "a1", Kind: "assistant", Text: "he"}},
		{Sequence: 3, SessionID: "s1", Type: "item.upsert", Item: &domain.Item{ID: "a1", Kind: "assistant", Text: "hel"}},
		// User items must never be coalesced.
		{Sequence: 4, SessionID: "s1", Type: "item.upsert", Item: &domain.Item{ID: "u1", Kind: "user", Text: "ping"}},
		// Barrier resets coalescing state so pre-reset item isn't merged across reset.
		{Sequence: 5, SessionID: "s1", Type: "history.reset", HistoryTurnOrder: &resetOrder},
		{Sequence: 6, SessionID: "s1", Type: "item.upsert", Item: &domain.Item{ID: "a1", Kind: "assistant", Text: "after-1"}},
		{Sequence: 7, SessionID: "s1", Type: "item.upsert", Item: &domain.Item{ID: "a1", Kind: "assistant", Text: "after-2", Final: true}},
		// Work items coalesce independently per (SessionID, WorkID, WorkItem.ID).
		{Sequence: 8, SessionID: "s1", Type: "work.item", WorkID: "w1", WorkItem: &domain.Item{ID: "wi1", Kind: "assistant", Text: "step 1"}},
		{Sequence: 9, SessionID: "s1", Type: "work.item", WorkID: "w1", WorkItem: &domain.Item{ID: "wi1", Kind: "assistant", Text: "step 1+2"}},
		// Events past head are excluded.
		{Sequence: 10, SessionID: "s1", Type: "item.upsert", Item: &domain.Item{ID: "a2", Kind: "assistant", Text: "future"}},
	}

	got := coalesceEvents(events, 9)
	if len(got) != 5 {
		t.Fatalf("len(coalesced) = %d, want 5: %+v", len(got), got)
	}
	wantSeqs := []int64{3, 4, 5, 7, 9}
	for i, seq := range wantSeqs {
		if got[i].Sequence != seq {
			t.Fatalf("got[%d].Sequence = %d, want %d", i, got[i].Sequence, seq)
		}
	}
	if got[0].Item.Text != "hel" || got[3].Item.Text != "after-2" || !got[3].Item.Final || got[4].WorkItem.Text != "step 1+2" {
		t.Fatalf("unexpected coalesced payloads: %+v", got)
	}
}

func TestCoalesceNeverDropsItemsAcrossLifecycleChanges(t *testing.T) {
	for _, kind := range []string{"request.open", "turn", "context.usage", "history.reset"} {
		first := domain.Event{Sequence: 1, Type: "item.upsert", Item: &domain.Item{ID: "a", Kind: "assistant", Text: "first"}}
		last := first
		last.Sequence = 3
		got := coalesceEvents([]domain.Event{first, {Sequence: 2, Type: kind}, last}, 3)
		if len(got) != 3 {
			t.Errorf("merged across %s", kind)
		}
	}
}
