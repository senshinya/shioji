package mobileclient

import (
	"testing"
	"time"

	"shioji/internal/domain"
)

func TestSessionInputDayUsesDeviceCalendarAndUnknownDate(t *testing.T) {
	location, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	// The previous calendar day has 23 hours when daylight saving starts.
	now := time.Date(2026, 3, 9, 0, 10, 0, 0, location)
	tests := []struct {
		instant time.Time
		want    SessionInputDay
	}{
		{time.Date(2026, 3, 9, 4, 0, 0, 0, time.UTC), SessionInputToday},
		{time.Date(2026, 3, 9, 3, 59, 0, 0, time.UTC), SessionInputYesterday},
		{time.Date(2026, 3, 8, 5, 0, 0, 0, time.UTC), SessionInputYesterday},
		{time.Date(2026, 3, 8, 4, 59, 0, 0, time.UTC), SessionInputEarlier},
		{time.Time{}, SessionInputUnknown},
		{time.Date(2026, 3, 10, 4, 0, 0, 0, time.UTC), SessionInputUnknown},
	}
	for _, test := range tests {
		if got := InputDay(test.instant, now); got != test.want {
			t.Errorf("bucket of %v on %v = %v, want %v", test.instant, now, got, test.want)
		}
	}
}

func TestSessionUpdatedAtPrefersLaterTimestamp(t *testing.T) {
	base := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	times := map[string]time.Time{
		"input-newer": base.Add(10 * time.Minute),
		"comp-newer":  base.Add(2 * time.Minute),
	}
	if got := SessionUpdatedAt(domain.Session{
		ID:         "input-newer",
		Completion: &domain.ReplyCompletion{CompletedAt: base.Add(5 * time.Minute)},
	}, times); !got.Equal(base.Add(10 * time.Minute)) {
		t.Fatalf("input-newer updatedAt = %v, want %v", got, base.Add(10*time.Minute))
	}
	if got := SessionUpdatedAt(domain.Session{
		ID:         "comp-newer",
		Completion: &domain.ReplyCompletion{CompletedAt: base.Add(8 * time.Minute)},
	}, times); !got.Equal(base.Add(8 * time.Minute)) {
		t.Fatalf("comp-newer updatedAt = %v, want %v", got, base.Add(8*time.Minute))
	}
	if got := SessionUpdatedAt(domain.Session{ID: "missing"}, nil); !got.IsZero() {
		t.Fatalf("missing updatedAt = %v, want zero", got)
	}
}
