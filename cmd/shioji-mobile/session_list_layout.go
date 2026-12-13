//go:build ios || android

package main

import (
	"sort"
	"time"

	"github.com/egoist/mygo/ui"
)

// Retain the native elements, but publish actions only for the latest snapshot.
// Departing rows can finish painting without accepting stale menu commands.
type sessionListLayout struct {
	zoom          float32
	rows, headers []string
	nodes         map[string]*sessionMenuRow
	targets       map[string]contextMenuTarget
	movingUntil   time.Time
	menuRows      []contextMenuRow
	exclusions    [][4]float32
}

type sessionMenuRow struct {
	button, grip ui.Element
	lifted       *ui.Signal[bool]
	node         string
}

func (l *sessionListLayout) visibleMenu(view ui.Rect) contextMenuFrame {
	f := contextMenuFrame{zoom: l.zoom, targets: l.targets, rows: l.menuRows[:0], excluded: l.exclusions[:0]}
	add := func(key string, box ui.Rect) {
		target, ok := l.targets[key]
		if !ok {
			f.excludeRect(box)
			return
		}
		row := l.nodes[key]
		f.excludeRect(row.grip.Bounds())
		f.rows = append(f.rows, contextMenuRow{
			Node: row.node, Key: key, Rect: [4]float32{box.X, box.Y, box.W, box.H}, Preview: target.session.ID != "", Commands: target.commands,
		})
	}
	moving := ui.Current().Now().Before(l.movingUntil)
	first := 0
	if !moving {
		first = sort.Search(len(l.rows), func(i int) bool {
			r := l.nodes[l.rows[i]].button.LayoutBounds()
			return r.Y+r.H > view.Y
		})
	}
	var front []string
	for _, key := range l.rows[first:] {
		b := l.nodes[key].button.Bounds()
		if !moving && b.Y >= view.Y+view.H {
			break
		}
		if !b.Intersect(view).Empty() {
			if moving && l.nodes[key].lifted.Peek() {
				front = append(front, key)
				continue
			}
			add(key, b)
		}
	}
	// UIKit picks the last matching rect. Sticky headers cover rows.
	for _, key := range l.headers {
		if b := l.nodes[key].button.Bounds(); !b.Intersect(view).Empty() {
			add(key, b)
		}
	}
	for _, key := range front {
		add(key, l.nodes[key].button.Bounds())
	}
	l.menuRows, l.exclusions = f.rows, f.excluded
	return f
}
