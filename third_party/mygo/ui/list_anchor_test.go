package ui

import "testing"

func TestListAnchorModes(t *testing.T) {
	items := NewSignalFunc([]int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18}, nil)
	var list *ListElement[int, int]
	NewTester(func() {
		list = List(items, func(i int) int { return i }, func(i int, _ ListRow) {
			Box()
		})
	}, 200, 200)
	v := list.v
	if v.anchored() {
		t.Fatal("new list has an anchor")
	}
	list.KeepRow(3, 40)
	if !v.anchored() || v.animatedAnchor() || v.sentAnchor() {
		t.Fatal("fixed reading anchor")
	}
	list.ScrollToRow(9, 80, Animation{})
	if !v.animatedAnchor() || v.sentAnchor() || !v.anchorPending() {
		t.Fatal("pending reading glide")
	}
	v.beginAnchor()
	if v.anchorPending() || !v.animatedAnchor() {
		t.Fatal("reading glide lost its mode")
	}
	list.AnchorRow(10, 100, Animation{})
	if !v.sentAnchor() || !v.anchorPending() {
		t.Fatal("pending sent anchor")
	}
	v.beginAnchor()
	if v.anchorPending() || !v.sentAnchor() {
		t.Fatal("sent anchor lost its mode")
	}
	list.AnchorRow(11, 120)
	if !v.sentAnchor() || v.anchorPending() || v.pinGlide.value[0] != 120 || v.pinGlide.moving {
		t.Fatal("settled row adoption starts another glide")
	}
	list.KeepRowRevealWithinContent(12, 240, 13, 18, 56, 8, Animation{})
	if !v.revealAnchor() || !v.animatedAnchor() || !v.anchorPending() || v.sentAnchor() {
		t.Fatal("pending reveal anchor")
	}
	v.beginAnchor()
	if v.anchorPending() || !v.revealAnchor() || !v.animatedAnchor() {
		t.Fatal("reveal anchor lost its mode")
	}
	list.ReleaseRow()
	if v.anchored() {
		t.Fatal("released anchor remains active")
	}
}
