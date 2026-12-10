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

	// 4. Standalone markdown link `[查看画板](url)` promotes in-place; mid-sentence link goes to trailingInline.
	mixed := "已整理好：\n[打开整合画板](http://127.0.0.1:27319/artboard/AAA111?key=k)\n另外细节写在 [规格文档](http://127.0.0.1:27319/document/BBB222?key=k) 第 2 节。"
	blocks, trailing = SplitArtideckReply(mixed, true, st)
	if len(blocks) != 3 || blocks[1].Link == nil || blocks[1].Link.ArtifactID != "AAA111" {
		t.Fatalf("expected standalone markdown link promoted in-place, got %+v", blocks)
	}
	if len(trailing) != 1 || trailing[0].ArtifactID != "BBB222" {
		t.Fatalf("expected mid-sentence link in trailingInline, got %+v", trailing)
	}
}
