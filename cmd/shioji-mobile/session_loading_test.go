//go:build ios || android

package main

import (
	"bytes"
	"math"
	"runtime"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"shioji/internal/app"
	"shioji/internal/domain"
)

func TestMobileSessionLoadingSurvivesRefresh(t *testing.T) {
	for _, mode := range []string{"entry", "empty", "opening", "pad"} {
		t.Run(mode, func(t *testing.T) {
			s := domain.Session{ID: "s", WorkspaceID: "w", Title: "会话", ThreadID: "thread", Status: domain.ExecutionCompleted}
			m := app.NewModel()
			m.SessionID, m.Connected = s.ID, true
			m.Snapshot = domain.Snapshot{DeviceID: "dev", Sessions: []domain.Session{s}, Workspaces: []domain.Workspace{{ID: "w", DeviceID: "dev", Name: "项目"}}}
			a := &mobileApp{mobileShared: newMobileShared(), model: m, history: make(map[string]*mobileTranscriptList)}
			opening := mode == "opening" || mode == "pad"
			if mode != "empty" {
				a.latestSessionEntry = s.ID
			}
			if opening {
				a.sessionOpening = &sessionListTarget{location: app.SessionLocation{DeviceID: "dev", WorkspaceID: "w", SessionID: s.ID}, title: s.Title}
				m.Connected = false
			}
			a.Sync()
			tt := ui.NewTester(func() {
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(mobilePalette.canvas)).Children(func() {
					if mode == "pad" {
						a.padRouteContent(ui.NewSignal(ui.Size{Width: 390, Height: 640}), padRouteSessions)
						return
					}
					if opening {
						a.conversation(nil, false)
						return
					}
					a.renderTranscript(nil, s, a.model.Details[s.ID], true, nil, nil, nil, ui.Element{}, firstSubmissionView{})
				})
			}, 390, 640)
			defer tt.Close()
			tt.Frame()
			tt.Advance(100 * time.Millisecond)
			if tt.HasText("正在读取会话") || tt.HasText("等待设备连接后读取会话") {
				t.Fatal("loading shown before delay")
			}
			m.HistoryReads[s.ID] = &app.HistoryRead{Pending: true}
			a.Sync()
			tt.Frame()
			tt.Advance(210 * time.Millisecond)
			if !tt.HasText("正在读取会话") && !tt.HasText("等待设备连接后读取会话") {
				t.Fatalf("refresh restarted the 320ms delay: %v", tt.Texts())
			}
			tt.Advance(180 * time.Millisecond)
			if opening {
				if !tt.HasText("等待设备连接后读取会话") {
					t.Fatalf("missing connection state: %v", tt.Texts())
				}
				a.sessionOpening = nil
				a.sessionLoadingTarget = s.ID
				m.Connected = true
			}
			var previousTrace []byte
			for frame := range 36 {
				if frame%12 == 0 {
					m.HistoryReads[s.ID].Pending = !m.HistoryReads[s.ID].Pending
					s.Title += "。"
					m.Snapshot.Sessions[0] = s
					a.Sync()
				}
				tt.Frame()
				caption, ok := tt.Find("正在读取会话")
				if !ok {
					t.Fatalf("frame %d: loading disappeared: %v", frame, tt.Texts())
				}
				img := tt.Image()
				// The curve sits above the caption and the skeleton below it.
				// Check rendered contrast, including the first frame of each refresh.
				contrast := func(top, bottom int) int {
					total := 0
					for y := top; y < bottom; y++ {
						bg := int(img.RGBAAt(1, y).G)
						for x := 45; x < 345; x++ {
							delta := int(img.RGBAAt(x, y).G) - bg
							total += max(delta, -delta)
						}
					}
					return total
				}
				top, bottom := int(caption.Y)-138, int(caption.Y)-3
				if contrast(top, bottom) < 1000 || contrast(int(caption.Y+caption.H)+8, int(caption.Y+caption.H)+97) < 1000 {
					t.Fatalf("frame %d: curve or skeleton went blank at %v", frame, caption)
				}
				// Two 16ms tester steps span a full 60Hz paint interval even
				// when the standalone host does not report a display rate.
				if frame%2 == 0 {
					trace := img.Pix[img.PixOffset(0, top):img.PixOffset(0, bottom)]
					if bytes.Equal(trace, previousTrace) {
						t.Fatalf("frame %d: curve stopped moving", frame)
					}
					previousTrace = trace
				}
			}
			m.HistoryReads[s.ID] = &app.HistoryRead{Error: "offline"}
			a.Sync()
			tt.Frame()
			if !tt.HasText("无法读取会话历史") {
				t.Fatalf("missing error: %v", tt.Texts())
			}
			m.Details[s.ID] = domain.SessionDetail{Session: s, HistoryLoaded: true, History: &domain.HistoryWindow{First: 1, Last: 1}, Items: []domain.Item{{ID: "m", Order: 1, Kind: "assistant", Text: "最新记录", Final: true}}}
			delete(m.HistoryReads, s.ID)
			a.Sync()
			tt.Frame()
			tt.Advance(300 * time.Millisecond)
			if !tt.HasText("最新记录") || tt.HasText("正在读取会话") || tt.HasText("无法读取会话历史") {
				t.Fatalf("wrong final content: %v", tt.Texts())
			}
		})
	}
}

func TestMobileLoadingCaptionTransition(t *testing.T) {
	for _, reduced := range []bool{false, true} {
		var reading *ui.Signal[bool]
		const waiting = "等待设备连接后读取会话"
		const active = "正在读取会话"
		tt := ui.NewTesterWith(func() {
			reading = ui.NewSignal(false)
			ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(mobilePalette.canvas)).Children(func() {
				mobileSessionLoadingPanel(false, func() mobileLoadingStatus {
					if reading.Get() {
						return mobileLoadingStatus{caption: active, reading: true}
					}
					return mobileLoadingStatus{caption: waiting}
				})
			})
		}, 390, 640, ui.TesterOptions{ReduceMotion: reduced})
		tt.Advance(250 * time.Millisecond)
		tt.Advance(250 * time.Millisecond)
		box, ok := tt.Find(waiting)
		if !ok {
			t.Fatal("missing initial caption")
		}
		// Only the longer caption paints in the outer part of the line.
		ink := func() int {
			im := tt.Image()
			n := 0
			for y := int(box.Y); y < int(box.Y+box.H); y++ {
				bg := int(im.RGBAAt(1, y).G)
				for x := int(box.X); x < int(box.X+box.W/6); x++ {
					d := int(im.RGBAAt(x, y).G) - bg
					n += max(d, -d)
				}
			}
			return n
		}
		full := ink()
		// Standalone Android tests lack the Java Paint host. Check layout
		// there as well, and the actual crossfade in the hosted renderer.
		checkInk := runtime.GOOS != "android" || full > 0
		if checkInk && full == 0 {
			t.Fatal("missing waiting caption ink")
		}
		for _, toReading := range []bool{true, false} {
			want, wantInk := waiting, full
			if toReading {
				want, wantInk = active, 0
			}
			reading.Set(toReading)
			tt.Frame()
			tt.Advance(60 * time.Millisecond)
			r, ok := tt.Find(want)
			if !ok || math.Abs(float64(r.X+r.W/2-195)) > 1 || r.Y != box.Y {
				t.Errorf("caption %q missing or shifted: %v -> %v", want, box, r)
			}
			mid := ink()
			tt.Advance(220 * time.Millisecond)
			end := ink()
			transitioned := mid > 0 && mid < full
			if checkInk && (end != wantInk || reduced && mid != end || !reduced && !transitioned) {
				t.Errorf("reading=%t reduced=%t: waiting caption ink full=%d mid=%d end=%d", toReading, reduced, full, mid, end)
			}
		}
		tt.Close()
	}
}
