package ui

import (
	"math"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

type queuedRowDrag struct {
	session, id, epoch string
	revision           int64
	from, to           int
	phase              queueDragPhase
}

type queueDragPhase uint8

const (
	queueDragArmed queueDragPhase = iota
	queueDragging
	queueDragSaving
)

func (v *View) editQueued(id string) {
	m := v.Model
	if v.pendingQueueCommand(m.SessionID) != nil || m.HasPendingInput() || m.HistoryEdits[m.SessionID].ItemID != "" {
		return
	}
	if edit := m.QueueEdits[m.SessionID]; edit.ID == id && edit.Submitted != nil {
		m.ResumeQueueEdit(m.SessionID, edit.Revision)
	} else if err := m.EditQueued(id); err != nil {
		v.Model.Error = err.Error()
		v.bump(v.signals().bannerRev)
		return
	}
	v.focusComposer = true
	if a := v.queueArrival(id); a != nil {
		a.started = v.frameTime.Add(-queueArrivalDuration)
	}
	v.bump(v.signals().queueRev, v.signals().composerRev)
}

// previewQueueRows reflects an in-flight reorder save until the worker replies.
func (v *View) previewQueueRows(q domain.QueueState) []domain.QueueItem {
	d := v.queueDrag
	if d == nil || d.session != q.SessionID || d.epoch != v.Model.ConnectionEpoch || d.revision != q.Revision || d.phase != queueDragSaving {
		return q.Items
	}
	from := -1
	for i, item := range q.Items {
		if item.ID == d.id {
			from = i
			break
		}
	}
	if from < 0 || from == d.to || d.to < 0 || d.to >= len(q.Items) {
		return q.Items
	}
	items := append([]domain.QueueItem(nil), q.Items...)
	item := items[from]
	if from < d.to {
		copy(items[from:d.to], items[from+1:d.to+1])
	} else {
		copy(items[d.to+1:from+1], items[d.to:from])
	}
	items[d.to] = item
	return items
}

func (v *View) queueCanReorder(q domain.QueueState) bool {
	m := v.Model
	if !m.Connected || v.pendingQueueCommand(q.SessionID) != nil || m.ActiveQueueEdit(q.SessionID).ID != "" || len(q.Items) <= 1 {
		return false
	}
	for _, queued := range q.Items {
		if queued.State.Reserved() {
			return false
		}
	}
	return true
}

// queueRowGestures attaches double-click edit and vertical Draggable reorder
// gestures to a retained queue row element.
func (v *View) queueRowGestures(
	row n.Element,
	itemID string,
	currentQueue func() domain.QueueState,
	currentIndex func() int,
	dragPreview *n.Signal[int],
) *n.Signal[bool] {
	offsetSig := n.NewSignal(n.Point{})
	draggingSig := n.NewSignal(false)

	row.OnPointer(func(ev n.PointerEvent) {
		if ev.Kind == n.PointerPress && ev.Button == 0 && ev.Clicks >= 2 {
			q := currentQueue()
			m := v.Model
			unlocked := m.Connected && v.pendingQueueCommand(q.SessionID) == nil && m.ActiveQueueEdit(q.SessionID).ID == ""
			if item, ok := queueItem(q, itemID); ok && unlocked && !m.HasPendingInput() && !item.State.Reserved() {
				v.editQueued(item.ID)
			}
		}
	})

	row.Draggable(offsetSig, n.DraggableOptions{
		Axis:     s.Vertical,
		Dragging: draggingSig,
		Snap:     func(n.Point) n.Point { return n.Point{} },
		OnDragEnd: func(n.Point) {
			d := v.queueDrag
			q := currentQueue()
			if d == nil || d.id != itemID || d.session != q.SessionID || d.epoch != v.Model.ConnectionEpoch || d.revision != q.Revision {
				if d != nil && d.id == itemID && d.phase != queueDragSaving {
					v.queueDrag = nil
					dragPreview.Set(-1)
				}
				return
			}
			if d.from == d.to || d.to < 0 || d.to >= len(q.Items) {
				v.queueDrag = nil
				dragPreview.Set(-1)
				v.bump(v.signals().queueRev)
				return
			}
			before := ""
			index := 0
			for _, item := range q.Items {
				if item.ID == d.id {
					continue
				}
				if index == d.to {
					before = item.ID
				}
				index++
			}
			d.phase = queueDragSaving
			dragPreview.Set(-1)
			v.queueCommand("queue.reorder", protocol.QueueInput{SessionID: q.SessionID, ID: d.id, BeforeID: before, Revision: d.revision})
			v.bump(v.signals().queueRev)
		},
	})

	n.Watch(draggingSig.Get, func(dragging, was bool) {
		if dragging && !was {
			q := currentQueue()
			if !v.queueCanReorder(q) {
				offsetSig.Set(n.Point{})
				return
			}
			from := currentIndex()
			if from < 0 {
				return
			}
			v.queueDrag = &queuedRowDrag{
				session:  q.SessionID,
				id:       itemID,
				epoch:    v.Model.ConnectionEpoch,
				revision: q.Revision,
				from:     from,
				to:       from,
				phase:    queueDragging,
			}
			dragPreview.Set(from)
		} else if !dragging && was {
			if d := v.queueDrag; d != nil && d.id == itemID && d.phase == queueDragging {
				v.queueDrag = nil
				dragPreview.Set(-1)
			}
		}
	})

	n.Watch(offsetSig.Get, func(pt, _ n.Point) {
		d := v.queueDrag
		if d == nil || d.id != itemID || d.phase != queueDragging {
			return
		}
		q := currentQueue()
		if len(q.Items) <= 1 || !v.queueCanReorder(q) {
			return
		}
		to := max(0, min(len(q.Items)-1, d.from+int(math.Round(float64(pt.Y)/32))))
		if to != d.to {
			d.to = to
			dragPreview.Set(to)
		}
	})

	row.Style(
		s.Cursor(func() s.CursorShape {
			if draggingSig.Get() {
				return s.CursorGrabbing
			}
			if v.queueCanReorder(currentQueue()) {
				return s.CursorGrab
			}
			return s.CursorDefault
		}),
		s.ZIndex(func() int {
			if draggingSig.Get() {
				return 10
			}
			return 0
		}),
	)

	return draggingSig
}
