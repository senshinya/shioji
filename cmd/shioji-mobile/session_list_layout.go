//go:build ios || android

package main

import (
	"sort"
	"time"

	"github.com/egoist/mygo/ui"

	"shioji/internal/mobileclient"
)

// The retained elements know their current screen positions, even on frames
// where MyGo replays their previous paint without calling DrawOver.
type sessionListLayout struct {
	filter      mobileclient.WorkspaceLocation
	zoom        float32
	sections    []*sessionListSection
	targets     map[string]contextMenuTarget
	from        map[string]ui.Rect
	movingUntil time.Time
	menuRows    []contextMenuRow
	exclusions  [][4]float32
}

type sessionListSection struct {
	header sessionMenuRow
	rows   []sessionMenuRow
}

type sessionMenuRow struct {
	button, grip, outer ui.Element
	key, node           string
}

// Capture origins only when replacing the list. Keep the actual on-screen
// position for a second regrouping that interrupts the first.
func (l *sessionListLayout) positions() map[string]ui.Rect {
	boxes := make(map[string]ui.Rect, len(l.targets))
	for _, s := range l.sections {
		for _, r := range s.rows {
			if b := r.outer.Bounds(); !b.Empty() {
				boxes[r.key] = b
			}
		}
	}
	return boxes
}

func (l *sessionListLayout) visibleMenu(view ui.Rect) contextMenuFrame {
	// publish copies clipped rectangles before queuing a native update.
	f := contextMenuFrame{zoom: l.zoom, targets: l.targets, rows: l.menuRows[:0], excluded: l.exclusions[:0]}
	add := func(row sessionMenuRow, box ui.Rect) {
		if row.key == "" {
			f.excludeRect(box)
			return
		}
		f.excludeRect(row.grip.Bounds())
		target := l.targets[row.key]
		f.rows = append(f.rows, contextMenuRow{
			Node: row.node, Key: row.key,
			Rect: [4]float32{box.X, box.Y, box.W, box.H}, Preview: target.session.ID != "", Commands: target.commands,
		})
	}
	// During regrouping rows can cross. Once settled, each section is in
	// layout order and only the visible slice needs window coordinates.
	moving := ui.Current().Now().Before(l.movingUntil)
	for _, s := range l.sections {
		first := 0
		if !moving {
			first = sort.Search(len(s.rows), func(i int) bool {
				r := s.rows[i].button.LayoutBounds()
				return r.Y+r.H > view.Y
			})
		}
		for _, row := range s.rows[first:] {
			b := row.button.Bounds()
			if !moving && b.Y >= view.Y+view.H {
				break
			}
			if !b.Intersect(view).Empty() {
				add(row, b)
			}
		}
		// UIKit picks the last matching rect. Sticky headers cover rows.
		if b := s.header.button.Bounds(); !b.Intersect(view).Empty() {
			add(s.header, b)
		}
	}
	l.menuRows, l.exclusions = f.rows, f.excluded
	return f
}
