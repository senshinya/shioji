package ui

import (
	"image"
	"image/png"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

func chooseFileAction(t *testing.T, ui *n.Tester, label string) {
	t.Helper()
	waitNative(t, ui, func() bool { return ui.HasText(label) })
	ui.Advance(250 * time.Millisecond)
	if len(ui.OpenedURLs()) > 0 {
		t.Fatal("file opened before confirmation")
	}
	if err := ui.Click(label); err != nil {
		t.Fatal(err, ui.Texts())
	}
}

func TestFileOpenChoiceCancelAndConfirm(t *testing.T) {
	v, ui, root := markdownWorkerPreview(t, "# report")
	ui.Click("关闭附件预览")
	ui.Advance(time.Second)
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp(home, ".shioji-file-choice-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	session := v.Model.Details[v.Model.SessionID].Session
	for _, tc := range []struct {
		name, dir        string
		outside, preview bool
	}{
		{"report.md", dir, true, true}, {"report.pdf", root, false, false}, {"timings.json", root, false, true},
	} {
		name := filepath.Join(tc.dir, tc.name)
		if err = os.WriteFile(name, []byte("test"), 0600); err != nil {
			t.Fatal(err)
		}
		v.startFileLink(session, name)
		waitNative(t, ui, func() bool { return ui.HasText(systemFileLabel) })
		ui.Advance(time.Second)
		if ui.HasText(previewFileLabel) != tc.preview || ui.HasText(outsideFileWarning) != tc.outside || len(ui.OpenedURLs()) != 0 || v.attachmentPreview.visible() {
			t.Fatal(tc.name, ui.Texts())
		}
		if paths, _ := filepath.Glob(filepath.Join(v.linkedFileDirectory(), "*", tc.name)); len(paths) != 0 {
			t.Fatal("downloaded before confirmation", paths)
		}
		saveNativeSkillImage(t, ui, "choice-"+tc.name+".png")
		if err = ui.Click("取消"); err != nil {
			t.Fatal(err)
		}
		ui.Advance(time.Second)
		if v.fileLink != nil || len(ui.OpenedURLs()) != 0 {
			t.Fatal("cancel opened file")
		}
	}
	path := filepath.Join(dir, "report.md")
	v.startFileLink(session, path)
	chooseFileAction(t, ui, previewFileLabel)
	waitNative(t, ui, func() bool { return v.attachmentPreview.visible() && v.attachmentPreview.SourcePath == path })
	ui.Advance(time.Second)
	ui.Click("关闭附件预览")
	ui.Advance(time.Second)
	v.startFileLink(session, path)
	waitNative(t, ui, func() bool { return ui.HasText(outsideFileWarning) })
	chooseFileAction(t, ui, systemFileLabel)
	waitNative(t, ui, func() bool { return len(ui.OpenedURLs()) == 1 })
}

func TestFileOpenChoiceRemote(t *testing.T) {
	m := layoutModel()
	v := New(m, nil, "")
	s := m.Details["s"].Session
	m.LocalDeviceID = "mac"
	m.Snapshot.Workspaces[0].DeviceID = "linux"
	m.Connections = []app.DeviceConnection{{ID: "remote", DeviceID: "linux", Name: "dev-linux"}}
	path := "/home/dev/exports/很长的报告目录/2026/Results/冷启动性能报告.pdf"
	v.fileLink = &fileLinkState{session: s.ID, workspace: s.WorkspaceID, epoch: m.ConnectionEpoch, path: path, connection: "remote", choice: &protocol.FileChoice{Resource: domain.FileResource{Path: path, Name: filepath.Base(path), MIME: "application/pdf", Size: 100}, Challenge: "test"}}
	ui := n.NewTester(func() { v.fileLinkDialog(applyAppearance(app.ClientPreferences{})) }, 480, 320)
	ui.SetDark(true)
	v.Sync()
	ui.Advance(time.Second)
	saveNativeSkillImage(t, ui, "choice-remote.png")
	if !ui.HasText("打开时，文件会下载到这台 Mac。") || ui.HasText(previewFileLabel) || !ui.HasText(systemFileLabel) {
		t.Fatal(ui.Texts())
	}
	ui.Key(0, n.KeyEscape)
	ui.Advance(time.Second)
	if v.fileLink != nil {
		t.Fatal("escape did not close chooser")
	}
}

func TestOutsideImageClickDoesNotAuthorizeBackgroundLoads(t *testing.T) {
	v, ui, _ := markdownWorkerPreview(t, "# 图片")
	ui.Click("关闭附件预览")
	ui.Advance(time.Second)
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp(home, ".shioji-file-image-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "demo.png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	err = png.Encode(f, image.NewRGBA(image.Rect(0, 0, 16, 16)))
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	d := v.Model.Details[v.Model.SessionID]
	d.Items = []domain.Item{{ID: "outside", Kind: "assistant", Text: "![报告截图](" + path + ")", Final: true}}
	v.Model.Details[v.Model.SessionID] = d
	v.Sync()
	waitNative(t, ui, func() bool { return ui.HasText("图片加载失败") })
	if v.fileLink != nil {
		t.Fatal("thumbnail prompted for access automatically")
	}
	ui.Advance(time.Second)
	if err = ui.Click("预览图片：报告截图"); err != nil {
		t.Fatal(err)
	}
	waitNative(t, ui, func() bool { return ui.HasText(outsideFileWarning) })
	chooseFileAction(t, ui, previewFileLabel)
	waitNative(t, ui, func() bool { return v.attachmentPreview.visible() && v.attachmentPreview.SourcePath == path })
	if v.markdownImages.entries[path].thumbnail.Image != nil {
		t.Fatal("choice authorized background thumbnail")
	}
}

func TestFileOpenChoiceSnapshotToSystem(t *testing.T) {
	v, ui, _ := markdownWorkerPreview(t, "# 文件")
	ui.Click("关闭附件预览")
	ui.Advance(time.Second)
	a, err := v.staging().Save("report.md", []byte("snapshot"))
	if err != nil {
		t.Fatal(err)
	}
	v.chooseSnapshot(a, func() { t.Fatal("preview selected instead of system") })
	chooseFileAction(t, ui, systemFileLabel)
	waitNative(t, ui, func() bool { return len(ui.OpenedURLs()) == 1 })
	u, err := url.Parse(ui.OpenedURLs()[0])
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(u.Path)
	if err != nil || string(data) != "snapshot" || filepath.Base(u.Path) != a.Name {
		t.Fatal("wrong system file", err)
	}
}
