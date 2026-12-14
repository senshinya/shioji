//go:build ios || android

package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"golang.org/x/crypto/ssh"

	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/mobileclient"
	"shioji/internal/transport"
)

func (a *mobileApp) runWorkerSetup(w *mygo.Window, endpoint mobileclient.Endpoint, password string, req *mobileRequest,
	done func(mobileclient.Endpoint, *transport.WorkerInfo)) context.CancelFunc {
	signer, err := a.identity()
	if err != nil {
		req.err = err.Error()
		req.bump()
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	route := a.routeDial()
	req.busy, req.err = true, ""
	req.bump()
	go func() {
		defer cancel()
		enrolling := password != ""
		var err error
		if enrolling {
			err = endpoint.AuthorizeKeyWithPassword(ctx, signer, route, password)
			password = ""
		}
		var verified mobileclient.Endpoint
		var info transport.WorkerInfo
		if err == nil {
			verified, info, err = endpoint.Bootstrap(ctx, signer, route)
		}
		mygo.RunOnMain(func() {
			if !a.pageCurrent(w) {
				return
			}
			req.busy = false
			switch {
			case err == nil && (info.Legacy != nil || info.Migration != nil):
				req.err = "执行服务版本过旧，请更新目标设备上的 Shioji 后重新检查。"
			case err == nil && info.Minor < app.AgentSetupWorkerMinor:
				req.err = "请更新目标设备上的执行服务后重新检查。"
			case err == nil:
				done(verified, &info)
			case endpoint.DeviceID == "" && errors.Is(err, transport.ErrWorkerMissing):
				done(endpoint, nil)
			case errors.Is(err, mobileclient.ErrSSHKeyRejected) && enrolling:
				req.err = "公钥已写入，但目标设备未接受。请检查目标帐户的 SSH 公钥登录设置。"
			case errors.Is(err, mobileclient.ErrSSHKeyRejected):
				req.err = "目标设备尚未接受此设备的公钥。请选择「使用密码授权公钥」或在目标设备上手动授权。"
			default:
				req.err = err.Error()
			}
			req.bump()
		})
	}()
	return cancel
}

func (a *mobileApp) openSSHCredentials(parent *mygo.Window, endpoint mobileclient.Endpoint, keyType string) {
	a.sshCredentials(parent, endpoint, keyType, nil)
}

func (a *mobileApp) sshCredentials(parent *mygo.Window, endpoint mobileclient.Endpoint, keyType string, picker *draftWorkspacePicker) {
	name := deviceHost(endpoint)
	if a.preview {
		name = a.deviceName()
	}
	keyType = strings.ToUpper(strings.TrimPrefix(keyType, "ssh-"))
	var w *mygo.Window
	var stop context.CancelFunc
	req := mobileRequest{}
	passwordSig := ui.NewSignal("")
	usePasswordSig := ui.NewSignal(false)
	verifiedWorker := func(verified mobileclient.Endpoint, info *transport.WorkerInfo) {
		if picker == nil {
			a.openVerifiedWorker(w, verified, info)
			return
		}
		if !picker.current() {
			picker.dismiss()
			return
		}
		dev := a
		if !a.preview {
			if info == nil {
				req.err = "未找到执行服务，请先在目标设备上安装并启动 Shioji，然后重新检查。"
				req.bump()
				return
			}
			var err error
			dev, err = a.connectVerifiedDevice(verified, acquireBackground)
			if err != nil {
				req.err = err.Error()
				req.bump()
				return
			}
			a.refreshSessionCatalogs()
			a.refresh()
		}
		dev.workspaceForm(w, domain.Workspace{}, "常规", nil, picker)
	}
	submit := func() {
		if req.busy || usePasswordSig.Peek() && passwordSig.Peek() == "" {
			return
		}
		if a.preview {
			verifiedWorker(endpoint, nil)
			return
		}
		secret := passwordSig.Peek()
		passwordSig.Set("")
		stop = a.runWorkerSetup(w, endpoint, secret, &req, verifiedWorker)
	}
	w = a.page("SSH 凭据", func() {
		mobilePageWithFooter(func() {
			host, port, _ := net.SplitHostPort(endpoint.Address)
			address := host
			if host != name {
				address = name + " · " + host
			}
			mobilePageContext(address, endpoint.User, "端口 "+port)
			mobileSection("主机身份")
			mobileDetailRow(keyType, "已核对主机公钥指纹", keyType, verifiedHostSymbol, nil,
				func() { label("一致", captionTextSize, mobilePalette.active) })
			mobileGroupHeading("身份验证")
			mobileRow("方式", "", "Shioji 专用密钥", nil, nil)
			node := mobileHostname()
			mobileRow("此设备的 SSH 公钥", node+" · ED25519", "", keySymbol, func() {
				if a.preview {
					return
				}
				key, err := a.identity()
				if err != nil {
					req.err = err.Error()
					req.bump()
					return
				}
				copyTextWithFeedback("copy-ssh-pubkey", strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key.PublicKey())))+" Shioji-Mobile", "已复制 SSH 公钥")
			})
			ui.Show(usePasswordSig.Get, func() {
				formRow("SSH 帐户密码", func() {
					formInput("SSH 帐户密码", "目标设备的登录密码", passwordSig).Password(true).
						Capitalize(ui.CapitalizeNone).Autocorrect(false).ReturnKey(ui.ReturnGo).OnSubmit(submit).
						Disabled(func() bool { req.signal().Get(); return req.busy })
				})
				label("密码仅用于在目标设备上授权此公钥，后续使用公钥登录。", 13, mobilePalette.secondary).Style(s.Padding(8, 0))
			}, func() {
				label("可复制公钥到目标设备手动授权，或用 SSH 帐户密码授权。", 13, mobilePalette.secondary).Style(s.Padding(8, 0))
			})
			req.status()
		}, func() {
			ui.Column().Style(s.Gap(8)).Children(func() {
				ui.Show(usePasswordSig.Get, func() {
					primaryAction("授权公钥并继续", submit).Disabled(func() bool {
						req.signal().Get()
						return req.busy || passwordSig.Get() == ""
					})
					secondaryAction("返回公钥验证", func() {
						usePasswordSig.Set(false)
						passwordSig.Set("")
						req.err = ""
						req.bump()
					}).Disabled(func() bool { req.signal().Get(); return req.busy })
				}, func() {
					primaryAction("验证 SSH 登录", submit).Disabled(func() bool { req.signal().Get(); return req.busy })
					secondaryAction("使用密码授权公钥", func() {
						usePasswordSig.Set(true)
						req.err = ""
						req.bump()
					}).Disabled(func() bool { req.signal().Get(); return req.busy })
				})
			})
		})
	})
	w.OnClosed(func() {
		passwordSig.Set("")
		if stop != nil {
			stop()
		}
	})
	a.pushNative(parent, w)
}

func workerSetupView(name, scope, state, detail string, req *mobileRequest, settings, footer func()) {
	mobilePageWithFooter(func() {
		mobilePageContext(name, scope)
		remoteStatus(serverSymbol, state, detail)
		if settings != nil {
			settings()
		}
		if req != nil {
			req.status()
		}
	}, footer)
}

func (a *mobileApp) openVerifiedWorker(parent *mygo.Window, endpoint mobileclient.Endpoint, worker *transport.WorkerInfo) {
	name := deviceHost(endpoint)
	if a.preview {
		name = a.deviceName()
	}
	var w *mygo.Window
	var stop context.CancelFunc
	req := mobileRequest{}
	register := func(verified mobileclient.Endpoint) error {
		if a.preview || a.savedDevice(verified.DeviceID).Endpoint.DeviceID != "" {
			return nil
		}
		if err := a.rememberDevice(verified, len(a.savedDevices.Devices) == 0); err != nil {
			return err
		}
		a.fillConnectionPool()
		a.selectListScope(mobileclient.WorkspaceLocation{})
		a.refreshSessionCatalogs()
		a.refresh()
		return nil
	}
	if worker != nil {
		if err := register(endpoint); err != nil {
			req.err = err.Error()
		}
	}
	workerSig := ui.NewSignal(worker)
	w = a.page("执行服务", func() {
		ui.Dynamic(func() {
			curWorker := workerSig.Get()
			state, detail := "尚未安装", "请在目标设备上安装并启动 Shioji，然后重新检查。"
			if curWorker != nil {
				state = "执行服务已就绪"
				detail = fmt.Sprintf("协议 2.%d · 保留设备身份、工作区与会话。", curWorker.Minor)
			}
			workerSetupView(name, "SSH 身份已验证", state, detail, &req, nil, func() {
				if curWorker == nil {
					primaryAction("重新检查", func() {
						if a.preview {
							workerSig.Set(&transport.WorkerInfo{Minor: 50})
							return
						}
						stop = a.runWorkerSetup(w, endpoint, "", &req,
							func(verified mobileclient.Endpoint, info *transport.WorkerInfo) {
								endpoint = verified
								if info != nil {
									if err := register(verified); err != nil {
										req.err = err.Error()
									}
								}
								workerSig.Set(info)
								req.bump()
							})
					}).Disabled(func() bool { req.signal().Get(); return req.busy })
					return
				}
				primaryAction("配置远程 Agent", func() {
					if a.preview {
						a.openRemoteAgents(w)
						return
					}
					a.configureVerifiedRemoteAgent(w, endpoint, &req)
				})
			})
		})
	})
	w.OnClosed(func() {
		if stop != nil {
			stop()
		}
	})
	a.pushNative(parent, w)
}

func (a *mobileApp) configureVerifiedRemoteAgent(w *mygo.Window, endpoint mobileclient.Endpoint, req *mobileRequest) {
	if !a.pageCurrent(w) {
		return
	}
	dev, err := a.enrollDevice(endpoint)
	if err != nil {
		req.err = err.Error()
		req.bump()
		return
	}
	a.selectListScope(mobileclient.WorkspaceLocation{})
	a.refresh()
	a.resetDeviceNavigation(func(err error) {
		if err == nil && !dev.closed && dev.endpoint.DeviceID == endpoint.DeviceID {
			dev.openRemoteAgents(a.devices)
		}
	})
}
