package app

import (
	"testing"

	"shioji/internal/protocol"
)

func TestSplitArtideckReplyInPlaceAndStreamingSafety(t *testing.T) {
	st := protocol.ArtideckStatus{Installed: true, HubRunning: true, HubPort: 27319, HubURLHost: "10.75.224.28"}

	// 1. Streaming partial URL on last line without newline must NOT be split yet.
	partial := "画板地址如下：\nhttp://10.75.224.28:27319/artboard/3VZr"
	blocks, trailing := SplitArtideckReply(partial, false, st)
	if len(blocks) != 1 || blocks[0].Link != nil || len(trailing) != 0 {
		t.Fatalf("partial streaming URL should remain markdown until newline/final, got blocks=%+v trailing=%+v", blocks, trailing)
	}

	// 2. As soon as newline arrives + subsequent text starts streaming, link promotes in-place and prose continues below!
	streamingWithAfter := "画板地址如下：\nhttp://10.75.224.28:27319/artboard/3VZr10mi5ZVmvEYYT4ABC?key=secret\n\n接下来我继续补全移动端"
	blocks, trailing = SplitArtideckReply(streamingWithAfter, false, st)
	if len(blocks) != 3 {
		t.Fatalf("expected [md, card, md], got %d blocks: %+v", len(blocks), blocks)
	}
	if blocks[0].Markdown != "画板地址如下：" || blocks[1].Link == nil || blocks[1].Link.ArtifactID != "3VZr10mi5ZVmvEYYT4ABC" || blocks[2].Markdown != "接下来我继续补全移动端" {
		t.Fatalf("unexpected block split: %+v", blocks)
	}
	if len(trailing) != 0 {
		t.Fatalf("unexpected trailing links while streaming: %+v", trailing)
	}

	// 3. Fenced code block URL must NOT be replaced or leaked into trailingInline.
	fenced := "示例：\n```\nhttp://127.0.0.1:27319/artboard/ABC123?key=k\n```\n以及：\n~~~\nhttp://127.0.0.1:27319/document/XYZ999?key=k\n~~~"
	blocks, trailing = SplitArtideckReply(fenced, true, st)
	if len(blocks) != 1 || blocks[0].Link != nil || len(trailing) != 0 {
		t.Fatalf("fenced code URL must not be promoted to card or trailingInline: blocks=%+v trailing=%+v", blocks, trailing)
	}

	// 4. Standalone markdown link `[查看画板](url)` promotes in-place and preserves Label; mid-sentence link goes to trailingInline with Label.
	mixed := "已整理好：\n[打开整合画板](http://127.0.0.1:27319/artboard/AAA111?key=k)\n另外细节写在 [规格文档](http://127.0.0.1:27319/document/BBB222?key=k) 第 2 节。"
	blocks, trailing = SplitArtideckReply(mixed, true, st)
	if len(blocks) != 3 || blocks[1].Link == nil || blocks[1].Link.ArtifactID != "AAA111" || blocks[1].Link.Label != "打开整合画板" {
		t.Fatalf("expected standalone markdown link promoted in-place with label, got %+v", blocks)
	}
	if blocks[0].StartOffset != 0 || blocks[2].StartOffset <= blocks[1].StartOffset {
		t.Fatalf("expected monotonic StartOffset values, got %+v", blocks)
	}
	if len(trailing) != 1 || trailing[0].ArtifactID != "BBB222" || trailing[0].Label != "规格文档" {
		t.Fatalf("expected mid-sentence link with label in trailingInline, got %+v", trailing)
	}

	// 5. Distinct ?page= targets on the same artboard are NOT collapsed together.
	pages := "页面 A：\nhttp://127.0.0.1:27319/artboard/AAA111?page=p1&key=k\n页面 B：\nhttp://127.0.0.1:27319/artboard/AAA111?page=p2&key=k\n"
	blocks, trailing = SplitArtideckReply(pages, true, st)
	if len(blocks) != 4 || blocks[1].Link == nil || blocks[3].Link == nil || blocks[1].Link.Page != "p1" || blocks[3].Link.Page != "p2" {
		t.Fatalf("expected distinct page targets to remain distinct cards, got %+v", blocks)
	}

	// 6. Indented code, mismatched fences, inline code spans, and image destinations must NOT become cards.
	codeOnly := "说明：\n    http://127.0.0.1:27319/artboard/INDENT1?key=k\n`http://127.0.0.1:27319/document/INLINE1?key=k` 与 ![预览](http://127.0.0.1:27319/artboard/IMG1?key=k)\n````\n```\nhttp://127.0.0.1:27319/artboard/FENCE1?key=k\n````"
	blocks, trailing = SplitArtideckReply(codeOnly, true, st)
	if len(blocks) != 1 || blocks[0].Link != nil || len(trailing) != 0 {
		t.Fatalf("code/image URLs must not become cards: blocks=%+v trailing=%+v", blocks, trailing)
	}

	// 7. Hero classification: visual kinds reserve hero, document/verify/preview/cloud stay compact.
	for _, kind := range []string{"artboard", "whiteboard", "slides", "report", "storyboard", "html"} {
		if !ArtideckCardShowsHero(kind, false) {
			t.Fatalf("expected %q to show hero", kind)
		}
		if ArtideckCardShowsHero(kind, true) {
			t.Fatalf("expected cloud %q to stay compact", kind)
		}
	}
	for _, kind := range []string{"document", "verify", "preview", "cloud"} {
		if ArtideckCardShowsHero(kind, false) {
			t.Fatalf("expected %q to stay compact", kind)
		}
	}
}

func TestPrefetchArtideckLinksStreamingSafetyAndExclusions(t *testing.T) {
	st := protocol.ArtideckStatus{HubPort: 27319, HubURLHost: "10.75.224.28"}

	// 1. Half-streamed bare URL at the tail without a terminator must NOT trigger premature lookup.
	halfStream := "画板地址：\nhttp://127.0.0.1:27319/artboard/3VZr"
	if got := PrefetchArtideckLinks(halfStream, false, st); len(got) != 0 {
		t.Fatalf("expected half-streamed tail ID to be skipped, got %+v", got)
	}

	// 2. Once '?' arrives (still streaming ?key=... without newline), the ID is complete and prefetches immediately.
	withQuery := "画板地址：\nhttp://127.0.0.1:27319/artboard/3VZr10mi5ZVmvEYYT4ABC?key=part"
	got := PrefetchArtideckLinks(withQuery, false, st)
	if len(got) != 1 || got[0].ArtifactID != "3VZr10mi5ZVmvEYYT4ABC" {
		t.Fatalf("expected prefetch as soon as ? terminates ID, got %+v", got)
	}

	// 3. Completed mid-sentence Markdown link prefetches while message is still streaming (!final).
	midStream := "请查看 [主画板](http://127.0.0.1:27319/artboard/MID123?key=k) 和 https://artideck.dev/a/CLOUD1 ，正在继续补充"
	got = PrefetchArtideckLinks(midStream, false, st)
	if len(got) != 1 || got[0].ArtifactID != "MID123" {
		t.Fatalf("expected mid-sentence local link only (cloud skipped), got %+v", got)
	}

	// 4. Code blocks, inline code, and image destinations must be ignored.
	ignored := "`http://127.0.0.1:27319/artboard/INL1?key=k` ![img](http://127.0.0.1:27319/artboard/IMG1?key=k)\n```\nhttp://127.0.0.1:27319/artboard/FENCE1?key=k\n```"
	if got := PrefetchArtideckLinks(ignored, true, st); len(got) != 0 {
		t.Fatalf("expected code/image URLs to be ignored, got %+v", got)
	}
}
