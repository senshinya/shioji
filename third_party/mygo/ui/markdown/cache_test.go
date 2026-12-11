package markdown

import (
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestStaticDocumentAndCodeCachesReuseAndIsolateStreaming(t *testing.T) {
	src := "# Heading\n\nSome **bold** text and `inline` code.\n\n```go\npackage main\n\nfunc main() {\n\tprintln(\"hi\")\n}\n```\n"
	var firstView, secondView *ViewElement

	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Percent(100)), style.Height(style.Percent(100))).Children(func() {
			firstView = View(src, nil)
			secondView = View(src, nil)
		})
	}, 400, 400)
	defer tt.Close()
	tt.Frame()

	if firstView == nil || secondView == nil || firstView.st.doc == nil || secondView.st.doc == nil {
		t.Fatal("expected markdown view states to be populated")
	}
	if firstView.st.doc != secondView.st.doc {
		t.Fatal("expected static markdown views with identical source to share cached parsed document")
	}
	if !firstView.st.sharedDoc || !secondView.st.sharedDoc {
		t.Fatal("expected static views to mark their document as shared")
	}
	if cached, ok := lookupCachedCode("go", "package main\n\nfunc main() {\n\tprintln(\"hi\")\n}\n"); !ok || len(cached.lines) != 5 {
		t.Fatalf("expected closed go code block to be cached, ok=%v lines=%d", ok, len(cached.lines))
	}
	assertCleanReactive(t, tt)

	// Transitioning a view from static cached document into streaming must detach from the shared doc.
	shared := firstView.st.doc
	done := ui.NewSignal(true)
	text := ui.NewSignal(src)
	var streamView *ViewElement
	tt2 := ui.NewTester(func() {
		streamView = Stream(text, done, nil)
	}, 400, 400)
	defer tt2.Close()
	tt2.Frame()
	if streamView.st.doc != shared {
		t.Fatal("expected initial static view to reuse shared cached document")
	}
	done.Set(false)
	text.Set(src + "\nMore streaming text")
	tt2.Frame()
	if streamView.st.doc == shared || streamView.st.sharedDoc {
		t.Fatal("streaming view must detach from shared cached document instead of mutating it")
	}
	if shared.Source() != src {
		t.Fatalf("shared cached document was mutated: got %q", shared.Source())
	}
	assertCleanReactive(t, tt2)

	// Swapping between two cached documents with identical first byte and length
	// must rebuild paragraphs rather than hitting stale block revision caches.
	docText := ui.NewSignal("# abc\n")
	tt3 := ui.NewTester(func() {
		View(docText, nil)
	}, 400, 400)
	defer tt3.Close()
	tt3.Frame()
	if !tt3.HasText("abc") {
		t.Fatalf("expected initial heading text abc, got %v", tt3.Texts())
	}
	docText.Set("# xyz\n")
	tt3.Frame()
	if !tt3.HasText("xyz") || tt3.HasText("abc") {
		t.Fatalf("expected swapped cached doc text xyz, got %v", tt3.Texts())
	}
	assertCleanReactive(t, tt3)
}
