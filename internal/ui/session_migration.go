package ui

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
)

type sessionMigrationModalState struct {
	Session             domain.Session
	SourceConnection    string
	SelectedWorkspaceID string
	ArchiveSource       bool
	Busy                bool
	progressMu          sync.Mutex
	Progress            string
	Error               string
}

func (m *sessionMigrationModalState) setProgress(msg string) {
	m.progressMu.Lock()
	m.Progress = msg
	m.progressMu.Unlock()
}

func (m *sessionMigrationModalState) progress() string {
	m.progressMu.Lock()
	msg := m.Progress
	m.progressMu.Unlock()
	return msg
}

func (v *View) canMigrateSession(s domain.Session) bool {
	if s.ID == "" || s.Archived {
		return false
	}
	if !s.Status.CanSubmit() || s.Status == domain.ExecutionUnknown || s.ExecutionGuard != "" {
		return false
	}
	key := v.Model.WorkspaceConnection(s.WorkspaceID)
	if !v.canManage(key) {
		return false
	}
	if v.deviceState(key).WorkerMinor < protocol.SessionMigrationMinor {
		return false
	}
	if detail, ok := v.Model.Details[s.ID]; ok {
		for _, r := range detail.Requests {
			if r.State == "pending" || r.State == "submitting" {
				return false
			}
		}
		for _, w := range detail.Works {
			if !w.Retired && (w.State == "running" || w.State == "starting" || w.State == "waiting" || w.State == "unknown") {
				return false
			}
		}
	}
	return true
}

func (v *View) openSessionMigrationDialog(s domain.Session) {
	if !v.canMigrateSession(s) {
		v.reportFeedback(app.Feedback{
			ID:        "session-migrate-blocked:" + s.ID,
			Title:     "当前会话无法迁移",
			Body:      "仅空闲、无待处理请求与后台任务的会话可迁移到其他工作区",
			Kind:      app.FeedbackInformation,
			Ephemeral: true,
		})
		v.Sync()
		return
	}
	srcConn := v.Model.WorkspaceConnection(s.WorkspaceID)
	v.migrationModal = &sessionMigrationModalState{
		Session:          s,
		SourceConnection: srcConn,
		ArchiveSource:    true,
	}
	v.bump(v.signals().overlayRev)
}

func (v *View) executeSessionMigration(modal *sessionMigrationModalState) {
	if modal == nil || modal.Busy || modal.SelectedWorkspaceID == "" || v.Controller == nil {
		return
	}
	targetWSID := modal.SelectedWorkspaceID
	dstConn := v.Model.WorkspaceConnection(targetWSID)
	if dstConn == "" {
		modal.Error = "目标工作区所属设备不可用"
		v.bump(v.signals().overlayRev)
		return
	}
	sameDevice := dstConn == modal.SourceConnection
	srcTarget, err := v.Model.AttachmentTarget(v.ControllerDirectory(), modal.Session.WorkspaceID)
	if err != nil {
		modal.Error = err.Error()
		v.bump(v.signals().overlayRev)
		return
	}
	dstTarget, err := v.Model.AttachmentTarget(v.ControllerDirectory(), targetWSID)
	if err != nil {
		modal.Error = err.Error()
		v.bump(v.signals().overlayRev)
		return
	}

	modal.Busy = true
	modal.Error = ""
	if sameDevice {
		modal.setProgress("正在原地迁移会话并同步附件…")
	} else {
		modal.setProgress("正在跨设备导出与交接会话…")
	}
	v.bump(v.signals().overlayRev)

	sess := modal.Session
	archiveSource := !sameDevice && modal.ArchiveSource
	v.Controller.AttachmentTask(func() app.Update {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if sameDevice {
			migrated, mErr := srcTarget.MigrateSession(ctx, sess.ID, targetWSID, sess.Revision)
			return func(m *app.Model) {
				if v.migrationModal != modal {
					return
				}
				modal.Busy = false
				if mErr != nil {
					modal.Error = mErr.Error()
					modal.setProgress("")
					v.bump(v.signals().overlayRev)
					return
				}
				v.migrationModal = nil
				v.navigateSession(migrated.ID, migrated.WorkspaceID)
				v.Sync()
			}
		}

		imported, _, tErr := app.TransferCrossDeviceSession(ctx, srcTarget, dstTarget, sess.ID, func(msg string) {
			modal.setProgress(msg)
			v.post(func() { v.bump(v.signals().overlayRev) })
		})
		return func(m *app.Model) {
			if v.migrationModal != modal {
				return
			}
			modal.Busy = false
			if tErr != nil {
				modal.Error = tErr.Error()
				modal.setProgress("")
				v.bump(v.signals().overlayRev)
				return
			}
			// Only archive source session AFTER target worker confirmed import.
			if archiveSource {
				v.sessionChange("session.archive", sess, "")
			}
			v.migrationModal = nil
			v.navigateSession(imported.ID, imported.WorkspaceID)
			v.Sync()
		}
	})
}

var (
	migrationOnlineBadgeText = style.LightDark(style.Hex("#16a34a"), style.Hex("#4ade80"))
	migrationOnlineBadgeBg   = style.LightDark(style.RGBA(22, 163, 74, .10), style.RGBA(74, 222, 128, .12))
)

func (v *View) sessionMigrationDialog(t *n.Theme) {
	c := n.Current()
	open := n.NewSignal(v.migrationModal != nil)
	n.Watch(v.signals().overlayRev.Get, func(_, _ uint64) {
		open.Set(v.migrationModal != nil)
	})
	n.Watch(open.Get, func(isOpen, wasOpen bool) {
		if wasOpen && !isOpen && v.migrationModal != nil && !v.migrationModal.Busy {
			v.migrationModal = nil
			v.bump(v.signals().overlayRev)
		}
	})
	trackPopupOpen(open)
	n.DialogBase(open, func(backdrop, panel n.Element) {
		size := c.Size()
		backdrop.Style(
			style.Background(style.RGBA(0, 0, 0, dialogBackdropOpacity)),
			fadeStyle(180*time.Millisecond),
		)
		dialogSurface(panel, t).Key("session-migration-dialog").Style(
			style.Width(func() style.Length { return style.Px(min(488, max(0, size.Get().Width-2*compactDialogWindowInset))) }),
			style.MaxHeight(func() style.Length { return style.Px(min(580, max(0, size.Get().Height-2*compactDialogWindowInset))) }),
			style.Padding(18, 20),
			style.Overflow(style.Clip),
			popupMotionStyle(),
		).Label("迁移会话到其他工作区").Children(func() {
			heightFrame := n.Column().Key("mig-height-frame").Style(style.Width(style.Fill), style.Overflow(style.Clip))
			animatedContentHeight(heightFrame, func() bool { return true }, 180*time.Millisecond, func() {
				n.Column().Key("mig-body-stack").Style(style.Width(style.Fill), style.Gap(12)).Children(func() {
					n.Dynamic(func() {
						_ = v.signals().overlayRev.Get()
						modal := v.migrationModal
						if modal == nil {
							return
						}
				var sameDeviceWS, crossDeviceWS []domain.Workspace
				for _, ws := range v.Model.NavigationWorkspaces() {
					if ws.Archived || ws.ID == modal.Session.WorkspaceID || len(ws.Folders) == 0 {
						continue
					}
					conn := v.Model.WorkspaceConnection(ws.ID)
					if !v.canManage(conn) {
						continue
					}
					if conn == modal.SourceConnection {
						sameDeviceWS = append(sameDeviceWS, ws)
					} else if v.deviceState(conn).WorkerMinor >= protocol.SessionMigrationMinor {
						crossDeviceWS = append(crossDeviceWS, ws)
					}
				}
				isCrossDevice := modal.SelectedWorkspaceID != "" && v.Model.WorkspaceConnection(modal.SelectedWorkspaceID) != modal.SourceConnection
				srcDevName := v.deviceDisplayName(modal.SourceConnection)

				n.Column().Key("mig-head-col").Style(style.Width(style.Fill), style.Gap(3)).Children(func() {
					n.Row().Key("mig-head").Style(style.Width(style.Fill), style.Align(style.Center)).Children(func() {
						n.Text("迁移会话到其他工作区").Style(style.FontSize(14.5), style.FontWeight(600), style.TextColor(style.Palette.Text))
						n.Spacer().Style(style.Grow(1))
						iconButton(closeIcon, "关闭迁移窗口").Style(style.Width(24), style.Height(24)).Disabled(modal.Busy).OnClick(func() {
							v.migrationModal = nil
							v.bump(v.signals().overlayRev)
						})
					})
					n.Text("支持同设备原地迁移，也支持将历史上下文与草稿交接至其他设备的工作区。").Style(style.FontSize(12), style.FixedLineHeight(17), style.TextColor(style.Palette.TextMuted))
				})

				n.ScrollView().Key("mig-list-scroll").Style(style.Width(style.Fill), style.MaxHeight(284)).Children(func() {
					n.Column().Key("mig-list").Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
						if len(sameDeviceWS) == 0 && len(crossDeviceWS) == 0 {
							n.Text("暂无可迁移的其他在线工作区").Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
						}
						if len(sameDeviceWS) > 0 {
							n.Textf("当前设备 · %s（原地迁移，保留原会话 ID）", srcDevName).Style(style.FontSize(11.5), style.FontWeight(500), style.TextColor(style.Palette.TextMuted))
							for _, ws := range sameDeviceWS {
								v.migrationWorkspaceRow(t, modal, ws, "")
							}
						}
						if len(crossDeviceWS) > 0 {
							caption := n.Text("其他已连接设备（跨设备上下文交接）").Style(style.FontSize(11.5), style.FontWeight(500), style.TextColor(style.Palette.TextMuted))
							if len(sameDeviceWS) > 0 {
								caption.Style(style.Margin(4, 0, 0, 0))
							}
							for _, ws := range crossDeviceWS {
								devName := v.deviceDisplayName(v.Model.WorkspaceConnection(ws.ID))
								v.migrationWorkspaceRow(t, modal, ws, devName)
							}
						}
					})
				})

				if modal.SelectedWorkspaceID != "" {
					guardText := fmt.Sprintf("同设备原地迁移：变更所属工作区与执行目录，原会话 ID、历史与草稿完整保留；下一轮由 %s Worker 校验目录权限。", srcDevName)
					if isCrossDevice {
						dstDevName := v.deviceDisplayName(v.Model.WorkspaceConnection(modal.SelectedWorkspaceID))
						guardText = fmt.Sprintf("跨设备交接迁移：在 %s 目标工作区创建承接会话并导入标准化历史、引用与附件，首轮发送前校验目标目录与运行环境。", dstDevName)
					}
					n.Column().Key("mig-guard").Style(
						style.Width(style.Fill),
						style.Padding(9, 12),
						style.Radius(8),
						style.Background(style.Palette.Surface),
						style.BorderWidth(1),
						style.BorderColor(style.Palette.Border),
						style.Overflow(style.Clip),
						disclosureStyle(180*time.Millisecond),
					).Children(func() {
						n.Text(guardText).Style(style.FontSize(11.5), style.FixedLineHeight(17), style.TextColor(style.Palette.TextMuted))
					})
				}

				if isCrossDevice {
					chk := control(6).Style(
						style.Width(style.Fill),
						style.Height(28),
						style.Padding(0, 4, 0, 4),
						style.Radius(6),
						style.Gap(8),
						style.Align(style.Center),
						style.Justify(style.Start),
						style.Overflow(style.Clip),
						disclosureStyle(180*time.Millisecond),
					).Disabled(modal.Busy).Label("交接完成后自动归档源会话")
					chk.Children(func() {
						boxBg := style.Palette.Background
						boxBorder := style.Palette.Border
						if modal.ArchiveSource {
							boxBg = style.Palette.Text
							boxBorder = style.Palette.Text
						}
						n.Row().Key("chk-box").Style(style.Width(14), style.Height(14), style.Radius(3), style.Background(boxBg), style.BorderWidth(1), style.BorderColor(boxBorder), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
							if modal.ArchiveSource {
								n.Text("✓").Style(style.FontSize(10), style.FontWeight(700), style.TextColor(style.Palette.Background))
							}
						})
						n.Textf("交接完成后自动归档源设备（%s）上的原会话", srcDevName).Style(style.FontSize(12), style.TextColor(style.Palette.Text))
					})
					chk.OnClick(func() {
						modal.ArchiveSource = !modal.ArchiveSource
						v.bump(v.signals().overlayRev)
					})
				}

				if progress := modal.progress(); progress != "" {
					n.Text(progress).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
				}
				if modal.Error != "" {
					n.Text(modal.Error).Style(style.FontSize(12), style.TextColor(style.Palette.Danger))
				}

				n.Row().Key("mig-foot").Style(style.Width(style.Fill), style.Gap(8), style.Justify(style.End)).Children(func() {
					ghost("取消").Style(style.Height(30), style.Padding(0, 14), style.FontSize(12), style.Justify(style.Center)).Disabled(modal.Busy).OnClick(func() {
						v.migrationModal = nil
						v.bump(v.signals().overlayRev)
					})
					confirmLabel := "确认迁移"
					if isCrossDevice {
						confirmLabel = "交接并迁移"
					}
					if modal.Busy {
						confirmLabel = "迁移中…"
					}
					okBtn := controlFeedback(n.ButtonBase().Key("mig-confirm").Style(style.Height(30), style.Padding(0, 16), style.Radius(7), style.Background(style.Palette.Text), style.Align(style.Center), style.Justify(style.Center)).Disabled(modal.Busy || modal.SelectedWorkspaceID == "").Label(confirmLabel), 7, true)
					okBtn.Children(func() {
						n.Text(confirmLabel).Style(style.FontSize(12), style.FontWeight(500), style.TextColor(style.Palette.Background))
					})
					okBtn.OnClick(func() {
						v.executeSessionMigration(modal)
					})
				})
					})
				})
			})
		})
	})
}

func (v *View) migrationWorkspaceRow(_ *n.Theme, modal *sessionMigrationModalState, ws domain.Workspace, deviceLabel string) {
	selected := modal.SelectedWorkspaceID == ws.ID
	bg := style.Palette.Background
	border := style.Palette.Border
	radioBorder := style.Palette.Border
	if selected {
		bg = style.Palette.Surface
		border = style.Palette.Text
		radioBorder = style.Palette.Text
	}
	row := control(8).Key("mig-ws:"+ws.ID).Style(style.Width(style.Fill), style.Padding(10, 12), style.Radius(8), style.Background(bg), style.BorderWidth(1), style.BorderColor(border)).Disabled(modal.Busy).Label(ws.Name)
	row.Children(func() {
		n.Row().Key("mig-ws-row").Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Center)).Children(func() {
			// Radio indicator
			n.Row().Key("mig-radio").Style(style.Width(15), style.Height(15), style.Radius(7.5), style.BorderWidth(1.5), style.BorderColor(radioBorder), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).Children(func() {
				if selected {
					n.Box().Style(style.Width(7), style.Height(7), style.Radius(3.5), style.Background(style.Palette.Text))
				}
			})
			// Workspace title + path
			n.Column().Key("mig-ws-col").Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
				n.Row().Key("mig-ws-top").Style(style.Width(style.Fill), style.Gap(5), style.Align(style.Center)).Children(func() {
					n.Text(ws.Name).Style(style.FontSize(13), style.FontWeight(500), style.FixedLineHeight(18), style.TextColor(style.Palette.Text), style.SingleLine(true))
					if deviceLabel != "" {
						n.Text("· "+deviceLabel).Style(style.FontSize(12), style.FixedLineHeight(18), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
					}
				})
				if len(ws.Folders) > 0 {
					n.Text(ws.Folders[0]).Style(style.Font("monospace"), style.FontSize(11.5), style.FixedLineHeight(16), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Ellipsis("…"))
				}
			})
			// Right badge
			if deviceLabel != "" {
				n.Row().Key("mig-ws-badge").Style(style.Height(20), style.Padding(0, 7), style.Radius(5), style.Background(migrationOnlineBadgeBg), style.Align(style.Center), style.NoShrink(true)).Children(func() {
					n.Text("在线 · 交接").Style(style.FontSize(11), style.TextColor(migrationOnlineBadgeText), style.SingleLine(true))
				})
			} else {
				n.Row().Key("mig-ws-badge").Style(style.Height(20), style.Padding(0, 7), style.Radius(5), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Align(style.Center), style.NoShrink(true)).Children(func() {
					n.Text("原地迁移").Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
				})
			}
		})
	})
	row.OnClick(func() {
		modal.SelectedWorkspaceID = ws.ID
		modal.Error = ""
		v.bump(v.signals().overlayRev)
	})
}

func (v *View) deviceDisplayName(connKey string) string {
	if connKey == "local" {
		return "当前 Mac"
	}
	for _, conn := range v.Model.Connections {
		if conn.ID == connKey && strings.TrimSpace(conn.Name) != "" {
			return conn.Name
		}
	}
	return connKey
}
