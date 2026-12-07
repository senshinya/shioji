package ui

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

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
			Title: "当前会话无法迁移",
			Body:  "仅空闲、无待处理请求与后台任务的会话可迁移到其他工作区",
			Kind:  app.FeedbackInformation,
		})
		return
	}
	srcConn := v.Model.WorkspaceConnection(s.WorkspaceID)
	v.migrationModal = &sessionMigrationModalState{
		Session:          s,
		SourceConnection: srcConn,
		ArchiveSource:    true,
	}
}

func (v *View) executeSessionMigration(modal *sessionMigrationModalState) {
	if modal == nil || modal.Busy || modal.SelectedWorkspaceID == "" || v.Controller == nil {
		return
	}
	targetWSID := modal.SelectedWorkspaceID
	dstConn := v.Model.WorkspaceConnection(targetWSID)
	if dstConn == "" {
		modal.Error = "目标工作区所属设备不可用"
		return
	}
	sameDevice := dstConn == modal.SourceConnection
	srcTarget, err := v.Model.AttachmentTarget(v.ControllerDirectory(), modal.Session.WorkspaceID)
	if err != nil {
		modal.Error = err.Error()
		return
	}
	dstTarget, err := v.Model.AttachmentTarget(v.ControllerDirectory(), targetWSID)
	if err != nil {
		modal.Error = err.Error()
		return
	}

	modal.Busy = true
	modal.Error = ""
	if sameDevice {
		modal.setProgress("正在原地迁移会话并同步附件…")
	} else {
		modal.setProgress("正在跨设备导出与交接会话…")
	}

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
					return
				}
				v.migrationModal = nil
				v.navigateSession(migrated.ID, migrated.WorkspaceID)
				v.reportFeedback(app.Feedback{
					Title: "会话已迁移到新工作区",
					Body:  fmt.Sprintf("已保留原会话 ID（%s）和全部历史记录", migrated.Title),
					Kind:  app.FeedbackSuccess,
				})
			}
		}

		imported, _, tErr := app.TransferCrossDeviceSession(ctx, srcTarget, dstTarget, sess.ID, func(msg string) {
			modal.setProgress(msg)
		})
		return func(m *app.Model) {
			if v.migrationModal != modal {
				return
			}
			modal.Busy = false
			if tErr != nil {
				modal.Error = tErr.Error()
				modal.setProgress("")
				return
			}
			// Only archive source session AFTER target worker confirmed import.
			if archiveSource {
				v.sessionChange("session.archive", sess, "")
			}
			v.migrationModal = nil
			v.navigateSession(imported.ID, imported.WorkspaceID)
			v.reportFeedback(app.Feedback{
				Title: "跨设备会话交接完成",
				Body:  fmt.Sprintf("已在目标工作区创建交接会话「%s」", imported.Title),
				Kind:  app.FeedbackSuccess,
			})
		}
	})
}

func (v *View) sessionMigrationDialog(c *n.Context, t *n.Theme) {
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

	open := true
	n.DialogBase(c.Key("session-migration-dialog:"+modal.Session.ID), &open, func(backdrop, panel n.Element) {
		w, h := c.Size()
		backdrop.Background(n.RGBA(0, 0, 0, dialogBackdropOpacity)).Transition(fadeMotion(c, 180*time.Millisecond))
		dialogSurface(panel, t).Width(min(488, w-2*compactDialogWindowInset)).MaxHeight(min(580, h-2*compactDialogWindowInset)).
			Padding(18, 20).Gap(12).Clip().Label("迁移会话到其他工作区").
			Transition(popupMotion(c)).Children(func() {
			n.Column(c.Key("mig-head-col")).FillWidth().Gap(3).Children(func() {
				n.Row(c.Key("mig-head")).FillWidth().AlignItems(n.Center).Children(func() {
					n.Text(c, "迁移会话到其他工作区").FontSize(14.5).FontWeight(600).TextColor(t.Text)
					n.Spacer(c).Grow(1)
					if iconButton(c.Key("mig-close"), closeIcon, "关闭迁移窗口").Size(24, 24).Disabled(modal.Busy).Clicked() {
						v.migrationModal = nil
					}
				})
				n.Text(c, "支持同设备原地迁移，也支持将历史上下文与草稿交接至其他设备的工作区。").FontSize(12).FixedLineHeight(17).TextColor(t.TextMuted)
			})

			n.Scroll(c.Key("mig-list-scroll")).FillWidth().MaxHeight(284).Children(func() {
				n.Column(c.Key("mig-list")).FillWidth().Gap(8).Children(func() {
					if len(sameDeviceWS) == 0 && len(crossDeviceWS) == 0 {
						n.Text(c, "暂无可迁移的其他在线工作区").FontSize(12).TextColor(t.TextMuted)
					}
					if len(sameDeviceWS) > 0 {
						n.Text(c, fmt.Sprintf("当前设备 · %s（原地迁移，保留原会话 ID）", srcDevName)).FontSize(11.5).FontWeight(500).TextColor(t.TextMuted)
						for _, ws := range sameDeviceWS {
							v.migrationWorkspaceRow(c, t, modal, ws, "")
						}
					}
					if len(crossDeviceWS) > 0 {
						caption := n.Text(c, "其他已连接设备（跨设备上下文交接）").FontSize(11.5).FontWeight(500).TextColor(t.TextMuted)
						if len(sameDeviceWS) > 0 {
							caption.Margin(4, 0, 0, 0)
						}
						for _, ws := range crossDeviceWS {
							devName := v.deviceDisplayName(v.Model.WorkspaceConnection(ws.ID))
							v.migrationWorkspaceRow(c, t, modal, ws, devName)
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
				n.Column(c.Key("mig-guard")).FillWidth().Padding(9, 12).Radius(8).Background(t.Surface).Border(1, t.Border).Clip().
					Transition(disclosureMotion(c, 180*time.Millisecond)).Children(func() {
					n.Text(c, guardText).FontSize(11.5).FixedLineHeight(17).TextColor(t.TextMuted)
				})
			}

			if isCrossDevice {
				chk := control(c.Key("mig-archive-chk"), 6).FillWidth().Height(28).PaddingX(4).Radius(6).Gap(8).
					AlignItems(n.Center).Justify(n.Start).Disabled(modal.Busy).Clip().
					Transition(disclosureMotion(c, 180*time.Millisecond)).Label("交接完成后自动归档源会话")
				chk.Children(func() {
					boxBg := t.Background
					boxBorder := t.Border
					if modal.ArchiveSource {
						boxBg = t.Text
						boxBorder = t.Text
					}
					n.Row(c.Key("chk-box")).Size(14, 14).Radius(3).Background(boxBg).Border(1, boxBorder).AlignItems(n.Center).Justify(n.Center).Children(func() {
						if modal.ArchiveSource {
							n.Text(c, "✓").FontSize(10).FontWeight(700).TextColor(t.Background)
						}
					})
					n.Text(c, fmt.Sprintf("交接完成后自动归档源设备（%s）上的原会话", srcDevName)).FontSize(12).TextColor(t.Text)
				})
				if chk.Clicked() {
					modal.ArchiveSource = !modal.ArchiveSource
				}
			}

			if progress := modal.progress(); progress != "" {
				n.Text(c, progress).FontSize(12).TextColor(t.TextMuted)
			}
			if modal.Error != "" {
				n.Text(c, modal.Error).FontSize(12).TextColor(t.Danger)
			}

			n.Row(c.Key("mig-foot")).FillWidth().Gap(8).Justify(n.End).Children(func() {
				if ghost(c.Key("mig-cancel"), "取消").Height(30).Padding(0, 14).FontSize(12).Justify(n.Center).Disabled(modal.Busy).Clicked() {
					v.migrationModal = nil
				}
				confirmLabel := "确认迁移"
				if isCrossDevice {
					confirmLabel = "交接并迁移"
				}
				if modal.Busy {
					confirmLabel = "迁移中…"
				}
				okBtn := controlFeedback(c, n.ButtonBase(c.Key("mig-confirm")).Height(30).Padding(0, 16).Radius(7).Background(t.Text).AlignItems(n.Center).Justify(n.Center).Disabled(modal.Busy || modal.SelectedWorkspaceID == "").Label(confirmLabel), 7, true)
				okBtn.Children(func() { n.Text(c, confirmLabel).FontSize(12).FontWeight(500).TextColor(t.Background) })
				if okBtn.Clicked() {
					v.executeSessionMigration(modal)
				}
			})
		})
	})
	if !open && !modal.Busy {
		v.migrationModal = nil
	}
}

func (v *View) migrationWorkspaceRow(c *n.Context, t *n.Theme, modal *sessionMigrationModalState, ws domain.Workspace, deviceLabel string) {
	selected := modal.SelectedWorkspaceID == ws.ID
	bg := t.Background
	border := t.Border
	radioBorder := t.Border
	if selected {
		bg = t.Surface
		border = t.Text
		radioBorder = t.Text
	}
	row := control(c.Key("mig-ws:"+ws.ID), 8).FillWidth().Padding(10, 12).Radius(8).Background(bg).Border(1, border).Disabled(modal.Busy).Label(ws.Name)
	row.Children(func() {
		n.Row(c.Key("mig-ws-row")).FillWidth().Gap(10).AlignItems(n.Center).Children(func() {
			// Radio indicator
			n.Row(c.Key("mig-radio")).Size(15, 15).Radius(7.5).Border(1.5, radioBorder).AlignItems(n.Center).Justify(n.Center).Shrink(0).Children(func() {
				if selected {
					n.Box(c).Size(7, 7).Radius(3.5).Background(t.Text)
				}
			})
			// Workspace title + path
			n.Column(c.Key("mig-ws-col")).Grow(1).MinWidth(0).Gap(3).Children(func() {
				n.Row(c.Key("mig-ws-top")).FillWidth().Gap(5).AlignItems(n.Center).Children(func() {
					n.Text(c, ws.Name).FontSize(13).FontWeight(500).FixedLineHeight(18).TextColor(t.Text).SingleLine()
					if deviceLabel != "" {
						n.Text(c, "· "+deviceLabel).FontSize(12).FixedLineHeight(18).TextColor(t.TextMuted).SingleLine()
					}
				})
				if len(ws.Folders) > 0 {
					n.Text(c, ws.Folders[0]).Font("monospace").FontSize(11.5).FixedLineHeight(16).TextColor(t.TextMuted).SingleLine().Ellipsis("…")
				}
			})
			// Right badge
			if deviceLabel != "" {
				badgeText := n.Hex("#16a34a")
				badgeBg := n.RGBA(22, 163, 74, .10)
				if t.Dark {
					badgeText = n.Hex("#4ade80")
					badgeBg = n.RGBA(74, 222, 128, .12)
				}
				n.Row(c.Key("mig-ws-badge")).Height(20).Padding(0, 7).Radius(5).Background(badgeBg).AlignItems(n.Center).Shrink(0).Children(func() {
					n.Text(c, "在线 · 交接").FontSize(11).TextColor(badgeText).SingleLine()
				})
			} else {
				n.Row(c.Key("mig-ws-badge")).Height(20).Padding(0, 7).Radius(5).Background(t.Surface).Border(1, t.Border).AlignItems(n.Center).Shrink(0).Children(func() {
					n.Text(c, "原地迁移").FontSize(11).TextColor(t.TextMuted).SingleLine()
				})
			}
		})
	})
	if row.Clicked() {
		modal.SelectedWorkspaceID = ws.ID
		modal.Error = ""
	}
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
