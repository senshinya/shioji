package ui

// TransformFunc sets a callback evaluated after layout with the element's
// current-frame border box in window coordinates, composing its result after
// the element's static Transform. A nil callback clears it.
func (_handle Element) TransformFunc(fn func(Rect) Transform) Element {
	_node := _handle.node()
	if _node == nil {
		return Element{}
	}
	return wrapElement(_node.TransformFunc(fn))
}
