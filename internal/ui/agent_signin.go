package ui

import (
	"encoding/json"
	"errors"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
	"net/url"
	"reflect"
	"shioji/internal/app"
	"shioji/internal/domain"
	"shioji/internal/protocol"
	"shioji/internal/transport"
	"slices"
	"strconv"
	"strings"
	"time"
)

var openAuthorizationURL = mygo.Shell.OpenExternal

type agentSignInUI struct {
	profileConsumed bool
	initial         bool
	repair          bool
	config          *protocol.RuntimeConfiguration
	key, device     string
	ssh             *transport.SSH
	status          domain.SignInStatus
	pending         bool
	next            time.Time
	timerAt         time.Time
	timerCancel     func()
	autoOpen        bool
	editor          *deviceAgentEditor
	manualCode      string
}

func (v *View) signInDevice(key string) string {
	if key == "" {
		return v.sshSetup.Info.DeviceID
	}
	return v.Model.ConnectionDeviceID(key)
}
func (v *View) agentSignIn(key, id string) *agentSignInUI {
	return v.agentSignIns[v.signInDevice(key)+"/"+id]
}
func (v *View) syncAgentSignIns() {
	c := n.Current()
	if v.agentSignIns == nil {
		v.agentSignIns = map[string]*agentSignInUI{}
	}
	for key, refs := range v.Model.SignInIDs {
		for harness, id := range refs {
			device := v.signInDevice(key)
			if device == "" {
				continue
			}
			slot := device + "/" + harness
			if v.agentSignIns[slot] == nil {
				v.agentSignIns[slot] = &agentSignInUI{key: key, device: device, status: domain.SignInStatus{ID: id, HarnessID: harness, Phase: domain.SignInStarting}}
			}
		}
	}
	if v.Controller == nil {
		return
	}
	for _, entry := range v.agentSignIns {
		if !entry.status.Phase.Active() || entry.pending {
			continue
		}
		if entry.key != "" {
			state := v.deviceState(entry.key)
			if !state.Connected {
				continue
			}
			if state.WorkerMinor < 19 {
				entry.status.Phase = domain.SignInExpired
				entry.status.Challenge = domain.SignInChallenge{}
				entry.status.Message = "更新执行服务后重新登录"
				delete(v.Model.SignInIDs[entry.key], entry.status.HarnessID)
				continue
			}
		}
		if !entry.next.IsZero() && c.Now().Before(entry.next) {
			if !entry.timerAt.Equal(entry.next) {
				if entry.timerCancel != nil {
					entry.timerCancel()
				}
				entry.timerAt = entry.next
				e := entry
				entry.timerCancel = c.After(entry.next.Sub(c.Now()), func() {
					e.timerAt = time.Time{}
					e.timerCancel = nil
					v.syncAgentSignIns()
					v.bump(v.signals().devicesRev, v.signals().welcomeRev)
					v.Sync()
				})
			}
			continue
		}
		v.sendSignIn(entry, "status", nil)
	}
}
func (v *View) startAgentSignIn(key string, e *deviceAgentEditor, info domain.HarnessInfo) {
	if current := v.agentSignIn(key, info.ID); current != nil && current.status.Phase.Active() || v.Controller == nil {
		return
	}
	options, err := e.draft.options()
	if err != nil {
		e.error = err.Error()
		return
	}
	methods := v.agentSignInMethods(key, info)
	method := agentSignInMethod(key, e, methods)
	if !slices.Contains(methods, method) {
		e.error = "该 Agent 暂不支持此登录方式"
		return
	}
	config := protocol.RuntimeConfiguration{HarnessID: info.ID, Executable: strings.TrimSpace(e.path)}
	if e.optionSupport[info.ID] {
		config.Options = &options
	}
	e.error = ""
	in := protocol.SignInInput{HarnessID: info.ID, Method: method, Configuration: &config}
	if method == domain.SignInAPI {
		in.API = &domain.APIConfiguration{Endpoint: strings.TrimSpace(e.draft.apiEndpoint), Credential: e.draft.apiCredential}
	}
	v.beginAgentSignIn(key, e, in, slices.Contains(methods, domain.SignInAPI))
}

func (v *View) startAgentRuntimeRepair(key string, e *deviceAgentEditor, info domain.HarnessInfo) {
	if current := v.agentSignIn(key, info.ID); current != nil && current.status.Phase.Active() || v.Controller == nil {
		return
	}
	e.error = ""
	in := protocol.SignInInput{
		HarnessID: info.ID,
		Method:    domain.SignInAPI,
		API:       &domain.APIConfiguration{InstallRuntime: true},
	}
	v.beginAgentSignIn(key, e, in, false)
	if u := v.agentSignIn(key, info.ID); u != nil {
		u.repair = true
	}
}

func (v *View) beginAgentSignIn(key string, e *deviceAgentEditor, in protocol.SignInInput, initial bool) {
	if current := v.agentSignIn(key, in.HarnessID); current != nil && current.status.Phase.Active() {
		return
	}
	if v.Controller == nil {
		return
	}
	in.ID = domain.NewID()
	u := &agentSignInUI{initial: initial, key: key, device: v.signInDevice(key), editor: e, config: in.Configuration, autoOpen: true, status: domain.SignInStatus{ID: in.ID, HarnessID: in.HarnessID, Phase: domain.SignInStarting}}
	if key == "" {
		port, _ := strconv.Atoi(strings.TrimSpace(v.sshPort))
		u.ssh = setupWorkerSSHPointer(v.setupWorkerSSH(port, v.sshSetup.Info))
	}
	if v.agentSignIns == nil {
		v.agentSignIns = map[string]*agentSignInUI{}
	}
	v.agentSignIns[u.device+"/"+in.HarnessID] = u
	if key != "" {
		if v.Model.SignInIDs == nil {
			v.Model.SignInIDs = map[string]map[string]string{}
		}
		if v.Model.SignInIDs[key] == nil {
			v.Model.SignInIDs[key] = map[string]string{}
		}
		v.Model.SignInIDs[key][in.HarnessID] = u.status.ID
	}
	v.sendSignIn(u, "start", &in)
}
func (v *View) sendSignIn(u *agentSignInUI, action string, input *protocol.SignInInput) {
	if u.pending || v.Controller == nil {
		return
	}
	u.pending = true
	in := protocol.SignInInput{ID: u.status.ID, HarnessID: u.status.HarnessID}
	if input != nil {
		in = *input
	}
	job := app.Job{ConnectionID: u.key, Method: "runtime.signin." + action, Input: in}
	if action == "start" && v.Saver != nil {
		v.queueState()
		job.Prepare = v.Saver.FlushLatest
	}
	if u.key == "" {
		job.Method = "$device.signin"
		job.Input = app.SignInSSHDevice{SSH: *u.ssh, DeviceID: u.device, Action: action, Input: in}
	}
	job.Apply = func(m *app.Model, body json.RawMessage, err error) {
		defer func() {
			v.bump(v.signals().devicesRev, v.signals().welcomeRev)
			v.Sync()
		}()
		u.pending = false
		u.next = migrationNow().Add(time.Second)
		if v.agentSignIns[u.device+"/"+u.status.HarnessID] != u {
			return
		}
		if err != nil {
			// The start might have reached the worker. Keep its ID and query; never
			// automatically issue a second start after a lost reply.
			u.status.Message = "连接暂时不可用，恢复后自动核对登录"
			if action == "cancel" {
				u.status.Message = "取消尚未确认，连接恢复后可重试"
			}
			var remote *protocol.RemoteError
			if errors.As(err, &remote) && action == "code" {
				u.status.Message = remote.Message
			}
			if errors.As(err, &remote) && action == "start" {
				u.status.Phase = domain.SignInFailed
				u.status.Message = remote.Message
				if u.status.Message == "" {
					u.status.Message = "无法开始登录，请重试或检查 Agent 配置"
				}
				if u.key != "" {
					delete(m.SignInIDs[u.key], u.status.HarnessID)
				}
			}
			return
		}
		var status domain.SignInStatus
		if json.Unmarshal(body, &status) != nil || status.ID != u.status.ID || status.HarnessID != u.status.HarnessID {
			return
		}
		if status.Phase == domain.SignInCompleted {
			// Older workers could retain a pending verification message on success.
			status.Message = ""
		}
		u.status = status
		if !status.Challenge.ManualCode {
			u.manualCode = ""
		}
		if status.Phase == domain.SignInWaiting && u.autoOpen && status.Challenge.URL != "" {
			u.autoOpen = false
			if err := openSignInLink(status.Challenge.URL); err != nil {
				u.status.Message = "无法打开浏览器，可再次打开授权页"
			}
		}
		if status.Phase == domain.SignInCompleted && status.Profile != nil {
			if u.editor != nil {
				u.editor.draft.apiCredential = ""
			}
			if u.editor != nil && signInConfigurationMatches(u, u.editor) {
				u.editor.refresh([]domain.HarnessInfo{*status.Profile})
			}
			if f := v.welcome; f != nil && f.agents != nil && v.signInDevice(f.key) == u.device && signInConfigurationMatches(u, f.agents) {
				f.agents.refresh([]domain.HarnessInfo{*status.Profile})
			}
		}
		if !status.Phase.Active() && u.key != "" {
			delete(m.SignInIDs[u.key], status.HarnessID)
		}
	}
	accepted := false
	if u.key == "" {
		accepted = v.Controller.Do(job)
	} else {
		accepted = v.do(job)
	}
	if !accepted {
		u.pending = false
		u.status.Phase = domain.SignInFailed
		u.status.Message = "设备操作繁忙，请重试"
	}
	v.bump(v.signals().devicesRev, v.signals().welcomeRev)
	v.Sync()
}
func openSignInLink(target string) error {
	parsed, err := url.Parse(target)
	if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" || parsed.User != nil {
		return errors.New("授权链接无效")
	}
	return openAuthorizationURL(target)
}
func accountAuthenticated(account *domain.RuntimeAccount) bool {
	return account != nil && (account.State == "authenticated" || account.Mode != "api" && account.State == "configured")
}

func (v *View) agentAuthentication(t *n.Theme, key string, e *deviceAgentEditor, info domain.HarnessInfo, disabled bool) {
	c := n.Current()
	u := v.agentSignIn(key, info.ID)
	initialActive := u != nil && u.initial && u.status.Phase.Active()
	if info.Account != nil && info.Account.Mode == "api" && !initialActive {
		v.agentSystemAPI(t, key, e, info, disabled)
		return
	}
	if agentSignInMethod(key, e, v.agentSignInMethods(key, info)) == domain.SignInAPI {
		v.agentAPIConfiguration(t, key, e, info, disabled)
		return
	}
	if slices.Contains(v.agentSignInMethods(key, info), domain.SignInAPI) {
		v.agentInitialAccount(t, key, e, info, disabled)
		return
	}
	if u != nil {
		u.editor = e
	}

	n.Column().Key("account-authentication").Style(s.Width(s.Fill)).Children(func() {
		identity := ""
		if info.Account != nil {
			identity = info.Account.Identity
			if at := strings.Index(identity, "@"); at > 1 {
				identity = string([]rune(identity[:at])[:1]) + "…" + identity[at:]
			}
			if identity == "" && accountAuthenticated(info.Account) {
				identity = "已登录"
			}
		}

		active := u != nil && u.status.Phase.Active()
		methods := v.agentSignInMethods(key, info)
		method := agentSignInMethod(key, e, methods)
		minor := v.deviceState(key).WorkerMinor
		if key == "" {
			minor = v.sshSetup.Info.Minor
		}
		noReSignIn := accountAuthenticated(info.Account) && info.Installation != nil && info.Installation.NoReSignIn
		canRepair := info.Installation != nil && minor >= 19 && info.Installation.Issue == domain.RuntimeMissing && info.CanRepairRuntime()
		supported := info.Installation != nil && minor >= 19 && slices.Contains(methods, method) && !noReSignIn
		n.Row().Key("auth-actions").Style(s.Width(s.Fill), s.MinHeight(28), s.Gap(6), s.Align(s.Center)).Children(func() {
			caption := identity
			tooltip := ""
			if info.Account != nil {
				tooltip = info.Account.Identity
			}
			if active {
				caption = "正在准备登录"
				if u.repair {
					caption = "正在安装运行环境"
				} else if method == domain.SignInAPI {
					caption = "正在保存配置"
				}
				if setup := u.status.Setup; setup != nil {
					switch setup.Phase {
					case "downloading":
						caption = "正在下载运行环境"
					case "verifying":
						caption = "正在验证运行环境"
					}
				}
				if u.status.Phase == domain.SignInWaiting {
					caption = "等待授权"
				}
			}
			if u != nil && u.status.Message != "" {
				caption = u.status.Message
				tooltip = u.status.Message
			}
			status := func(inset bool) {
				attrs := []s.Attr{s.FontSize(12), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.MinWidth(0), s.SingleLine(true)}
				if inset {
					attrs = append(attrs, s.MarginStart(configurationFieldInset))
				}
				text := n.Text(caption).Key("auth-status").Style(attrs...).ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})
				if tooltip != caption {
					text.Tooltip(tooltip)
				} else {
					text.TooltipTruncated()
				}
			}
			if active || !supported || canRepair {
				if active {
					serviceSpinner(caption, n.Font{Family: t.Font, Size: 12, Weight: 400}, s.Palette.TextMuted).Style(s.MarginStart(configurationFieldInset))
				}
				status(!active)
			}

			if active {
				if u.status.Challenge.URL != "" {
					configurationAction("打开授权页").Style(fadeStyle(160 * time.Millisecond)).Disabled(disabled).OnClick(func() {
						if err := openSignInLink(u.status.Challenge.URL); err != nil {
							u.status.Message = "无法打开授权页"
							v.bump(v.signals().devicesRev, v.signals().welcomeRev)
						}
					})
				}
				if method != domain.SignInAPI || u.repair {
					cancelLabel := "取消登录"
					if u.repair || u.status.Setup != nil && u.status.Phase == domain.SignInStarting {
						cancelLabel = "取消安装"
					}
					configurationAction(cancelLabel).Style(fadeStyle(160 * time.Millisecond)).Disabled(u.pending).OnClick(func() {
						v.sendSignIn(u, "cancel", nil)
					})
				}
			} else {
				if canRepair {
					configurationAction("安装运行环境").Style(fadeStyle(160 * time.Millisecond)).Disabled(disabled || v.Controller == nil).OnClick(func() {
						v.startAgentRuntimeRepair(key, e, info)
					})
				} else if supported {
					n.Row().Key("sign-in-method-control").Style(s.Grow(1), s.MinWidth(0), s.Height(28), s.Gap(6), s.Align(s.Center), fadeStyle(160*time.Millisecond)).Children(func() {
						name := signInMethodLabel(method)
						if len(methods) > 1 {
							trigger := configurationChoiceField("选择登录方式", name, disabled).Style(s.Width(104))
							var choices []menuChoice
							for _, value := range []domain.SignInMethod{domain.SignInBrowser, domain.SignInDeviceCode} {
								value := value
								if slices.Contains(methods, value) {
									label := signInMethodLabel(value)
									choices = append(choices, menuChoice{id: string(value), name: label, checked: method == value, choose: func() {
										e.signInMethod = value
										v.bump(v.signals().devicesRev, v.signals().welcomeRev)
									}})
								}
							}
							v.choiceMenu(t, "sign-in-method:"+key+":"+info.ID, trigger, choices)
						} else {
							n.Text(name).Style(s.FontSize(12), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted), s.MarginStart(configurationFieldInset))
						}
						status(false)
						label := "登录"
						actionLabel := "登录账号"
						if accountAuthenticated(info.Account) {
							label = "重新登录"
						} else if info.Installation.AutoInstall && info.Installation.Issue == domain.RuntimeMissing {
							label = "安装并登录"
							actionLabel = "安装并登录"
						}
						if method == domain.SignInAPI {
							label = "保存"
							actionLabel = "保存 API 配置"
						}
						configurationAction("").Label(actionLabel).Disabled(disabled).Children(func() {
							n.Text(label).Style(s.SingleLine(true)).ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})
						}).OnClick(func() {
							v.startAgentSignIn(key, e, info)
						})
					})
				} else if !noReSignIn && info.Installation != nil && len(info.Installation.SignInCommand) > 0 {
					copiedSig := n.NewSignal(c.Now().Before(e.draft.copiedUntil))
					var copyCancel func()
					n.OnCleanup(func() {
						if copyCancel != nil {
							copyCancel()
						}
					})
					configurationAction("").Label("复制登录命令").Style(s.Width(88), s.Justify(s.Center)).Disabled(disabled).Children(func() {
						n.Text(func() string {
							if copiedSig.Get() {
								return "已复制"
							}
							return "复制登录命令"
						}).Style(s.SingleLine(true)).ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})
					}).OnClick(func() {
						c.WriteClipboard(v.agentLoginCommand(key, info.Installation.SignInCommand))
						e.draft.copiedUntil = c.Now().Add(2 * time.Second)
						copiedSig.Set(true)
						if copyCancel != nil {
							copyCancel()
						}
						copyCancel = c.After(2*time.Second, func() {
							copiedSig.Set(false)
						})
					})
				}
				if !slices.Contains(methods, domain.SignInAPI) {
					configurationAction("重新检测").Style(fadeStyle(160 * time.Millisecond)).Disabled(disabled || v.Controller == nil).OnClick(func() {
						if e.setup {
							v.recheckWelcomeAgent(key, info.ID)
						} else {
							v.recheckAgent(key, info.ID)
						}
					})
				}
			}
		})
		if active && u.status.Setup != nil && u.status.Setup.Phase == "downloading" && u.status.Setup.Total > 0 {
			n.ProgressBar(float64(u.status.Setup.Downloaded)/float64(u.status.Setup.Total)).Key("auth-download").Style(s.Width(s.Fill), s.Height(4), s.Margin(6, 0, 2, 0))
		}
		v.agentManualAuthorization(u, disabled)
		body := n.Column().Key("auth-code").Style(s.Width(s.Fill), s.Overflow(s.Clip))
		var challenge domain.SignInChallenge
		if u != nil {
			challenge = u.status.Challenge
		}
		lastCode := n.NewSignal(challenge.Code)
		n.Watch(func() string {
			v.signals().devicesRev.Get()
			v.signals().welcomeRev.Get()
			curU := v.agentSignIn(key, info.ID)
			if curU != nil {
				return curU.status.Challenge.Code
			}
			return ""
		}, func(code, _ string) {
			if code != "" {
				lastCode.Set(code)
			}
		})
		animatedContentHeight(body, func() bool {
			v.signals().devicesRev.Get()
			v.signals().welcomeRev.Get()
			curU := v.agentSignIn(key, info.ID)
			curActive := curU != nil && curU.status.Phase.Active()
			return curActive && curU.status.Challenge.Code != ""
		}, 180*time.Millisecond, func() {
			copiedSig := n.NewSignal(c.Now().Before(e.draft.copiedUntil))
			var copyCancel func()
			n.OnCleanup(func() {
				if copyCancel != nil {
					copyCancel()
				}
			})
			n.Row().Style(s.Width(s.Fill), s.MinHeight(28), s.Gap(8), s.Align(s.Baseline), s.Margin(8, 0, 0, 0)).Children(func() {
				n.Text(lastCode.Get).Style(s.Font(func() string { return v.signals().appearanceSig.Get().CodeFont }), s.FontSize(13), s.FixedLineHeight(20), s.Grow(1)).Selectable()
				configurationAction("").Label("复制验证码").Style(s.Width(76), s.Justify(s.Center)).Disabled(func() bool {
					return lastCode.Get() == ""
				}).Children(func() {
					n.Text(func() string {
						if copiedSig.Get() {
							return "已复制"
						}
						return "复制验证码"
					}).Style(s.SingleLine(true)).ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})
				}).OnClick(func() {
					code := lastCode.Peek()
					if code == "" {
						return
					}
					c.WriteClipboard(code)
					e.draft.copiedUntil = c.Now().Add(2 * time.Second)
					copiedSig.Set(true)
					if copyCancel != nil {
						copyCancel()
					}
					copyCancel = c.After(2*time.Second, func() {
						copiedSig.Set(false)
					})
				})
			})
		})
	})
}

func (v *View) agentManualAuthorization(u *agentSignInUI, disabled bool) {
	if u == nil || u.status.Phase != domain.SignInWaiting || !u.status.Challenge.ManualCode {
		return
	}
	codeSig := v.stringSignal("signin-manual:"+u.device+":"+u.status.ID, &u.manualCode)
	n.Row().Key("manual-google-auth").Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center), s.Margin(8, 0, 0, 0)).Children(func() {
		ed := textField(codeSig).Placeholder("粘贴授权码或回调地址").Password(true)
		ed.Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Height(configurationControlHeight), s.Padding(4, configurationFieldInset), s.Radius(configurationFieldRadius), s.FontSize(configurationValueSize), s.FixedLineHeight(configurationTextLine), s.Background(s.Palette.Background)).
			Label("授权码").Disabled(disabled || u.pending)
		configurationAction("提交授权").Style(s.NoShrink(true)).Disabled(func() bool {
			return disabled || u.pending || strings.TrimSpace(codeSig.Get()) == ""
		}).OnClick(func() {
			code := codeSig.Peek()
			v.sendSignIn(u, "code", &protocol.SignInInput{ID: u.status.ID, HarnessID: u.status.HarnessID, AuthorizationCode: code})
			if u.pending {
				u.manualCode = ""
				codeSig.Set("")
			}
		})
	})
}

func signInConfigurationMatches(u *agentSignInUI, e *deviceAgentEditor) bool {
	if u.config == nil || e.openID != u.status.HarnessID {
		return false
	}
	options, err := e.draft.options()
	return err == nil && strings.TrimSpace(e.path) == u.config.Executable && (u.config.Options == nil || runtimeOptionsEqual(options, *u.config.Options))
}
func (v *View) signInProfileInfo(key string, e *deviceAgentEditor, info domain.HarnessInfo) domain.HarnessInfo {
	u := v.agentSignIn(key, info.ID)
	if u == nil || u.status.Phase != domain.SignInCompleted || u.status.Profile == nil || !signInConfigurationMatches(u, e) {
		return info
	}
	if u.profileConsumed {
		return info
	}
	if info.Account != nil && u.status.Profile.Account != nil && reflect.DeepEqual(info.Account, u.status.Profile.Account) && info.State == u.status.Profile.State {
		u.profileConsumed = true
		return info
	}

	result := *u.status.Profile
	result.Configured = info.Configured
	return result
}

func agentSignInMethod(key string, e *deviceAgentEditor, methods []domain.SignInMethod) domain.SignInMethod {
	if e.signInMethod != "" && slices.Contains(methods, e.signInMethod) {
		return e.signInMethod
	}
	preferred := domain.SignInBrowser
	if key != "local" {
		preferred = domain.SignInDeviceCode
	}
	if slices.Contains(methods, preferred) {
		return preferred
	}
	for _, value := range []domain.SignInMethod{domain.SignInBrowser, domain.SignInDeviceCode, domain.SignInAPI} {
		if slices.Contains(methods, value) {
			return value
		}
	}
	return ""
}

func (v *View) agentSignInMethods(key string, info domain.HarnessInfo) []domain.SignInMethod {
	if info.Installation == nil {
		return nil
	}
	minor := v.deviceState(key).WorkerMinor
	if key == "" {
		minor = v.sshSetup.Info.Minor
	}
	var methods []domain.SignInMethod
	for _, method := range info.Installation.SignInMethods {
		if method == domain.SignInBrowser && key != "local" && minor < 20 {
			continue
		}
		methods = append(methods, method)
	}
	u := v.agentSignIn(key, info.ID)
	activeInitial := u != nil && u.initial && u.status.Phase.Active()
	if minor >= 21 && info.Installation.APISetup && (activeInitial || info.Account == nil && info.Installation.Issue == domain.RuntimeSignInRequired || info.Account != nil && info.Account.State == "required") {
		methods = append(methods, domain.SignInAPI)
	}
	return methods
}

func signInMethodLabel(method domain.SignInMethod) string {
	switch method {
	case domain.SignInDeviceCode:
		return "验证码授权"
	case domain.SignInAPI:
		return "自定义 API"
	default:
		return "浏览器授权"
	}
}
func (v *View) agentSystemAPI(t *n.Theme, key string, e *deviceAgentEditor, info domain.HarnessInfo, disabled bool) {
	row := deviceConfigRow
	if e.setup {
		row = setupRow
	}
	account := info.Account
	credential := map[string]string{"configured": "已配置", "managed": "由系统管理", "missing": "缺少凭据", "notRequired": "无需凭据"}[account.Credential]
	endpoint := account.Endpoint
	if info.Installation != nil && info.Installation.APIKeyOnly {
		endpoint = ""
	}
	for _, field := range []struct{ label, value string }{{"服务地址", endpoint}, {"默认模型", account.Model}, {"API Key", credential}} {
		if field.value == "" {
			continue
		}
		row(field.label, func() {
			n.Text(field.value).Style(s.Width(s.Fill), s.Padding(4, 8), s.FontSize(12), s.FixedLineHeight(20), s.SingleLine(true)).TooltipTruncated()
		})
	}
	row("", func() {
		n.Row().Style(s.Width(s.Fill), s.Align(s.Baseline)).Children(func() {
			n.Text(info.Error).Style(s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.FontSize(12), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted)).Tooltip(info.Error)
			configurationAction("重新检测").Disabled(disabled || v.Controller == nil).OnClick(func() {
				if e.setup {
					v.recheckWelcomeAgent(key, info.ID)
				} else {
					v.recheckAgent(key, info.ID)
				}
			})
		})
	})
}

func (v *View) agentAPIConfiguration(t *n.Theme, key string, e *deviceAgentEditor, info domain.HarnessInfo, disabled bool) {
	row := deviceConfigRow
	if e.setup {
		row = setupRow
	}
	u := v.agentSignIn(key, info.ID)
	active := u != nil && u.status.Phase.Active()
	if u != nil {
		u.editor = e
	}
	fieldKey := "agent-api:" + key + ":" + info.ID
	endpointSig := v.stringSignal(fieldKey+":endpoint", &e.draft.apiEndpoint)
	v.agentAPIFields(fieldKey, row, &e.draft, disabled || active)
	row("", func() {
		n.Row().Key("api-connection-status").Style(s.Width(s.Fill), s.Height(28), s.Align(s.Baseline), s.Gap(8)).Children(func() {
			caption := ""
			if active {
				caption = "正在连接"
			}
			if u != nil && u.status.Message != "" {
				caption = u.status.Message
			}
			if active {
				serviceSpinner(caption, n.Font{Family: t.Font, Size: 12, Weight: 400}, s.Palette.TextMuted)
			}
			n.Text(caption).Key("caption").Style(s.FontSize(12), s.FixedLineHeight(20), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.TextColor(s.Palette.TextMuted)).TooltipTruncated().ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})
			configurationAction("连接").Label("连接 API").Style(s.MinWidth(64), s.Justify(s.Center)).Disabled(func() bool {
				return disabled || active || strings.TrimSpace(endpointSig.Get()) == ""
			}).OnClick(func() {
				v.startAgentSignIn(key, e, info)
			})
		})
	})
}

func (v *View) agentAPIFields(key string, row func(string, func()), draft *runtimeOptionDraft, disabled bool, onSubmit ...func()) {
	var submitFn func()
	if len(onSubmit) > 0 {
		submitFn = onSubmit[0]
	}
	endpointSig := v.stringSignal(key+":endpoint", &draft.apiEndpoint)
	row("服务地址", func() {
		var field *n.TextInputElement
		field = setupField("API 地址", endpointSig, "https://api.example.com/v1", disabled).OnSubmit(func() {
			if !field.Composing() && submitFn != nil {
				submitFn()
			}
		})
	})
	v.agentAPIKeyField(key, row, draft, disabled, false, onSubmit...)
}

func (v *View) agentAPIKeyField(key string, row func(string, func()), draft *runtimeOptionDraft, disabled, required bool, onSubmit ...func()) {
	var submitFn func()
	if len(onSubmit) > 0 {
		submitFn = onSubmit[0]
	}
	placeholder := "可选"
	if required {
		placeholder = "输入 API Key"
	}
	credSig := v.stringSignal(key+":cred", &draft.apiCredential)
	revealSig := v.boolSignal(key+":reveal", &draft.apiReveal)
	row("API Key", func() {
		n.Column().Style(s.Width(s.Fill), s.Height(configurationControlHeight)).Children(func() {
			var field *n.TextInputElement
			field = configurationTextField(credSig).
				Placeholder(placeholder).
				Password(func() bool { return !revealSig.Get() }).
				OnSubmit(func() {
					if !field.Composing() && submitFn != nil {
						submitFn()
					}
				})
			field.Style(s.Padding(4, 36, 4, 8)).Label("输入 API Key").Disabled(disabled)
			iconButton(modelEye, "显示 API Key").Label(func() string {
				if revealSig.Get() {
					return "隐藏 API Key"
				}
				return "显示 API Key"
			}).Style(s.Position(s.Absolute), s.Right(0), s.Top(0)).Disabled(disabled).OnClick(func() {
				next := !revealSig.Peek()
				draft.apiReveal = next
				revealSig.Set(next)
			})
		})
	})
}

func (v *View) agentConnectionMode(t *n.Theme, key string, e *deviceAgentEditor, info domain.HarnessInfo, disabled bool) {
	method := agentSignInMethod(key, e, v.agentSignInMethods(key, info))
	u := v.agentSignIn(key, info.ID)
	active := u != nil && u.status.Phase.Active()
	selected := "account"
	if method == domain.SignInAPI {
		selected = "api"
	}
	modeSig := n.NewSignal(selected)
	n.Watch(modeSig.Get, func(next, prev string) {
		if next == prev {
			return
		}
		e.signInMethod = ""
		if next == "api" {
			e.signInMethod = domain.SignInAPI
		}
		e.draft.login = true
		v.bump(v.signals().devicesRev, v.signals().welcomeRev)
	})
	configurationTabs(modeSig, []configurationTabItem{{ID: "account", Label: "账号授权"}, {ID: "api", Label: "自定义 API"}}, configurationSegmented, disabled || active)
}

// Initial setup retains its method row while authorization progresses below.
func (v *View) agentInitialAccount(t *n.Theme, key string, e *deviceAgentEditor, info domain.HarnessInfo, disabled bool) {
	c := n.Current()
	methods := v.agentSignInMethods(key, info)
	method := agentSignInMethod(key, e, methods)
	u := v.agentSignIn(key, info.ID)
	if u != nil {
		u.editor = e
	}
	active := u != nil && u.status.Phase.Active()
	n.Column().Style(s.Width(s.Fill)).Children(func() {
		n.Row().Style(s.Width(s.Fill), s.Height(28), s.Gap(8), s.Align(s.Baseline)).Children(func() {
			name := signInMethodLabel(method)
			trigger := configurationChoiceField("选择登录方式", name, disabled || active).Style(s.Width(112))
			var choices []menuChoice
			for _, value := range []domain.SignInMethod{domain.SignInBrowser, domain.SignInDeviceCode} {
				value := value
				if slices.Contains(methods, value) {
					choices = append(choices, menuChoice{id: string(value), name: signInMethodLabel(value), checked: value == method, choose: func() {
						e.signInMethod = value
						v.bump(v.signals().devicesRev, v.signals().welcomeRev)
					}})
				}
			}
			v.choiceMenu(t, "sign-in-method:"+key+":"+info.ID, trigger, choices)
			n.Spacer().Style(s.Grow(1))
			configurationAction("登录").Label("登录账号").Disabled(disabled || active).OnClick(func() {
				v.startAgentSignIn(key, e, info)
			})
		})
		body := n.Column().Key("initial-auth-progress").Style(s.Width(s.Fill), s.Overflow(s.Clip))
		lastMsg := n.NewSignal("")
		lastCode := n.NewSignal("")
		readAuth := func() (bool, string, domain.SignInChallenge, *agentSignInUI) {
			v.signals().devicesRev.Get()
			v.signals().welcomeRev.Get()
			curU := v.agentSignIn(key, info.ID)
			curActive := curU != nil && curU.status.Phase.Active()
			msg := ""
			if curActive {
				msg = "正在准备登录"
				if curU.status.Phase == domain.SignInWaiting {
					msg = "等待授权"
				}
			}
			if curU != nil && curU.status.Message != "" {
				msg = curU.status.Message
			}
			ch := domain.SignInChallenge{}
			if curU != nil {
				ch = curU.status.Challenge
			}
			return curActive, msg, ch, curU
		}
		n.Watch(func() [2]string {
			_, msg, ch, _ := readAuth()
			return [2]string{msg, ch.Code}
		}, func(vals, _ [2]string) {
			if vals[0] != "" {
				lastMsg.Set(vals[0])
			}
			if vals[1] != "" {
				lastCode.Set(vals[1])
			}
		})
		animatedContentHeight(body, func() bool {
			curActive, msg, _, _ := readAuth()
			return curActive || msg != ""
		}, 180*time.Millisecond, func() {
			n.DynamicOn(func() struct {
				rev uint64
				msg string
			} {
				return struct {
					rev uint64
					msg string
				}{rev: v.signals().devicesRev.Get() + v.signals().welcomeRev.Get(), msg: lastMsg.Get()}
			}, func(struct {
				rev uint64
				msg string
			}) {
				var curActive bool
				var ch domain.SignInChallenge
				var curU *agentSignInUI
				n.Untrack(func() bool {
					curActive, _, ch, curU = readAuth()
					return true
				})
				theme := c.Theme()
				n.Row().Style(s.Width(s.Fill), s.MinHeight(28), s.Gap(8), s.Align(s.Baseline), s.Margin(8, 0, 0, 0)).Children(func() {
					if curActive {
						serviceSpinner(lastMsg.Peek(), n.Font{Family: theme.Font, Size: 12, Weight: 400}, s.Palette.TextMuted)
					}
					n.Text(lastMsg.Get).Key("caption").Style(s.FontSize(12), s.FixedLineHeight(20), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.TextColor(s.Palette.TextMuted)).TooltipTruncated().ContentTransition(n.ContentTransition{Animation: motionAnimation(160 * time.Millisecond)})
					if curActive && curU != nil {
						if ch.URL != "" {
							configurationAction("打开授权页").Disabled(disabled).OnClick(func() {
								if openSignInLink(ch.URL) != nil {
									curU.status.Message = "无法打开授权页"
									v.bump(v.signals().devicesRev, v.signals().welcomeRev)
								}
							})
						}
						configurationAction("取消登录").Disabled(curU.pending).OnClick(func() {
							v.sendSignIn(curU, "cancel", nil)
						})
					}
				})
				v.agentManualAuthorization(curU, disabled)
			})
			challengeBody := n.Column().Key("initial-auth-code").Style(s.Width(s.Fill), s.Overflow(s.Clip))
			animatedContentHeight(challengeBody, func() bool {
				curActive, _, ch, _ := readAuth()
				return curActive && ch.Code != ""
			}, 180*time.Millisecond, func() {
				copiedSig := n.NewSignal(c.Now().Before(e.draft.copiedUntil))
				var copyCancel func()
				n.OnCleanup(func() {
					if copyCancel != nil {
						copyCancel()
					}
				})
				n.Row().Style(s.Width(s.Fill), s.Height(32), s.Gap(8), s.Align(s.Baseline)).Children(func() {
					n.Text(lastCode.Get).Style(s.Font(func() string { return v.signals().appearanceSig.Get().CodeFont }), s.FontSize(13), s.FixedLineHeight(20), s.Grow(1)).Selectable()
					configurationAction("").Label("复制验证码").Disabled(func() bool {
						return lastCode.Get() == ""
					}).Children(func() {
						n.Text(func() string {
							if copiedSig.Get() {
								return "已复制"
							}
							return "复制"
						}).Style(s.SingleLine(true))
					}).OnClick(func() {
						code := lastCode.Peek()
						if code == "" {
							return
						}
						c.WriteClipboard(code)
						e.draft.copiedUntil = c.Now().Add(2 * time.Second)
						copiedSig.Set(true)
						if copyCancel != nil {
							copyCancel()
						}
						copyCancel = c.After(2*time.Second, func() {
							copiedSig.Set(false)
						})
					})
				})
			})
		})
	})
}
