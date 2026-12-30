package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func TestFileTransferDialogKeepsHTMLChoiceMounted(t *testing.T) {
	for _, slow := range []bool{false, true} {
		name := "fast"
		if slow {
			name = "slow"
		}
		t.Run(name, func(t *testing.T) {
			a := &mobileApp{mobileShared: newMobileShared(), model: app.NewModel()}
			tester := ui.NewTester(func() { a.fileTransferDialog(nil) }, 390, 844)
			defer tester.Close()
			tester.Frame()
			cancelled := 0
			transfer := &mobileFileTransfer{
				root: a, name: "report.html", current: func() bool { return true },
				cancel: func() { cancelled++ }, off: func() {},
			}
			refresh := func() { a.bump(a.signals().overlayRev); tester.Frame() }
			a.filePreviewTransfer = transfer
			refresh()
			tester.Advance(55 * time.Millisecond)
			if tester.HasText("正在连接所属设备") {
				t.Error("flashed progress before inspection could finish")
			}
			if slow {
				tester.Advance(500 * time.Millisecond)
				if !tester.HasText("正在连接所属设备") {
					t.Fatal("slow inspection never showed progress")
				}
			}
			builds := 0
			transfer.choice = func() {
				builds++
				choice := protocol.FileChoice{Resource: domain.FileResource{Path: "/work/report.html", Name: transfer.name, Size: 1234}}
				mobileFileChoices("Mac mini", choice, app.FileLinkPosition{}, func(bool) {}, func() {}, transfer.dismiss)
			}
			refresh()
			tester.Advance(500 * time.Millisecond)
			for range 5 {
				refresh()
				tester.Advance(90 * time.Millisecond)
				if !tester.HasText("查看 HTML 源码") || !tester.HasText("通过系统应用打开") {
					t.Fatalf("missing file choices: %v", tester.Texts())
				}
			}
			if builds != 1 {
				t.Errorf("unrelated overlay changes mounted the HTML choices %d times", builds)
			}
			if err := tester.Click("取消"); err != nil {
				t.Fatal(err)
			}
			tester.Advance(time.Second)
			if cancelled != 1 || a.filePreviewTransfer != nil || tester.HasText("查看 HTML 源码") {
				t.Fatalf("dismiss failed: cancelled=%d %v", cancelled, tester.Texts())
			}
		})
	}
}

func TestFileTransferDialogCancelsPendingProgressAndTracksDownloads(t *testing.T) {
	a := &mobileApp{mobileShared: newMobileShared(), model: app.NewModel()}
	tester := ui.NewTester(func() { a.fileTransferDialog(nil) }, 390, 844)
	defer tester.Close()
	tester.Frame()
	start := func() *mobileFileTransfer {
		transfer := &mobileFileTransfer{
			root: a, name: "report.html", current: func() bool { return true },
			cancel: func() {}, off: func() {},
		}
		a.filePreviewTransfer = transfer
		a.bump(a.signals().overlayRev)
		tester.Frame()
		return transfer
	}
	first := start()
	first.dismiss()
	tester.Advance(time.Second)
	if _, ok := tester.AccessNamed("打开文件"); ok {
		t.Fatal("a cancelled file opened a stale dialog")
	}
	stale := start()
	stale.current = func() bool { return false }
	tester.Advance(time.Second)
	if a.filePreviewTransfer != nil || tester.HasText("正在连接所属设备") {
		t.Fatal("a transfer outlived its source session")
	}
	second := start()
	second.total.Store(1024)
	second.done.Store(256)
	tester.Advance(time.Second)
	for _, done := range []int64{256, 512} {
		second.done.Store(done)
		tester.Advance(200 * time.Millisecond)
		if !tester.HasText("已下载 " + transferSize(done) + " / " + transferSize(1024)) {
			t.Fatalf("missing download progress: %v", tester.Texts())
		}
	}
	second.problem = "无法读取文件"
	second.retry = second.dismiss
	a.bump(a.signals().overlayRev)
	tester.Advance(time.Second)
	if !tester.HasText(second.problem) || tester.HasText("已下载") {
		t.Fatalf("expected the error to replace progress: %v", tester.Texts())
	}
	if err := tester.Click("重试"); err != nil {
		t.Fatal(err)
	}
	tester.Advance(time.Second)
	if a.filePreviewTransfer != nil {
		t.Fatal("retry did not release the previous transfer")
	}
}
