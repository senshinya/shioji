package ui

import (
	"encoding/json"
	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"path"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
	"slices"
	"strconv"
	"strings"
	"time"
)

func (v *View) welcomeWorkspace(t *n.Theme, f *welcomeFlow) {
	c := n.Current()
	syncOwner := func() string {
		owner := v.Model.ConnectionDeviceID(f.key)
		if owner != "" && f.workspaceOwner != owner {
			if f.workspaceOwner != "" {
				if f.workspaceDrafts == nil {
					f.workspaceDrafts = map[string]welcomeWorkspaceInput{}
				}
				f.workspaceDrafts[f.workspaceOwner] = welcomeWorkspaceInput{f.workspace, f.name, f.directory, append([]welcomeDirectory(nil), f.directories...), f.nextDirectory}
				draft := f.workspaceDrafts[owner]
				f.workspace, f.name, f.directory, f.directories, f.nextDirectory = draft.workspace, draft.name, draft.directory, draft.directories, draft.nextDirectory
			}
			f.workspaceOwner = owner
		}
		return owner
	}
	owner := syncOwner()
	n.Watch(func() [2]uint64 {
		return [2]uint64{v.signals().welcomeRev.Get(), v.signals().devicesRev.Get()}
	}, func(_, _ [2]uint64) {
		syncOwner()
	})
	directoryDisabledFn := func() bool {
		_ = v.signals().welcomeRev.Get()
		_ = v.signals().devicesRev.Get()
		return f.busy || f.key != "local" && !v.deviceState(f.key).Connected
	}
	busyFn := func() bool {
		_ = v.signals().welcomeRev.Get()
		return f.busy
	}
	nameSig := v.stringSignal("welcome-ws-name:"+owner, &f.name)
	dirSig := v.stringSignal("welcome-ws-dir:"+owner, &f.directory)
	dirListRev := n.NewSignal(0)

	v.welcomeHeading(t, "添加工作区", f.key, true)
	n.Column().Key(owner).Style(s.Width(s.Fill)).Children(func() {
		setupRow("名称", func() {
			field := setupField("工作区名称", nameSig, "留空将使用目录名", false)
			field.Placeholder(func() string {
				if base := path.Base(strings.TrimSpace(dirSig.Get())); base != "" && base != "." && base != "/" {
					return "留空使用 " + base
				}
				return "留空将使用目录名"
			}).OnChange(func() {
				if f.error != "" {
					f.error = ""
					v.bump(v.signals().welcomeRev)
				}
			})
			field.Disabled(busyFn).Style(s.Dynamic(func() s.Attr {
				_ = v.signals().welcomeRev.Get()
				nameErr, _ := workspaceFieldErrors(f)
				if nameErr != "" {
					return s.Of(s.BorderWidth(1), s.BorderColor(s.Palette.Danger))
				}
				return s.Of()
			}))
			n.DynamicOn(func() string {
				_ = v.signals().welcomeRev.Get()
				nameErr, _ := workspaceFieldErrors(f)
				return nameErr
			}, func(nameErr string) {
				if nameErr != "" {
					configurationFieldError(nameErr)
				}
			})
		})
		setupRow("主目录", func() {
			n.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				field := setupField("工作区主目录", dirSig, "文件夹绝对路径，如 /Users/...", false)
				field.OnChange(func() {
					if f.error != "" {
						f.error = ""
						v.bump(v.signals().welcomeRev)
					}
				})
				field.Disabled(busyFn).Style(s.MinWidth(0), s.Grow(1), s.Dynamic(func() s.Attr {
					_ = v.signals().welcomeRev.Get()
					_, dirErr := workspaceFieldErrors(f)
					if dirErr != "" {
						return s.Of(s.BorderWidth(1), s.BorderColor(s.Palette.Danger))
					}
					return s.Of()
				}))
				choose := iconButton(workspaceIcon, "选择主目录").Style(s.MarginEnd(-6)).Disabled(directoryDisabledFn)
				choose.OnClick(func() {
					v.chooseWelcomeDirectory(f, 0)
				})
			})
			n.DynamicOn(func() string {
				_ = v.signals().welcomeRev.Get()
				_, dirErr := workspaceFieldErrors(f)
				return dirErr
			}, func(dirErr string) {
				if dirErr != "" {
					configurationFieldError(dirErr)
				}
			})
		})
		setupRow("附加目录", func() {
			n.For(func() []int {
				v.signals().welcomeRev.Get()
				dirListRev.Get()
				now := c.Now()
				ids := make([]int, 0, len(f.directories))
				for i := range f.directories {
					entry := &f.directories[i]
					if !entry.removed.IsZero() && now.Sub(entry.removed) >= 240*time.Millisecond {
						continue
					}
					ids = append(ids, entry.id)
				}
				return ids
			}, func(id int) int { return id }, func(entryID int) {
				var entry *welcomeDirectory
				for i := range f.directories {
					if f.directories[i].id == entryID {
						entry = &f.directories[i]
						break
					}
				}
				if entry == nil {
					return
				}
				initialH := float32(32)
				if entry.added {
					initialH = 0
					entry.added = false
				} else if !entry.removed.IsZero() {
					initialH = 0
				}
				targetH := n.NewSignal(initialH)
				if initialH == 0 && entry.removed.IsZero() {
					c.Post(func() { targetH.Set(32) })
				}
				heightAnim := n.AnimateTo(targetH.Get, motionAnimation(180*time.Millisecond))
				pathSig := v.stringSignal("welcome-ws-extra:"+owner+":"+strconv.Itoa(entryID), &entry.path)
				frame := n.Column().Key(entryID).Style(
					s.Width(s.Fill),
					s.Overflow(s.Clip),
					s.Height(heightAnim.Get),
				)
				frame.Disabled(func() bool { return targetH.Get() == 0 }).Children(func() {
					n.Row().Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Height(32), s.Gap(8), s.Align(s.Start)).Children(func() {
						ef := setupField("附加目录路径", pathSig, "文件夹绝对路径", false)
						ef.OnChange(func() {
							if f.error != "" {
								f.error = ""
								v.bump(v.signals().welcomeRev)
							}
						})
						ef.Disabled(busyFn).Style(s.MinWidth(0), s.Grow(1))
						choose := iconButton(workspaceIcon, "选择附加目录").Disabled(directoryDisabledFn)
						choose.OnClick(func() {
							v.chooseWelcomeDirectory(f, entryID)
						})
						iconButton(closeIcon, "移除附加目录").Style(s.MarginEnd(-6)).Disabled(busyFn).OnClick(func() {
							entry.removed = migrationNow()
							f.error = ""
							targetH.Set(0)
							c.After(240*time.Millisecond, func() {
								dirListRev.Set(dirListRev.Peek() + 1)
							})
						})
					})
				})
			})
			n.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() {
				choose := iconButton(plus, "添加文件夹").Tooltip("添加文件夹").Style(s.MarginEnd(-6)).Disabled(directoryDisabledFn)
				choose.OnClick(func() {
					v.chooseWelcomeDirectory(f, -1)
				})
			})
		})
		v.welcomeWorkspaceFeedback(t, f)
		n.DynamicOn(func() any {
			return [2]uint64{v.signals().welcomeRev.Get(), v.signals().devicesRev.Get()}
		}, func(_ any) {
			label := "下一步"
			if f.busy {
				label = "正在创建"
			}
			v.welcomeFooter("返回", label, f.busy || v.Controller == nil || !v.deviceState(f.key).Connected, func() { v.welcomeStep(welcomeAgents, -1) }, func() { v.submitWelcomeWorkspace(f) })
		})
	})
}

// The row ID survives appending and removing other directory drafts while a picker is open.
func (v *View) chooseWelcomeDirectory(f *welcomeFlow, id int) {
	key := f.key
	valid := func() bool {
		if v.welcome != f || f.step != welcomeWorkspace || f.key != key || f.busy {
			return false
		}
		if id > 0 {
			for _, e := range f.directories {
				if e.id == id {
					return e.removed.IsZero()
				}
			}
			return false
		}
		return true
	}
	title, current := "选择附加目录", f.directory
	if id == 0 {
		title = "选择主目录"
	} else if id > 0 {
		for _, e := range f.directories {
			if e.id == id && e.path != "" {
				current = e.path
			}
		}
	}
	v.chooseWorkspaceDirectory(key, title, current, id < 0, valid, func(paths []string) {
		if id == 0 {
			f.directory = paths[0]
			f.error = ""
			if strings.TrimSpace(f.name) == "" {
				f.name = path.Base(paths[0])
			}
			v.bump(v.signals().welcomeRev)
			v.Sync()
			return
		}
		if id > 0 {
			for i := range f.directories {
				if f.directories[i].id == id {
					f.directories[i].path = paths[0]
					v.bump(v.signals().welcomeRev)
					v.Sync()
					return
				}
			}
			return
		}
		for _, folder := range paths {
			duplicate := folder == f.directory
			for _, entry := range f.directories {
				if entry.removed.IsZero() && entry.path == folder {
					duplicate = true
				}
			}
			if !duplicate {
				f.nextDirectory++
				f.directories = append(f.directories, welcomeDirectory{id: f.nextDirectory, path: folder, added: true})
			}
		}
		v.bump(v.signals().welcomeRev)
		v.Sync()
	}, func(err error) {
		f.error = err.Error()
		v.bump(v.signals().welcomeRev)
	})
}

func (v *View) submitWelcomeWorkspace(f *welcomeFlow) {
	if f.busy || v.welcome != f || f.step != welcomeWorkspace {
		return
	}
	primary := strings.TrimSpace(f.directory)
	if primary == "" {
		f.error = "请选择或填写工作区主目录"
		v.bump(v.signals().welcomeRev)
		return
	}
	folders := []string{primary}
	for _, entry := range f.directories {
		if entry.removed.IsZero() {
			folders = append(folders, strings.TrimSpace(entry.path))
		}
	}
	for _, folder := range folders {
		if !path.IsAbs(folder) {
			f.error = "请填写所属设备上的绝对路径（例如 /Users/...）"
			v.bump(v.signals().welcomeRev)
			return
		}
	}
	name := strings.TrimSpace(f.name)
	if name == "" {
		base := path.Base(folders[0])
		if base != "" && base != "." && base != "/" {
			name = base
			f.name = base
		}
	}
	if name == "" {
		f.error = "请填写工作区名称"
		v.bump(v.signals().welcomeRev)
		return
	}
	state := v.deviceState(f.key)
	if !state.Connected {
		f.error = "设备已断开，请重新连接"
		v.bump(v.signals().welcomeRev)
		return
	}
	key, epoch, device := f.key, state.ConnectionEpoch, v.Model.ConnectionDeviceID(f.key)
	if f.workspace.ID != "" {
		var current domain.Workspace
		for _, w := range state.Snapshot.Workspaces {
			if w.ID == f.workspace.ID && w.DeviceID == device {
				current = w
				break
			}
		}
		if f.workspace.DeviceID != device || current.ID == "" {
			f.workspace = domain.Workspace{}
		} else if current.Revision != f.workspace.Revision {
			f.error = "工作区已由其他位置修改，请重新载入"
			v.bump(v.signals().welcomeRev)
			return
		}
	}
	if f.workspace.ID != "" && f.workspace.Name == name && slices.Equal(f.workspace.Folders, folders) {
		if v.welcomeSupportsImport(key) {
			v.openConversationImport(key, f.workspace, true)
			v.welcomeStep(welcomeImport, 1)
		} else {
			v.finishWelcome()
		}
		return
	}
	f.busy = true
	f.error = ""
	v.bump(v.signals().welcomeRev)
	method := "workspace.create"
	var input any = protocol.WorkspaceInput{Name: name, Folders: folders}
	if f.workspace.ID != "" {
		method = "workspace.update"
		next := f.workspace
		next.Name = name
		next.Folders = folders
		input = next
	}
	if !v.do(app.Job{ConnectionID: key, Method: method, Input: input, Apply: func(m *app.Model, b json.RawMessage, err error) {
		f.busy = false
		if v.welcome != f || f.step != welcomeWorkspace || v.deviceState(key).ConnectionEpoch != epoch {
			v.bump(v.signals().welcomeRev)
			return
		}
		if err != nil {
			f.error = err.Error()
			v.bump(v.signals().welcomeRev)
			return
		}
		var w domain.Workspace
		if json.Unmarshal(b, &w) != nil || w.ID == "" || w.DeviceID != device || len(w.Folders) == 0 {
			f.error = "设备返回的工作区无效"
			v.bump(v.signals().welcomeRev)
			return
		}
		state := v.deviceState(key)
		found := false
		for i, old := range state.Snapshot.Workspaces {
			if old.ID == w.ID {
				state.Snapshot.Workspaces[i] = w
				found = true
				break
			}
		}
		if !found {
			state.Snapshot.Workspaces = append(state.Snapshot.Workspaces, w)
		}
		m.WorkspaceID = w.ID
		m.SessionID = ""
		m.ActiveConnection = key
		m.RefreshDevices()
		f.workspace = w
		f.directory = w.Folders[0]
		v.bump(v.signals().welcomeRev, v.signals().devicesRev, v.signals().sidebarRev)
		if v.welcomeSupportsImport(key) {
			v.openConversationImport(key, w, true)
			v.welcomeStep(welcomeImport, 1)
		} else {
			v.finishWelcome()
		}
	}}) {
		f.busy = false
		f.error = "设备操作繁忙，请重试"
		v.bump(v.signals().welcomeRev)
	}
}

func workspaceFieldErrors(f *welcomeFlow) (nameError, directoryError string) {
	if f == nil || f.error == "" {
		return "", ""
	}
	switch {
	case f.error == "请填写工作区名称":
		return f.error, ""
	case f.error == "请选择或填写工作区主目录":
		return "", f.error
	case strings.HasPrefix(f.error, "请填写所属设备上的绝对路径") && !path.IsAbs(strings.TrimSpace(f.directory)):
		return "", f.error
	default:
		return "", ""
	}
}

func (v *View) welcomeWorkspaceFeedback(t *n.Theme, f *welcomeFlow) {
	compute := func() (string, domain.Workspace) {
		_ = v.signals().welcomeRev.Get()
		_ = v.signals().devicesRev.Get()
		nameError, directoryError := workspaceFieldErrors(f)
		bannerError := f.error
		if nameError != "" || directoryError != "" {
			bannerError = ""
		}
		var current domain.Workspace
		for _, w := range v.deviceState(f.key).Snapshot.Workspaces {
			if w.ID == f.workspace.ID && w.DeviceID == v.Model.ConnectionDeviceID(f.key) && w.Revision != f.workspace.Revision {
				current = w
				break
			}
		}
		return bannerError, current
	}
	var initText string
	var initWs domain.Workspace
	n.Untrack(func() bool {
		initText, initWs = compute()
		return true
	})
	lastText := n.NewSignal(initText)
	lastWorkspace := n.NewSignalFunc(initWs, func(a, b domain.Workspace) bool {
		return a.ID == b.ID && a.Revision == b.Revision
	})
	n.Watch(func() string {
		msg, _ := compute()
		return msg
	}, func(msg, _ string) {
		if msg != "" {
			_, cur := compute()
			lastText.Set(msg)
			lastWorkspace.Set(cur)
		}
	})
	box := n.Column().Key("workspace-feedback").Style(s.Width(s.Fill), s.Overflow(s.Clip))
	box.Disabled(func() bool {
		msg, _ := compute()
		return msg == ""
	})
	animatedContentHeight(box, func() bool {
		msg, _ := compute()
		return msg != ""
	}, 180*time.Millisecond, func() {
		n.Column().Style(s.Width(s.Fill), s.Padding(10, 0, 0, 0)).Children(func() {
			n.Dynamic(func() {
				msg := lastText.Get()
				ws := lastWorkspace.Get()
				var trailing func()
				if ws.ID != "" {
					trailing = func() {
						configurationAction("重新载入").Label("重新载入工作区").Disabled(func() bool {
							_ = v.signals().welcomeRev.Get()
							return f.busy
						}).OnClick(func() {
							current := ws
							f.workspace = current
							f.name = current.Name
							f.directory = current.Folders[0]
							f.directories = nil
							for _, folder := range current.Folders[1:] {
								f.nextDirectory++
								f.directories = append(f.directories, welcomeDirectory{id: f.nextDirectory, path: folder, added: true})
							}
							f.error = ""
							v.bump(v.signals().welcomeRev)
							v.Sync()
						})
					}
				}
				configurationInlineError("", msg, "", trailing)
			})
		})
	})
}
