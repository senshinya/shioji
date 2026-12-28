package ui

import (
	"encoding/json"
	"fmt"
	"image"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
)

func holdMentionReceipt(t *testing.T, v *View) app.Update {
	t.Helper()
	select {
	case complete := <-v.Controller.Updates:
		return complete
	case <-time.After(8 * time.Second):
		t.Fatal("search did not complete")
		return nil
	}
}

func TestMentionReceiptKeepsScrolledCandidates(t *testing.T) {
	for _, token := range []string{"@rotate", "/"} {
		t.Run(token, func(t *testing.T) {
			v, ui := referenceComposer(t)
			root := v.Model.Snapshot.Workspaces[0].Folders[0]
			for i := 0; i < 15; i++ {
				path := filepath.Join(root, fmt.Sprintf("rotate-%02d.go", i))
				body := "package tree"
				if token == "/" {
					name := fmt.Sprintf("rotate-%02d", i)
					path = filepath.Join(root, ".agents", "skills", name, "SKILL.md")
					if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
						t.Fatal(err)
					}
					body = "---\nname: " + name + "\ndescription: Test rotation\n---\n\nRotate."
				}
				if err := os.WriteFile(path, []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
			}
			feedbackClick(t, ui, "消息输入")
			ui.Type(token)
			waitNative(t, ui, func() bool { return v.fileMention != nil && v.fileMention.phase == mentionShowing })
			state := v.fileMention
			if state.count() < 12 {
				t.Fatal("fixture needs a scrolling list", state.count())
			}
			v.searchMention(state)
			reply := holdMentionReceipt(t, v)
			v.Sync()
			ui.Advance(time.Second)
			panel, ok := ui.Find(state.title())
			if !ok {
				t.Fatal("missing menu")
			}
			var first string
			if token == "/" {
				first = "选择 Skill：" + state.skills[0].Name
			} else {
				first = "引用文件：" + state.results.Files[0].Path
			}
			start, _ := ui.Find(first)
			ui.Scroll(n.Point{X: panel.X + 70, Y: panel.Y + 60}, 0, 125)
			ui.Advance(time.Second) // Let the hover tooltip settle.
			scrolled, _ := ui.Find(first)
			if scrolled.Y >= start.Y-50 {
				t.Fatal("fixture did not scroll", start, scrolled)
			}
			pixels := ui.Image()
			area := image.Rect(int(panel.X+4), int(panel.Y+4), int(panel.X+panel.W-14), int(panel.Y+panel.H-4))
			saveNativeSkillImage(t, ui, fmt.Sprintf("%d-before.png", state.trigger))
			reply(v.Model)
			v.Sync()
			for frame := 0; frame < 14; frame++ {
				ui.Advance(16 * time.Millisecond)
				if frame == 0 {
					saveNativeSkillImage(t, ui, fmt.Sprintf("%d-receipt.png", state.trigger))
				}
				if got, _ := ui.Find(first); got != scrolled || !samePixelsIn(pixels, ui.Image(), area) {
					t.Fatalf("unchanged response disturbed the scroll or row pixels on frame %d: %v -> %v", frame, scrolled, got)
				}
			}
		})
	}
}

func TestMentionReceiptKeepsSessionAtAnchorAsFilesAppear(t *testing.T) {
	for _, cached := range []bool{false, true} {
		for _, reduced := range []bool{false, true} {
			t.Run(fmt.Sprintf("cached=%v/reduced=%v", cached, reduced), func(t *testing.T) {
				v, ui := referenceComposer(t)
				ui.SetPreferences(n.Preferences{ReduceMotion: reduced})
				ui.SetDark(reduced)
				ui.Advance(time.Second)
				m := v.Model
				m.Snapshot.Sessions = []domain.Session{{ID: "match", WorkspaceID: m.WorkspaceID, Title: "rotate session"}}
				feedbackClick(t, ui, "消息输入")
				ui.Type("@rot")
				reply := holdMentionReceipt(t, v)
				if cached {
					v.fileMention.results.Files = []domain.WorkspaceFile{{Root: m.Snapshot.Workspaces[0].Folders[0], Path: "rotate_test.go"}}
					v.Sync()
					ui.Frame()
					ui.Key(0, n.KeyDown)
				}
				ui.Advance(time.Second)
				const label = "引用同设备会话：rotate session"
				before, ok := ui.Find(label)
				if !ok {
					t.Fatal("session unavailable")
				}
				pixels := ui.Image()
				area := image.Rect(int(before.X+6), int(before.Y+3), int(before.X+before.W-16), int(before.Y+before.H-3))
				reply(m)
				v.Sync()
				for frame := 0; frame < 16; frame++ {
					ui.Advance(16 * time.Millisecond)
					got, ok := ui.Find(label)
					if !ok || math.Abs(float64(got.Y-before.Y)) > 1 || !samePixelsIn(pixels, ui.Image(), area) {
						t.Fatalf("session moved or flashed during refresh frame %d: %v -> %v", frame, before, got)
					}
				}
				if !ui.HasText("rotate.go") || v.fileMention.selected != len(v.fileMention.results.Files) {
					t.Fatal("missing fresh file matches or lost session selection")
				}
			})
		}
	}
}

func TestBranchSearchReceiptKeepsVisibleChoices(t *testing.T) {
	m := layoutModel()
	m.ConnectionEpoch = "git-epoch"
	v := New(m, app.NewController(""), "")
	ui := n.NewTester(v.View, 1100, 680)
	status := domain.GitStatus{Applicable: true, Branch: "main", Head: "abcdef", Branches: []string{"main"}}
	for i := range 20 {
		status.Branches = append(status.Branches, fmt.Sprintf("topic-%02d", i))
	}
	data, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	feedbackJob(t, v, "git.status").Apply(m, data, nil)
	v.Sync()
	ui.Advance(time.Second)
	feedbackClick(t, ui, "选择分支")
	refresh := feedbackJob(t, v, "git.status")
	ui.Advance(time.Second)
	feedbackClick(t, ui, "搜索分支")
	ui.Type("topic")
	ui.Advance(time.Second)
	ui.Key(0, n.KeyDown)
	ui.Advance(time.Second)
	before, ok := ui.Find("分支:topic-01")
	if !ok {
		t.Fatal("missing branch")
	}
	status.Branches = slices.Insert(status.Branches, 2, "topic-00-new")
	data, err = json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	refresh.Apply(m, data, nil)
	v.Sync()
	for i := range 16 {
		ui.Advance(16 * time.Millisecond)
		if got, ok := ui.Find("分支:topic-01"); !ok || got != before || !ui.Focused("搜索分支") {
			t.Fatalf("branch changed position or lost focus on frame %d: %v -> %v", i, before, got)
		}
	}
	ui.Type("-00-new")
	ui.Advance(time.Second)
	if _, ok := ui.Find("分支:topic-00-new"); !ok {
		t.Fatal("missing refreshed branch")
	}
}

func TestMentionReceiptUpdatesOnlyChangedFiles(t *testing.T) {
	v, ui := referenceComposer(t)
	root := v.Model.Snapshot.Workspaces[0].Folders[0]
	feedbackClick(t, ui, "消息输入")
	ui.Type("@rot")
	reply := holdMentionReceipt(t, v)
	state := v.fileMention
	state.results.Files = []domain.WorkspaceFile{{Root: root, Path: "rotate_test.go"}, {Root: root, Path: "rotation.go"}}
	v.Sync()
	ui.Advance(time.Second)
	const label = "引用文件：rotate_test.go"
	before, ok := ui.Find(label)
	if !ok {
		t.Fatal("cached row missing")
	}
	reply(v.Model)
	v.Sync()
	for i := range 14 {
		ui.Advance(16 * time.Millisecond)
		if got, ok := ui.Find(label); !ok || got != before || state.selected != 0 || ui.HasText("rotation.go") || !ui.HasText("rotate.go") {
			t.Fatalf("same-sized result moved a retained row or showed stale data on frame %d: %v -> %v", i, before, got)
		}
	}
	ui.Key(0, n.KeyEnter)
	waitNative(t, ui, func() bool { return len(v.Model.Attachments["home"]) == 1 })
	if got := v.Model.Attachments["home"][0].Attachment.Name; got != "rotate_test.go" {
		t.Fatal(got)
	}
}
