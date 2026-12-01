package ui

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/internal/text"
)

func TestListScrollReusesRowLayoutCache(t *testing.T) {
	s := ListState{
		Key: func(i int) any { return i },
	}
	var listEl Element
	rowTexts := map[int]Element{}
	tt := NewTester(func(c *Context) {
		clear(rowTexts)
		listEl = List(c, &s, 80, func(i int) {
			row := c.Key(i)
			Column(row).Padding(8, 12).Gap(4).Children(func() {
				Text(row, fmt.Sprintf("Message %02d heading", i)).FontWeight(600)
				rowTexts[i] = Text(row, fmt.Sprintf("Body paragraph for item %02d that wraps across lines inside the list viewport.", i))
			})
		}).Fill()
	}, 360, 420)

	nodeFor := func(el Element) *node {
		return el.owner.rt.nodeAt(el.slot)
	}

	// Warm initial layout and record shaped text layouts per visible row.
	tt.Frame()
	if len(rowTexts) == 0 {
		t.Fatal("expected visible rows on initial frame")
	}
	initialTL := map[int]*text.Layout{}
	for i, el := range rowTexts {
		n := nodeFor(el)
		if n == nil || n.tl == nil {
			t.Fatalf("row %d missing text layout after initial frame", i)
		}
		initialTL[i] = n.tl
	}

	// Small scroll within the mounted window: mounted rows must be marked layReuse
	// and keep the exact same *text.Layout without re-shaping.
	tt.Wheel(180, 200, 0, -24)
	tt.Frame()
	reusedRows := 0
	for c := nodeFor(listEl).first; c != nil; c = c.next {
		if c.listRow && c.lay&layReuse != 0 {
			reusedRows++
		}
	}
	if reusedRows == 0 {
		t.Fatal("expected mounted list rows to have layReuse set on scroll frame")
	}
	preserved := 0
	for i, el := range rowTexts {
		if prev, ok := initialTL[i]; ok {
			if nodeFor(el).tl != prev {
				t.Fatalf("row %d re-shaped text layout on small scroll", i)
			}
			preserved++
		}
	}
	if preserved == 0 {
		t.Fatal("expected overlapping rows after small scroll")
	}

	// Scroll far enough that top rows unmount and bottom rows mount; remaining
	// visible rows must still reuse their cached layout despite shifted indices.
	beforeFirst, _ := s.Visible()
	s.ScrollTo(3, Start)
	tt.Frame()
	afterFirst, _ := s.Visible()
	if afterFirst <= beforeFirst {
		t.Fatalf("expected scroll to advance visible first row: before=%d after=%d", beforeFirst, afterFirst)
	}
	preserved = 0
	for i, el := range rowTexts {
		if prev, ok := initialTL[i]; ok {
			if nodeFor(el).tl != prev {
				t.Fatalf("row %d re-shaped text layout after top rows scrolled off", i)
			}
			preserved++
		}
	}
	if preserved == 0 {
		t.Fatal("expected at least one overlapping row to verify layout reuse across unmount")
	}
}
