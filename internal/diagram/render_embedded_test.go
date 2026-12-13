//go:build darwin || android

package diagram

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestEmbeddedDiagramsDrawWithNativeSVG(t *testing.T) {
	for _, sample := range []struct{ name, text, label string }{
		{"flowchart", "flowchart LR\n A[\"中文第一行<br>English\"] --> B[\"<b>粗体</b>\"]", "中文第一行"},
		{"sequence", "sequenceDiagram\n participant A as 手机\n participant B as Worker\n A->>B: 查询回执\n B-->>A: <b>已接纳</b>", "已接纳"},
		{"class", "classDiagram\n class Device {\n +String name\n +connect()\n }\n Device --> Workspace", "Device"},
		{"state", "stateDiagram-v2\n [*] --> Still\n Still --> [*]", "Still"},
		{"entity", "erDiagram\n CUSTOMER ||--o{ ORDER : places", "CUSTOMER"},
		{"gantt", "gantt\n title Release\n dateFormat YYYY-MM-DD\n Ship :t1, 2026-11-20, 1d", "Ship"},
		{"pie", "pie\n title Animals\n \"Dog\" : 30\n \"Cat\" : 20", "Animals"},
		{"mindmap", "mindmap\n root((hello))\n  branch\n   leaf", "hello"},
		{"gitgraph", "gitGraph\n commit id: \"init\"\n branch feat\n commit id: \"jsc\"\n checkout main\n merge feat", "feat"},
		{"quadrant", "quadrantChart\n title 优先级矩阵\n x-axis 低成本 --> 高成本\n y-axis 低收益 --> 高收益\n JSC: [0.25, 0.90]", "JSC"},
		{"xychart", "xychart-beta\n title \"体积对比\"\n x-axis [\"基线\", \"JSC\"]\n y-axis \"MB\" 0 --> 60\n bar [52, 40]", "JSC"},
		{"kanban", "kanban\n todo[待办]\n  a[切到 JSC]\n done[完成]\n  b[移除 Goja]", "移除 Goja"},
		{"architecture", "architecture-beta\n group net[Tailnet]\n service app(server)[iPhone] in net\n service worker(database)[Worker] in net\n app:R -- L:worker", "Worker"},
		{"nestedSubgraph", "flowchart TB\n subgraph Outer[\"Outer\"]\n  A[\"A\"]\n  subgraph Middle[\"Middle\"]\n   subgraph Inner[\"Inner\"]\n    B[\"B\"]\n   end\n  end\n end\n X[\"Outside\"] --> B\n A --> Inner", "Inner"},
	} {
		t.Run(sample.name, func(t *testing.T) {
			for _, dark := range []bool{false, true} {
				data, err := RenderEmbedded(context.Background(), Request{Source: sample.text, Dark: dark})
				if err != nil {
					t.Fatal(err)
				}
				if text := string(data); !strings.Contains(text, sample.label) || strings.Contains(text, "var(") {
					t.Fatal("lost graph labels or theme resolution")
				}
				graph, err := ui.ParseSVG(data)
				if err != nil {
					t.Fatal(err)
				}
				if missing := graph.Unsupported(); len(missing) != 0 {
					t.Fatalf("MyGo cannot draw this SVG: %v", missing)
				}
				if width, height := graph.Size(); width <= 0 || height <= 0 {
					t.Fatalf("empty diagram: %f by %f", width, height)
				}
			}
		})
	}
}

func TestEmbeddedDiagramsConcurrent(t *testing.T) {
	samples := []string{
		"flowchart LR\n A[设备] --> B[工作区] --> C[会话]",
		"sequenceDiagram\n A->>B: 请求\n B-->>A: 回执",
		"pie\n \"A\" : 60\n \"B\" : 40",
		"stateDiagram-v2\n [*] --> Idle\n Idle --> Running",
	}
	var wg sync.WaitGroup
	errs := make(chan error, len(samples)*4)
	for g := range 4 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range 4 {
				src := samples[(id+i)%len(samples)]
				data, err := RenderEmbedded(context.Background(), Request{Source: src, Dark: i%2 == 1})
				if err != nil {
					errs <- fmt.Errorf("goroutine %d iter %d: %w", id, i, err)
					return
				}
				if graph, err := ui.ParseSVG(data); err != nil || len(graph.Unsupported()) != 0 {
					errs <- fmt.Errorf("goroutine %d iter %d: parse/unsupported failed: %v", id, i, err)
					return
				}
			}
		}(g)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}

func TestEmbeddedDiagramsRejectInvalidSourceAndHonorCancellation(t *testing.T) {
	for _, source := range []string{"", "flowchart LR\n A -->", strings.Repeat("x", MaxSource+1)} {
		if _, err := RenderEmbedded(context.Background(), Request{Source: source}); err == nil {
			t.Fatal("invalid Mermaid source was accepted")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := RenderEmbedded(ctx, Request{Source: "flowchart LR\n A --> B"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v after cancellation", err)
	}

	var b strings.Builder
	b.WriteString("flowchart TD\n")
	for i := range 220 {
		fmt.Fprintf(&b, "N%d[\"节点 Node %d\"] --> N%d[\"节点 Node %d\"]\n", i, i, i+1, i+1)
	}
	deadlineCtx, stop := context.WithTimeout(context.Background(), 1*time.Millisecond)
	defer stop()
	_, err = RenderEmbedded(deadlineCtx, Request{Source: b.String()})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v after mid-render deadline", err)
	}
}
