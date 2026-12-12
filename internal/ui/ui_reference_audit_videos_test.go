package ui

import (
	"fmt"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
)

// TestUIReferenceAuditMotionVideos renders deterministic 60fps native MyGo frame
// sequences (encoded at 15fps = exact 0.25x slow-motion) for:
// 1. Left & right sidebar expand/collapse, floating capsule rail morph, widen, and live drag resize.
// 2. Left sidebar status transitions triggering cross-section FLIP animations and unread-to-gray fading.
func TestUIReferenceAuditMotionVideos(t *testing.T) {
	outDir := os.Getenv("SHIOJI_AUDIT_VIDEOS_DIR")
	if outDir == "" {
		t.Skip("set SHIOJI_AUDIT_VIDEOS_DIR to render slow-motion verification frames")
	}

	writeFrame := func(dir string, idx int, tester *n.Tester) {
		f, err := os.Create(filepath.Join(dir, fmt.Sprintf("frame-%04d.png", idx)))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, tester.Image()); err != nil {
			f.Close()
			t.Fatal(err)
		}
		f.Close()
	}

	// Video 1: Left & Right sidebar collapse/expand, floating rail morph, widen, and live drag resize.
	t.Run("sidebars-motion", func(t *testing.T) {
		dir := filepath.Join(outDir, "sidebars-motion")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		now := time.Now()
		m, v := buildReferenceAuditFixture(now)
		m.Preferences.Appearance = "dark"
		tester := n.NewTester(macViewWithTrafficLights(v), 1280, 800)
		tester.SetDark(true)
		tester.SetScale(1)
		v.Sync()
		tester.Advance(500 * time.Millisecond)

		const fps = 60
		step := time.Second / fps
		totalFrames := 288 // 4.8s UI time -> 19.2s at 0.25x
		for frame := 0; frame < totalFrames; frame++ {
			switch frame {
			case 20: // 0.33s: collapse left sidebar
				v.toggleSidebarCollapsed()
				tester.Frame()
			case 52: // 0.87s: expand left sidebar
				v.toggleSidebarCollapsed()
				tester.Frame()
			case 118: // 1.97s: morph Floating Capsule Rail -> Expanded Unified Right Inspector
				v.selectUnifiedInspectorTab("s-unread-claude", "changes")
				m.Inspectors["s-unread-claude"] = true
				v.Sync()
				tester.Frame()
			case 150: // 2.50s: widen right inspector (⤢)
				v.inspectorWide = true
				v.Sync()
				tester.Frame()
			case 182: // 3.03s: restore default width (⤢)
				v.inspectorWide = false
				v.Sync()
				tester.Frame()
			case 248: // 4.13s: close right inspector -> morph back to Floating Capsule Rail
				m.Inspectors["s-unread-claude"] = false
				v.Sync()
				tester.Frame()
			}

			// Smooth live drag-resize on left sidebar: frames 76..108 (256 -> 340 -> 236 -> 256)
			if frame >= 76 && frame <= 108 {
				v.resizingSidebar = frame < 108
				p := float64(frame-76) / 32.0
				m.SidebarWidth = float32(256 + 84*math.Sin(2*math.Pi*p))
				v.Sync()
				tester.Frame()
			}
			// Smooth live drag-resize on right inspector: frames 208..238 (340 -> 470 -> 340)
			if frame >= 208 && frame <= 238 {
				v.resizingInspector = frame < 238
				p := float64(frame-208) / 30.0
				m.InspectorWidth = float32(340 + 130*math.Sin(math.Pi*p))
				v.Sync()
				tester.Frame()
			}

			tester.Advance(step)
			writeFrame(dir, frame, tester)
		}
	})

	// Video 2: Left sidebar session status transitions -> cross-section FLIP animation + unread-to-gray fade.
	t.Run("sidebar-status-transitions", func(t *testing.T) {
		dir := filepath.Join(outDir, "sidebar-status-transitions")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		now := time.Now()
		m, v := buildReferenceAuditFixture(now)
		m.Preferences.Appearance = "dark"
		tester := n.NewTester(macViewWithTrafficLights(v), 1280, 800)
		tester.SetDark(true)
		tester.SetScale(1)
		v.Sync()
		tester.Advance(500 * time.Millisecond)

		setSessionStatus := func(id string, status domain.ExecutionState, updated time.Time) {
			for i := range m.Snapshot.Sessions {
				if m.Snapshot.Sessions[i].ID == id {
					m.Snapshot.Sessions[i].Status = status
				}
			}
			if !updated.IsZero() {
				m.Snapshot.SessionInputTimes[id] = updated
			}
		}

		const fps = 60
		step := time.Second / fps
		totalFrames := 216 // 3.6s UI time -> 14.4s at 0.25x
		for frame := 0; frame < totalFrames; frame++ {
			switch frame {
			case 20: // 0.33s: expand "展开其余 1 项" in 待我处理
				v.sidebarNeedsExpanded = true
				v.Sync()
				tester.Frame()
			case 52: // 0.87s: resolve pending request on DeepSeek 成本压测 (待我处理 -> 进行中)
				delete(m.Details, "s-needs-2")
				setSessionStatus("s-needs-2", domain.ExecutionRunning, now.Add(-5*time.Second))
				v.Sync()
				tester.Frame()
			case 90: // 1.50s: complete MyGo 列表虚拟化回归 (进行中 -> 今天 unread colored Claude)
				setSessionStatus("s-work-1", domain.ExecutionCompleted, now.Add(-2*time.Second))
				m.CompletedReplies["s-work-1"] = app.CompletedReply{TurnID: "tw1", Unread: true}
				v.Sync()
				tester.Frame()
			case 128: // 2.13s: click unread MyGo 列表虚拟化回归 & AGY 附件同步校验 -> smooth fade to gray
				v.readCompletedReply("s-work-1")
				v.readCompletedReply("s-unread-agy")
				tester.Frame()
			case 162: // 2.70s: new pending approval arrives on 历史修改散沙退场优化 (昨天 -> 待我处理)
				setSessionStatus("s-read-codex", domain.ExecutionRunning, now)
				m.Details["s-read-codex"] = domain.SessionDetail{
					Session:  domain.Session{ID: "s-read-codex", WorkspaceID: "ws-mobile", Title: "历史修改散沙退场优化", HarnessID: "codex", Status: domain.ExecutionRunning},
					Requests: []domain.PendingRequest{{ID: "req-codex-new", SessionID: "s-read-codex", State: "pending"}},
				}
				v.Sync()
				tester.Frame()
			}
			tester.Advance(step)
			writeFrame(dir, frame, tester)
		}
	})
}
