package ui

import "github.com/egoist/mygo/style"

// TransformFunc sets a callback evaluated after layout with the element's
// current-frame border box in window coordinates, composing its result after
// the element's static Pose and Transforms. A nil callback clears it.
func (el Element) TransformFunc(fn func(Rect) style.Transform) Element {
	id := el.node()
	if id == 0 {
		return el
	}
	e := el.c.e
	x := e.x(id)
	x.transformFn = fn
	n := e.n(id)
	if fn != nil {
		n.flags |= flagPosed
		e.overflowUp(id)
	} else if !e.style(id).posed() && (x.motion == nil || x.motion.drag == nil && (x.motion.live == nil || !x.motion.live.posed)) {
		n.flags &^= flagPosed
	}
	if e.hasFlow {
		e.invalidateFlow(n.parent)
	}
	e.mark(id, dirtyPaint)
	return el
}
