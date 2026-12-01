package markdown

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestStaticDocumentAndCodeCachesReuseAndIsolateStreaming(t *testing.T) {
	src := "# Heading\n\nSome **bold** text and `inline` code.\n\n```go\npackage main\n\nfunc main() {\n\tprintln(\"hi\")\n}\n```\n"
	var firstDoc, secondDoc *viewState

	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() {
			el1 := View(c.Key("one"), src, nil)
			firstDoc = *ui.Local(el1, stateKey{}, func() *viewState { return nil })
			el2 := View(c.Key("two"), src, nil)
			secondDoc = *ui.Local(el2, stateKey{}, func() *viewState { return nil })
		})
	}, 400, 400)
	tt.Frame()

	if firstDoc == nil || secondDoc == nil || firstDoc.doc == nil || secondDoc.doc == nil {
		t.Fatal("expected markdown view states to be populated")
	}
	if firstDoc.doc != secondDoc.doc {
		t.Fatal("expected static markdown views with identical source to share cached parsed document")
	}
	if !firstDoc.sharedDoc || !secondDoc.sharedDoc {
		t.Fatal("expected static views to mark their document as shared")
	}
	if cached, ok := lookupCachedCode("go", "package main\n\nfunc main() {\n\tprintln(\"hi\")\n}\n"); !ok || len(cached.lines) != 5 {
		t.Fatalf("expected closed go code block to be cached, ok=%v lines=%d", ok, len(cached.lines))
	}

	// Transitioning a view from static cached document into streaming must detach from the shared doc.
	shared := firstDoc.doc
	streaming := false
	text := src
	var state *viewState
	tt2 := ui.NewTester(func(c *ui.Context) {
		var el ui.Element
		if streaming {
			el = Stream(c, text, nil)
		} else {
			el = View(c, text, nil)
		}
		state = *ui.Local(el, stateKey{}, func() *viewState { return nil })
	}, 400, 400)
	tt2.Frame()
	if state.doc != shared {
		t.Fatal("expected initial static view to reuse shared cached document")
	}
	streaming = true
	text = src + "\nMore streaming text"
	tt2.Frame()
	if state.doc == shared || state.sharedDoc {
		t.Fatal("streaming view must detach from shared cached document instead of mutating it")
	}
	if shared.Source() != src {
		t.Fatalf("shared cached document was mutated: got %q", shared.Source())
	}
}
