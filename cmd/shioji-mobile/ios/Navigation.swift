import UIKit
import QuartzCore
import UserNotifications
import QuickLook
import SafariServices
import UniformTypeIdentifiers

final class ShiojiUIKit: NSObject, MyGoPlugin, UIAdaptivePresentationControllerDelegate, UITabBarControllerDelegate, SFSafariViewControllerDelegate {
    private let composeTabID = "shioji.compose"
    private var forms: [Int: UINavigationController] = [:]
    private var sessionSearch: SessionSearchBar?
    private let keyboardTiming = KeyboardTiming()
    private var tabRoots: [UIViewController] = []
    private var reduceTabMotion = false
    private var effectiveReduceMotion: Bool {
        reduceTabMotion || UIAccessibility.isReduceMotionEnabled
    }
    private let rowMenus = NSMapTable<UIView, RowContextMenus>.weakToStrongObjects()
    private var forwardedPage: (browser: SFSafariViewController, close: PluginReply)?
    private let linkExporter = LinkExporter()
    private let dictation = ComposerDictation()
    private let composerPhotoPicker = ComposerPhotoPicker()
    private var split: SessionSplitController?
    private weak var tabs: UITabBarController?
    private var padDock: GlassTabDock?
    private var portraitRail: PortraitTabRail?
    private var padBarRevision = 0
    private weak var returningTabBar: ReturningTabBar?
    private var canvasColor = UIColor.systemBackground
    private var sidebarColor = UIColor.secondarySystemBackground
    private var secondaryInk = UIColor.secondaryLabel
    private var titleSize: CGFloat?
    private var scopeSize: CGFloat?
    private var titleGap: CGFloat = 4

    override init() {
        super.init()
        NotificationCenter.default.addObserver(self, selector: #selector(sceneWillDeactivate(_:)),
                                               name: UIScene.willDeactivateNotification, object: nil)
    }

    @objc private func sceneWillDeactivate(_ notification: Notification) {
        guard let scene = notification.object as? UIWindowScene else { return }
        // Dismiss before the scene is captured for the app switcher.
        for window in scene.windows {
            window.endEditing(true)
        }
    }

    func call(_ method: String, _ args: [String: Any], _ reply: @escaping PluginReply) {
        switch method {
        case "configureHome":
            guard let id = args["home"] as? Int, let home = controller(id) else {
                reply(.failure(PluginFailure("MissingHome", "找不到会话主页")))
                return
            }
            if let appearance = args["appearance"] as? [String: Any] {
                canvasColor = Self.adaptiveColor(appearance["canvas"], fallback: .systemBackground)
                sidebarColor = Self.adaptiveColor(appearance["sidebar"], fallback: .secondarySystemBackground)
                secondaryInk = Self.adaptiveColor(appearance["secondary"], fallback: .secondaryLabel)
                titleSize = (appearance["titleSize"] as? NSNumber).map { CGFloat($0.doubleValue) }
                scopeSize = (appearance["scopeSize"] as? NSNumber).map { CGFloat($0.doubleValue) }
                if let gap = appearance["titleGap"] as? NSNumber {
                    titleGap = CGFloat(gap.doubleValue)
                }
            }
            home.navigationItem.title = ""
            configureHomeNavigation(home)
            sidebarBackground(for: home, wide: false)
            tabs = home.tabBarController
            Host.shared.root.view.backgroundColor = canvasColor
            keyboardTiming.attach(to: Host.shared.root.view)
            Host.shared.root.keyboardAnimationChanged = { [weak self] from, to, bottom, duration, curve in
                guard let self else { return }
                self.keyboardTiming.animate(from: from, to: to, bottom: bottom, duration: duration, curve: curve, reduceMotion: self.effectiveReduceMotion)
            }
            tabs?.view.backgroundColor = canvasColor
            tabs?.tabBar.tintColor = .label
            reduceTabMotion = args["reduceMotion"] as? Bool == true
            tabs?.delegate = self
            home.navigationItem.largeTitleDisplayMode = .never
            home.navigationItem.backButtonDisplayMode = .minimal
            for key in ["devices", "settings"] {
                if let id = args[key] as? Int, let root = controller(id) {
                    root.navigationItem.largeTitleDisplayMode = .never
                    root.navigationItem.backButtonDisplayMode = .minimal
                    configureInlineBar(root)
                }
            }
            let pencil = (args["composeIcon"] as? String)
                .flatMap { Data(base64Encoded: $0) }
                .flatMap { UIImage(data: $0, scale: 3)?.withRenderingMode(.alwaysTemplate) }
            let items = tabs?.tabBar.items ?? []
            if tabs?.traitCollection.userInterfaceIdiom == .phone, let pencil {
                alignPhoneTabIcons(items, to: pencil)
            }
            if let detailID = args["detail"] as? Int, let detail = controller(detailID) {
                let dock = GlassTabDock(items: items, pencil: pencil)
                dock.isHidden = true
                dock.onTap = { index in PluginHost.emit("shiojiUIKit", "padTab", index) }
                dock.install(in: home.view)
                padDock = dock
                let rail = PortraitTabRail(items: items, pencil: pencil, canvas: sidebarColor)
                portraitRail = rail
                rail.onTap = { [weak self] index in self?.tapRail(index) }
                rail.onChange = { [weak self] visible in
                    guard let self, let tabs = self.tabs else { return }
                    for case let nav as UINavigationController in tabs.viewControllers ?? [] {
                        (nav.viewControllers.first as? WindowController)?.keepsTabBarHidden = visible
                    }
                    PluginHost.emit("shiojiUIKit", "portraitRail", visible)
                    if #unavailable(iOS 26.0) {
                        PluginHost.emit("shiojiUIKit", "prominentCompose", visible)
                    }
                    if !visible && (tabs.view.superview?.bounds.width ?? 0) >= 840 {
                        tabs.selectedIndex = 0
                    }
                    self.syncSplitTabs()
                }
                if let tabs { rail.install(beside: tabs) }
                installSplit(home: home, detail: detail, minimumWidth: args["minimumWidth"] as? Double ?? 840)
            }
            // Compact iPad windows keep their icon-only system tab bar.
            if #available(iOS 26.0, *), let tabs {
                installComposeTab(in: tabs, image: pencil)
            } else if tabs?.traitCollection.userInterfaceIdiom != .phone {
                for item in items {
                    item.accessibilityLabel = item.title
                    item.title = nil
                }
            }
            installNavigationShortcuts(args["shortcuts"] as? [[String: Any]] ?? [])
            reply(.success(nil))
        case "search":
            if let id = args["home"] as? Int {
                let values = args["anchor"] as? [Double]
                let anchor = values.flatMap { v -> CGRect? in
                    guard v.count == 4, v[2] > 0, v[3] > 0 else { return nil }
                    return CGRect(x: v[0], y: v[1], width: v[2], height: v[3])
                }
                openSearch(home: id, toggle: args["toggle"] as? Bool == true, anchor: anchor,
                           reduceMotion: args["reduceMotion"] as? Bool == true)
            }
            reply(.success(nil))
        case "closeSearch":
            sessionSearch?.close()
            reply(.success(nil))
        case "configurePage":
            if let id = args["window"] as? Int, let page = controller(id) {
                page.hidesBottomBarWhenPushed = true
                page.navigationItem.backButtonDisplayMode = .minimal
                configureInlineBar(page)
                if args["slideTabBarWithRoot"] as? Bool == true, let screen = page as? WindowController {
                    if #available(iOS 26.0, *), args["title"] != nil {
                        // The virtual transcript clips below the bar. Mirroring its
                        // scroll to the tail must not add a backdrop to the header.
                        screen.titles?.topEdgeEffect.isHidden = true
                    }
                    screen.preparePushFromRoot = { [weak self] nav in
                        self?.prepareDepartingTabBar(in: nav)
                    }
                    screen.alongsideReturnToRoot = { [weak self] nav, transition in
                        self?.returnTabBarWithPage(in: nav, alongside: transition)
                    }
                }
                if let title = args["title"] as? String {
                    setConversationTitle(title, subtitle: args["subtitle"] as? String ?? "", inlineScope: args["inlineScope"] as? Bool == true,
                                     reduceMotion: args["reduceMotion"] as? Bool == true, on: page)
                }
                if #available(iOS 26.0, *), args["commit"] as? Bool == true,
                   let button = page.navigationItem.rightBarButtonItem {
                    button.style = .prominent
                    button.tintColor = .label
                }
            }
            reply(.success(nil))
        case "dictation":
            dictation.command(args)
            reply(.success(nil))
        case "composerAttachments":
            guard let id = args["window"] as? Int, let page = controller(id), let container = page.viewIfLoaded,
                  container.window != nil, page.presentedViewController == nil,
                  let anchor = args["rect"] as? [Double], anchor.count == 4 else {
                reply(.success(nil))
                return
            }
            let photoLimit = args["photoLimit"] as? Int ?? 0
            let menu = ComposerAttachmentMenu(appearance: container.traitCollection, dictation: args["dictation"] as? Bool == true, pickPhoto: { [weak page, composerPhotoPicker] completion in
                guard let page else {
                    completion(.success(nil))
                    return
                }
                composerPhotoPicker.present(from: page, limit: photoLimit, reply: completion)
            }, reply: reply)
            if let presentation = menu.popoverPresentationController {
                presentation.delegate = menu
                presentation.backgroundColor = menu.surfaceColor
                presentation.sourceView = container
                let rect = CGRect(x: anchor[0], y: anchor[1], width: anchor[2], height: anchor[3])
                presentation.sourceRect = rect.intersection(container.bounds).isEmpty ? container.bounds : rect
                presentation.permittedArrowDirections = [.down, .up]
            }
            page.present(menu, animated: true)
        case "reorderNavigation":
            guard let id = args["home"] as? Int, let page = controller(id),
                  page.viewIfLoaded?.window != nil, page.navigationController?.topViewController === page,
                  page.presentedViewController == nil, page.navigationController?.presentedViewController == nil,
                  let title = args["title"] as? String, let rows = args["rows"] as? [[String: Any]],
                  rows.count > 1 else {
                reply(.success(nil))
                return
            }
            let ordering = NavigationOrdering(title: title, rows: rows, reply: reply)
            let form = UINavigationController(rootViewController: ordering)
            form.modalPresentationStyle = .formSheet
            form.preferredContentSize = CGSize(width: 500, height: min(560, max(240, 100 + CGFloat(rows.count) * 54)))
            form.view.tintColor = .label
            form.presentationController?.delegate = ordering
            page.present(form, animated: true)
        case "rowContextMenus":
            if let id = args["window"] as? Int, let page = controller(id),
               let sequence = args["sequence"] as? Int, let view = page.view {
                let menus = rowMenus.object(forKey: view) ?? RowContextMenus(view: view, window: id, canvasColor: canvasColor)
                menus.canvasColor = canvasColor
                rowMenus.setObject(menus, forKey: view)
                ((page as? WindowController)?.window as? SurfaceWindow)?.rowAccessibilityActions = { [weak menus] node in
                    menus?.accessibilityActions(node: node)
                }
                menus.update(sequence: sequence,
                             rows: args["rows"] as? [[String: Any]] ?? [],
                             excluded: args["excluded"] as? [[Double]] ?? [])
            }
            reply(.success(nil))
        case "mountContextPreview":
            if let id = args["window"] as? Int, let view = controller(id)?.viewIfLoaded,
               let previewID = args["preview"] as? Int, let preview = controller(previewID),
               let request = args["request"] as? String {
                rowMenus.object(forKey: view)?.mountPreview(preview, request: request)
            }
            reply(.success(nil))
        case "fitContextPreview":
            if let id = args["window"] as? Int, let view = controller(id)?.viewIfLoaded,
               let request = args["request"] as? String, let height = args["height"] as? Double {
                rowMenus.object(forKey: view)?.fitPreview(height: height, request: request)
            }
            reply(.success(nil))
        case "confirmArchiveDeletion", "confirmStorageCleanup", "confirmWorkspaceArchive", "confirmDevicePathRemoval", "confirmAction":
            guard let id = args["window"] as? Int, let page = controller(id),
                  page.viewIfLoaded?.window != nil,
                  (page.navigationController == nil || page.navigationController?.topViewController === page),
                  let title = args["title"] as? String, let detail = args["detail"] as? String else {
                if method == "confirmStorageCleanup" {
                    reply(.failure(PluginFailure("StoragePageInactive", "当前设备诊断页未处于前台")))
                } else {
                    reply(.success(false))
                }
                return
            }
            let alert = UIAlertController(title: title, message: detail, preferredStyle: .alert)
            let cancel = UIAlertAction(title: "取消", style: .cancel) { _ in reply(.success(false)) }
            alert.addAction(cancel)
            let action: String
            let style: UIAlertAction.Style
            switch method {
            case "confirmStorageCleanup":
                action = "清理缓存"
                style = .destructive
            case "confirmWorkspaceArchive":
                action = "归档工作区"
                style = .default
            case "confirmDevicePathRemoval":
                action = "移除连接"
                style = .destructive
            case "confirmAction":
                action = args["confirmTitle"] as? String ?? "确认"
                style = (args["destructive"] as? Bool == true) ? .destructive : .default
            default:
                action = "彻底删除"
                style = .destructive
            }
            alert.addAction(UIAlertAction(title: action, style: style) { _ in
                reply(.success(true))
            })
            alert.preferredAction = cancel
            alert.view.tintColor = .label
            PluginHost.present(alert)
        case "conversationTitle":
            if let id = args["window"] as? Int, let page = controller(id), let title = args["title"] as? String {
                setConversationTitle(title, subtitle: args["subtitle"] as? String ?? "", inlineScope: args["inlineScope"] as? Bool == true,
                                     reduceMotion: args["reduceMotion"] as? Bool == true, on: page)
            }
            reply(.success(nil))
        case "toggleSidebar":
            if let split, !split.isCollapsed {
                if split.displayMode == .secondaryOnly {
                    split.show(.primary)
                } else {
                    split.hide(.primary)
                }
            }
            reply(.success(nil))
        case "showSidebar":
            if let split, !split.isCollapsed, split.displayMode == .secondaryOnly {
                split.show(.primary)
            }
            reply(.success(nil))
        case "hideSidebar":
            if let split, !split.isCollapsed, split.displayMode != .secondaryOnly {
                split.hide(.primary)
            }
            reply(.success(nil))
        case "padBar":
            if let revision = args["revision"] as? Int, revision > padBarRevision, let index = args["index"] as? Int {
                padBarRevision = revision
                padDock?.select(index, disabled: args["disabled"] as? Bool == true)
                padDock?.isHidden = split?.wideLayout != true || args["hidden"] as? Bool == true
            }
            reply(.success(nil))
        case "promoteDraft":
            if let id = args["window"] as? Int, let page = controller(id) as? WindowController {
                promoteDraft(page)
            }
            reply(.success(nil))
        case "selectTab":
            if let index = args["index"] as? Int {
                selectTab(index)
            }
            reply(.success(nil))
        case "tabMotion":
            reduceTabMotion = args["reduceMotion"] as? Bool == true
            reply(.success(nil))
        case "attentionSource":
            guard let id = args["window"] as? Int, shortcutSource(allowDraft: true)?.window.id == id else {
                reply(.success(false))
                return
            }
            if args["navigate"] as? Bool == true {
                selectTab(0)
            }
            reply(.success(true))
        case "resetDeviceNavigation":
            for (formID, form) in forms {
                if !form.isBeingDismissed {
                    form.dismiss(animated: false)
                }
                formDismissed(formID)
            }
            for id in args["roots"] as? [Int] ?? [] {
                if let root = controller(id) {
                    root.navigationController?.popToViewController(root, animated: false)
                }
            }
            reply(.success(nil))
        case "showPage":
            if let id = args["window"] as? Int, let page = controller(id) {
                page.navigationController?.popToViewController(page, animated: !effectiveReduceMotion)
            }
            reply(.success(nil))
        case "tabsHidden":
            if let hidden = args["hidden"] as? Bool, let tabs {
                let animated = !effectiveReduceMotion && (args["reduceMotion"] as? Bool != true)
                if #available(iOS 18.0, *) {
                    tabs.setTabBarHidden(hidden || shouldHideSplitTabs, animated: animated)
                } else {
                    tabs.tabBar.isHidden = hidden || shouldHideSplitTabs
                }
            }
            reply(.success(nil))
        case "popPage":
            if let id = args["window"] as? Int, let page = controller(id),
               let nav = page.navigationController,
               let index = nav.viewControllers.firstIndex(of: page), index > 0 {
                nav.popToViewController(nav.viewControllers[index - 1], animated: false)
            }
            reply(.success(nil))
        case "presentForm":
            guard let id = args["window"] as? Int, let page = controller(id) else {
                reply(.failure(PluginFailure("MissingForm", "找不到新建会话页面")))
                return
            }
            let title = args["title"] as? String
            let hideBar = args["hideBar"] as? Bool == true
            page.title = title ?? "新建会话"
            page.navigationItem.largeTitleDisplayMode = .never
            page.view.backgroundColor = canvasColor
            if let screen = page as? WindowController {
                screen.barAtRoot = !hideBar
                screen.window.backgroundColor = canvasColor
            }
            let form = UINavigationController(rootViewController: page)
            form.view.backgroundColor = canvasColor
            if hideBar {
                form.setNavigationBarHidden(true, animated: false)
            }
            if args["presentationStyle"] as? String == "pageSheet" {
                form.modalPresentationStyle = .pageSheet
            } else {
                form.modalPresentationStyle = .formSheet
            }
            let sheetWidth = (args["width"] as? NSNumber).map { CGFloat($0.doubleValue) } ?? (title == nil ? 590 : 460)
            let sheetHeight = (args["height"] as? NSNumber).map { CGFloat($0.doubleValue) } ?? 540
            form.preferredContentSize = CGSize(width: sheetWidth, height: sheetHeight)
            if title != nil, page.traitCollection.userInterfaceIdiom == .phone,
               let sheet = form.sheetPresentationController {
                sheet.detents = [.medium(), .large()]
                sheet.prefersGrabberVisible = true
            }
            if !hideBar {
                let closeTitle = (args["closeTitle"] as? String) ?? (title == nil ? "取消" : "关闭")
                page.navigationItem.leftBarButtonItem = UIBarButtonItem(title: closeTitle, primaryAction: UIAction { [weak self] _ in
                    self?.dismissForm(id)
                })
            }
            forms[id] = form
            PluginHost.present(form)
            form.presentationController?.delegate = self
            reply(.success(nil))
        case "notificationSettings":
            UNUserNotificationCenter.current().getNotificationSettings { settings in
                let authorization: String
                switch settings.authorizationStatus {
                case .authorized, .provisional, .ephemeral: authorization = "allowed"
                case .denied: authorization = "denied"
                default: authorization = "undetermined"
                }
                DispatchQueue.main.async { reply(.success(["authorization": authorization])) }
            }
        case "authorizeNotifications":
            UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .sound, .badge]) { allowed, error in
                DispatchQueue.main.async {
                    if let error {
                        reply(.failure(PluginFailure("NotificationAuthorizationFailed", error.localizedDescription)))
                    } else if allowed {
                        reply(.success(nil))
                    } else {
                        reply(.failure(PluginFailure("NotificationsDenied", "请在系统设置中允许 Shioji 通知")))
                    }
                }
            }
        case "quickLook", "openSystemFile":
            guard let id = args["window"] as? Int, let page = controller(id),
                  page.viewIfLoaded?.window != nil, page.presentedViewController == nil,
                  page.navigationController == nil || page.navigationController?.topViewController === page,
                  let path = args["path"] as? String, let name = args["name"] as? String,
                  let mime = args["mime"] as? String else {
                reply(.success(nil))
                return
            }
            do {
                let preview = try AttachmentPreview(stagedFile: URL(fileURLWithPath: path), name: name, mime: mime)
                if method == "openSystemFile", let url = preview.previewController(preview, previewItemAt: 0).previewItemURL {
                    let sheet = UIActivityViewController(activityItems: [url], applicationActivities: nil)
                    sheet.completionWithItemsHandler = { [preview] _, _, _, _ in _ = preview }
                    sheet.popoverPresentationController?.sourceView = page.view
                    sheet.popoverPresentationController?.sourceRect = CGRect(x: page.view.bounds.midX, y: page.view.bounds.midY, width: 1, height: 1)
                    page.present(sheet, animated: true)
                    reply(.success(true))
                    return
                }
                guard preview.canShowItem else {
                    reply(.success(false))
                    return
                }
                let navigation = UINavigationController(rootViewController: preview)
                preview.navigationItem.leftBarButtonItem = UIBarButtonItem(systemItem: .close, primaryAction: UIAction { [weak navigation] _ in
                    navigation?.dismiss(animated: true)
                })
                preview.navigationItem.leftBarButtonItem?.accessibilityIdentifier = "shioji-close-quick-look"
                if #available(iOS 18.0, *), !UIAccessibility.isReduceMotionEnabled,
                   let rectMap = args["sourceRect"] as? [String: Any],
                   let rx = (rectMap["x"] as? NSNumber)?.doubleValue,
                   let ry = (rectMap["y"] as? NSNumber)?.doubleValue,
                   let rw = (rectMap["w"] as? NSNumber)?.doubleValue,
                   let rh = (rectMap["h"] as? NSNumber)?.doubleValue,
                   rw > 4, rh > 4 {
                    let anchor = UIView(frame: CGRect(x: rx, y: ry, width: rw, height: rh))
                    anchor.isUserInteractionEnabled = false
                    anchor.backgroundColor = .clear
                    anchor.layer.cornerRadius = 8
                    anchor.clipsToBounds = true
                    page.view.addSubview(anchor)
                    preview.onDeinit = { [weak anchor] in
                        DispatchQueue.main.async { anchor?.removeFromSuperview() }
                    }
                    navigation.preferredTransition = .zoom { _ in anchor }
                } else {
                    navigation.modalPresentationStyle = .fullScreen
                }
                page.present(navigation, animated: true)
            } catch {
                reply(.failure(PluginFailure("AttachmentPreviewUnavailable", "无法预览此附件")))
                return
            }
            reply(.success(true))
        case "beginLinkExport":
            guard let window = args["window"] as? Int, let page = controller(window), let id = args["id"] as? String else {
                reply(.failure(PluginFailure("MissingExportSource", "找不到链接所属页面")))
                return
            }
            linkExporter.begin(id: id, from: page, reply: reply)
        case "finishLinkExport":
            guard let id = args["id"] as? String else {
                reply(.failure(PluginFailure("MissingExportID", "无法完成文件保存")))
                return
            }
            linkExporter.finish(id: id, path: args["path"] as? String, problem: args["problem"] as? String, reply: reply)
        case "openForwardedPage":
            guard forwardedPage == nil, let id = args["window"] as? Int, let page = controller(id),
                  let nav = page.navigationController, nav.topViewController === page,
                  page.viewIfLoaded?.window != nil, nav.presentedViewController == nil,
                  let address = args["url"] as? String, let destination = URL(string: address),
                  destination.scheme == "http" || destination.scheme == "https",
                  destination.host == "127.0.0.1", destination.port != nil, destination.user == nil else {
                reply(.failure(PluginFailure("ForwardedPageUnavailable", "无法打开此网页，请重试")))
                return
            }
            let browser = SFSafariViewController(url: destination)
            browser.dismissButtonStyle = .done
            browser.delegate = self
            forwardedPage = (browser, reply)
            nav.present(browser, animated: true)
        case "openAgentAuthorization":
            guard let id = args["window"] as? Int, let page = controller(id),
                  let nav = page.navigationController, nav.topViewController === page,
                  page.viewIfLoaded?.window != nil, nav.presentedViewController == nil,
                  let address = args["url"] as? String, let destination = URL(string: address),
                  destination.scheme == "https", let host = destination.host, !host.isEmpty, destination.user == nil else {
                reply(.failure(PluginFailure("AuthorizationUnavailable", "无法打开授权页，请重试")))
                return
            }
            let browser = SFSafariViewController(url: destination)
            browser.dismissButtonStyle = .done
            nav.present(browser, animated: true)
            reply(.success(nil))
        case "openNotificationSettings", "openAppSettings":
            let address = method == "openAppSettings" ? UIApplication.openSettingsURLString : UIApplication.openNotificationSettingsURLString
            guard let url = URL(string: address) else {
                reply(.failure(PluginFailure("NotificationSettingsUnavailable", "无法打开系统通知设置")))
                return
            }
            UIApplication.shared.open(url) { opened in
                if opened {
                    reply(.success(nil))
                } else {
                    reply(.failure(PluginFailure("NotificationSettingsUnavailable", "无法打开系统通知设置")))
                }
            }
        case "dismissForm":
            if let id = args["window"] as? Int { dismissForm(id) }
            reply(.success(nil))
        case "configureTerminalPage":
            guard let id = args["window"] as? Int, let page = controller(id) else {
                reply(.failure(PluginFailure("MissingPage", "找不到远程终端页面")))
                return
            }
            let bgColor = Self.adaptiveColor(args["background"], fallback: canvasColor)
            page.hidesBottomBarWhenPushed = true
            page.navigationItem.backButtonDisplayMode = .minimal
            page.navigationItem.largeTitleDisplayMode = .never
            configureInlineBar(page, background: bgColor)
            let title = args["title"] as? String ?? "远程终端"
            let subtitle = args["subtitle"] as? String ?? ""
            let status = args["status"] as? String ?? "connecting"
            setTerminalTitle(title, subtitle: subtitle, status: status, windowID: id, on: page)
            setTerminalMenuButton(windowID: id, iconBase64: args["moreIcon"] as? String, on: page)
            reply(.success(nil))
        case "updateTerminalTitle":
            if let id = args["window"] as? Int, let page = controller(id) {
                let title = args["title"] as? String ?? "远程终端"
                let subtitle = args["subtitle"] as? String ?? ""
                let status = args["status"] as? String ?? "connecting"
                setTerminalTitle(title, subtitle: subtitle, status: status, windowID: id, on: page)
            }
            reply(.success(nil))
        default:
            reply(.failure(PluginFailure("UnknownMethod", method)))
        }
    }

    func safariViewControllerDidFinish(_ controller: SFSafariViewController) {
        if let page = forwardedPage, page.browser === controller {
            forwardedPage = nil
            page.close(.success(nil))
        }
    }

    private static func adaptiveColor(_ value: Any?, fallback: UIColor) -> UIColor {
        guard let rgb = value as? [Int], rgb.count == 2 else { return fallback }
        let tones = rgb.map { value in
            UIColor(red: CGFloat((value >> 16) & 255) / 255,
                    green: CGFloat((value >> 8) & 255) / 255,
                    blue: CGFloat(value & 255) / 255, alpha: 1)
        }
        return UIColor { $0.userInterfaceStyle == .dark ? tones[1] : tones[0] }
    }

    private func scaledFont(_ size: CGFloat?, style: UIFont.TextStyle, weight: UIFont.Weight = .regular) -> UIFont {
        guard let size else { return UIFont.preferredFont(forTextStyle: style) }
        return UIFontMetrics(forTextStyle: style).scaledFont(for: .systemFont(ofSize: size, weight: weight))
    }

    private func setConversationTitle(_ title: String, subtitle: String, inlineScope: Bool, reduceMotion: Bool = false, on page: UIViewController) {
        let noMotion = reduceMotion || effectiveReduceMotion
        if let view = page.navigationItem.titleView as? ConversationTitleStack,
           (view.axis == .horizontal) == inlineScope,
           let label = view.arrangedSubviews.first as? UILabel {
            if label.text != title {
                if noMotion {
                    label.text = title
                } else {
                    UIView.transition(with: label, duration: 0.16, options: [.transitionCrossDissolve, .beginFromCurrentState, .allowUserInteraction]) {
                        label.text = title
                    }
                }
            }
            let existingScope = view.arrangedSubviews.dropFirst().first as? ConversationScopeStack
            let currentSubtitle = existingScope?.arrangedSubviews.last.flatMap({ $0 as? UILabel })?.text ?? ""
            if currentSubtitle != subtitle {
                if subtitle.isEmpty {
                    if let existingScope {
                        existingScope.removeFromSuperview()
                    }
                } else if let existingScope, let caption = existingScope.arrangedSubviews.last as? UILabel {
                    if noMotion {
                        caption.text = subtitle
                    } else {
                        UIView.transition(with: caption, duration: 0.16, options: [.transitionCrossDissolve, .beginFromCurrentState, .allowUserInteraction]) {
                            caption.text = subtitle
                        }
                    }
                } else {
                    let caption = UILabel()
                    caption.text = subtitle
                    caption.font = scaledFont(scopeSize, style: .caption2)
                    caption.textColor = secondaryInk
                    caption.adjustsFontForContentSizeCategory = true
                    caption.lineBreakMode = inlineScope ? .byTruncatingMiddle : .byTruncatingTail
                    caption.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
                    let display = UIImageView(image: UIImage(systemName: "display", withConfiguration: UIImage.SymbolConfiguration(pointSize: 11)))
                    display.tintColor = caption.textColor
                    display.isAccessibilityElement = false
                    let scope = ConversationScopeStack(arrangedSubviews: [display, caption])
                    scope.spacing = 4
                    scope.alignment = .center
                    view.addArrangedSubview(scope)
                    if inlineScope {
                        scope.widthAnchor.constraint(lessThanOrEqualTo: view.layoutMarginsGuide.widthAnchor, multiplier: 0.56).isActive = true
                    }
                }
            }
            return
        }
        let label = UILabel()
        label.text = title
        label.accessibilityIdentifier = "conversation-title"
        label.font = scaledFont(titleSize, style: .headline, weight: .semibold)
        label.adjustsFontForContentSizeCategory = true
        label.lineBreakMode = .byTruncatingTail
        label.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
        label.accessibilityTraits.insert(.header)
        let caption = UILabel()
        caption.text = subtitle
        caption.font = scaledFont(scopeSize, style: .caption2)
        caption.textColor = secondaryInk
        caption.adjustsFontForContentSizeCategory = true
        caption.lineBreakMode = .byTruncatingTail
        caption.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
        let display = UIImageView(image: UIImage(systemName: "display", withConfiguration: UIImage.SymbolConfiguration(pointSize: 11)))
        display.tintColor = caption.textColor
        display.isAccessibilityElement = false
        let scope = ConversationScopeStack(arrangedSubviews: [display, caption])
        scope.spacing = 4
        scope.alignment = .center
        let view = ConversationTitleStack(arrangedSubviews: subtitle.isEmpty ? [label] : [label, scope])
        if !noMotion { view.page = page }
        view.directionalLayoutMargins = NSDirectionalEdgeInsets(top: 0, leading: 4, bottom: 0, trailing: 4)
        view.isLayoutMarginsRelativeArrangement = true
        if inlineScope {
            view.axis = .horizontal
            view.spacing = 8
            view.alignment = .firstBaseline
            label.setContentHuggingPriority(UILayoutPriority(249), for: .horizontal)
            label.setContentCompressionResistancePriority(UILayoutPriority(249), for: .horizontal)
            caption.lineBreakMode = .byTruncatingMiddle
            if !subtitle.isEmpty {
                scope.widthAnchor.constraint(lessThanOrEqualTo: view.layoutMarginsGuide.widthAnchor, multiplier: 0.56).isActive = true
            }
        } else {
            view.axis = .vertical
            view.spacing = titleGap
            view.alignment = .leading
        }
        page.navigationItem.titleView = view
    }

    private func setTerminalTitle(_ title: String, subtitle: String, status: String, windowID: Int, on page: UIViewController) {
        if let view = page.navigationItem.titleView as? TerminalTitleView {
            view.update(title: title, subtitle: subtitle, status: status, secondaryInk: secondaryInk, reduceMotion: effectiveReduceMotion)
            return
        }
        let view = TerminalTitleView(
            title: title,
            subtitle: subtitle,
            status: status,
            titleFont: scaledFont(titleSize, style: .headline, weight: .semibold),
            subtitleFont: scaledFont(scopeSize, style: .caption2),
            secondaryInk: secondaryInk,
            reduceMotion: effectiveReduceMotion
        ) {
            PluginHost.emit("shiojiUIKit", "terminalTitleTapped", windowID)
        }
        page.navigationItem.titleView = view
    }

    private func setTerminalMenuButton(windowID: Int, iconBase64: String?, on page: UIViewController) {
        func makeAction(_ title: String, action: String, symbol: String, destructive: Bool = false) -> UIAction {
            UIAction(
                title: title,
                image: UIImage(systemName: symbol),
                attributes: destructive ? .destructive : []
            ) { _ in
                PluginHost.emit("shiojiUIKit", "terminalMenuAction", ["window": windowID, "action": action])
            }
        }
        let editGroup = UIMenu(options: .displayInline, children: [
            makeAction("查找终端输出", action: "find", symbol: "magnifyingglass"),
            makeAction("粘贴", action: "paste", symbol: "doc.on.clipboard"),
            makeAction("复制全部输出", action: "copyAll", symbol: "doc.on.doc"),
            makeAction("清屏", action: "clear", symbol: "trash"),
        ])
        let zoomGroup = UIMenu(options: .displayInline, children: [
            makeAction("放大字号", action: "zoomIn", symbol: "textformat.size.larger"),
            makeAction("缩小字号", action: "zoomOut", symbol: "textformat.size.smaller"),
            makeAction("默认字号", action: "zoomReset", symbol: "textformat.size"),
        ])
        let scrollGroup = UIMenu(options: .displayInline, children: [
            makeAction("向上翻页", action: "pageUp", symbol: "arrow.up.to.line"),
            makeAction("向下翻页", action: "pageDown", symbol: "arrow.down.to.line"),
        ])
        let sessionGroup = UIMenu(options: .displayInline, children: [
            makeAction("新建终端标签页", action: "new", symbol: "plus"),
            makeAction("重新连接", action: "reconnect", symbol: "arrow.clockwise"),
            makeAction("关闭当前标签页", action: "close", symbol: "xmark.circle", destructive: true),
        ])
        let menu = UIMenu(children: [editGroup, zoomGroup, scrollGroup, sessionGroup])
        var image = iconBase64
            .flatMap { Data(base64Encoded: $0) }
            .flatMap { UIImage(data: $0, scale: 3)?.withRenderingMode(.alwaysTemplate) }
        if image == nil {
            image = UIImage(systemName: "ellipsis")
        }
        let item = UIBarButtonItem(title: "终端更多操作", image: image, primaryAction: nil, menu: menu)
        item.accessibilityLabel = "终端更多操作"
        page.navigationItem.rightBarButtonItem = item
    }

    private func controller(_ id: Int) -> UIViewController? {
        MyGoWindows.controller(NSNumber(value: id))
    }

    private func configureInlineBar(_ page: UIViewController, background: UIColor? = nil) {
        guard let screen = page as? WindowController else { return }
        let fill = background ?? canvasColor
        screen.compactInlineBar = true
        screen.view.backgroundColor = fill
        screen.window.backgroundColor = fill
        if background == nil {
            screen.navigationController?.view.backgroundColor = canvasColor
        }
        observeTextDismissal(screen)
        let appearance = UINavigationBarAppearance()
        appearance.configureWithTransparentBackground()
        screen.navigationItem.standardAppearance = appearance
        screen.navigationItem.scrollEdgeAppearance = appearance
    }

    private func observeTextDismissal(_ screen: WindowController) {
        guard let surface = screen.window as? SurfaceWindow else { return }
        let id = surface.id
        surface.onTextInputDismissed = {
            PluginHost.emit("shiojiUIKit", "composerKeyboardDismissed", id)
        }
    }

    private func openSearch(home id: Int, toggle: Bool, anchor: CGRect?, reduceMotion: Bool) {
        guard let page = controller(id) as? WindowController else { return }
        if let search = sessionSearch {
            if search.isClosing {
                search.cancelImmediately()
                sessionSearch = nil
            } else {
                if toggle { search.close() }
                return
            }
        }
        if toggle {
            selectTab(0)
            if let split, !split.isCollapsed, split.displayMode == .secondaryOnly { split.show(.primary) }
            if let nav = page.navigationController, nav.topViewController !== page {
                nav.popToViewController(page, animated: !effectiveReduceMotion)
                if let transition = nav.transitionCoordinator,
                   transition.animate(alongsideTransition: nil, completion: { [weak self] context in
                       if !context.isCancelled { self?.openSearch(home: id, toggle: false, anchor: anchor, reduceMotion: reduceMotion) }
                   }) {
                    return
                }
            }
        }
        page.loadViewIfNeeded()
        let fallback = CGRect(x: page.view.bounds.width - 112,
                              y: page.window.contentSafeTop ?? page.view.safeAreaInsets.top, width: 44, height: 44)
        let frame = anchor.map { page.window.convert($0, to: page.view) } ?? fallback
        let safeArea = page.view.safeAreaLayoutGuide
        let safeFrame = safeArea.layoutFrame
        let trailingOffset = safeFrame.width > 0 ? max(0, safeFrame.maxX - frame.maxX) : 68
        let search = SessionSearchBar(anchorSize: frame.size, trailingOffset: trailingOffset, reduceMotion: reduceMotion || effectiveReduceMotion)
        sessionSearch = search
        search.onQuery = { PluginHost.emit("shiojiUIKit", "searchQuery", $0) }
        search.onSubmit = { PluginHost.emit("shiojiUIKit", "searchSubmit", true) }
        search.field.onMove = { PluginHost.emit("shiojiUIKit", "searchMove", $0) }
        search.onClosing = { PluginHost.emit("shiojiUIKit", "searchActive", false) }
        search.onClose = { [weak self, weak search] in
            if self?.sessionSearch === search { self?.sessionSearch = nil }
        }
        search.translatesAutoresizingMaskIntoConstraints = false
        page.view.addSubview(search)
        let topConstraint: NSLayoutConstraint
        if let customTop = page.window.contentSafeTop {
            topConstraint = search.topAnchor.constraint(equalTo: page.view.topAnchor, constant: customTop)
        } else {
            topConstraint = search.topAnchor.constraint(equalTo: safeArea.topAnchor)
        }
        NSLayoutConstraint.activate([
            search.leadingAnchor.constraint(equalTo: safeArea.leadingAnchor),
            search.trailingAnchor.constraint(equalTo: safeArea.trailingAnchor),
            topConstraint,
            search.heightAnchor.constraint(equalToConstant: max(44, frame.height)),
        ])
        page.view.layoutIfNeeded()
        PluginHost.emit("shiojiUIKit", "searchActive", true)
        search.open()
    }

    private func tapRail(_ index: Int) {
        guard let tabs else { return }
        // The rail detaches the old page immediately. Finish resigning first
        // responder and remove its search bar before switching controllers.
        UIView.performWithoutAnimation {
            sessionSearch?.close(animated: false)
            tabs.view.endEditing(true)
        }
        if index == 3 {
            openComposeTab()
        } else if tabs.selectedIndex == index {
            let nav = index == 0 ? split?.primaryPage?.navigationController : tabs.selectedViewController as? UINavigationController
            nav?.popToRootViewController(animated: false)
        } else {
            if index == 1, let devices = tabs.viewControllers?[index] as? UINavigationController {
                devices.popToRootViewController(animated: false)
            }
            selectTab(index)
        }
    }

    private func selectTab(_ index: Int) {
        guard let tabs else { return }
        if portraitRail?.visible == true {
            UIView.performWithoutAnimation { tabs.selectedIndex = index }
            PluginHost.emit("shiojiUIKit", "railTab", index)
            syncSplitTabs()
            return
        }
        if #available(iOS 26.0, *), !tabRoots.isEmpty,
           tabs.tabs.indices.contains(index), tabs.tabs[index].identifier != composeTabID {
            tabs.selectedTab = tabs.tabs[index]
        } else if tabs.viewControllers?.indices.contains(index) == true {
            tabs.selectedIndex = index
        }
        syncSplitTabs()
    }

    private func installNavigationShortcuts(_ shortcuts: [[String: Any]]) {
        let root = Host.shared.root
        root.appKeyCommands = shortcuts.flatMap { shortcut -> [UIKeyCommand] in
            guard let action = shortcut["action"] as? String, let title = shortcut["title"] as? String,
                  let key = shortcut["key"] as? String else { return [] }
            let flags: UIKeyModifierFlags = shortcut["shift"] as? Bool == true ? [.command, .shift] : .command
            // Layouts can report the plus key as either a shifted equal or a literal plus.
            let shifted = flags.union(.shift)
            let inputs: [(String, UIKeyModifierFlags)] = action == "zoom-in"
                ? [(key, flags), ("=", flags), (key, shifted), ("=", shifted)]
                : [(key, flags)]
            return inputs.map { input, modifiers in
                let command = UIKeyCommand(title: title, action: #selector(RootViewController.performAppKeyCommand(_:)),
                                           input: input, modifierFlags: modifiers, propertyList: action, discoverabilityTitle: title)
                if #available(iOS 15.0, *) { command.wantsPriorityOverSystemBehavior = true }
                return command
            }
        }
        root.handleAppKeyCommand = { [weak self] command in
            guard let action = command.propertyList as? String,
                  let page = self?.shortcutSource(allowDraft: action == "attention" || action.hasPrefix("zoom-")) else { return }
            PluginHost.emit("shiojiUIKit", "navigationShortcut", ["action": action, "window": page.window.id])
        }
    }

    private func shortcutSource(allowDraft: Bool) -> WindowController? {
        guard let tabs, let selected = tabs.selectedViewController else { return nil }
        let nav: UINavigationController?
        if let split, selected === split {
            nav = split.viewController(for: split.isCollapsed ? .primary : .secondary) as? UINavigationController
        } else {
            nav = selected as? UINavigationController
        }
        guard let page = nav?.topViewController as? WindowController else { return nil }
        let ancestors: [UIViewController?] = [Host.shared.root, tabs, selected, nav, page]
        for controller in ancestors {
            guard let modal = controller?.presentedViewController, !(modal is UISearchController) else { continue }
            if allowDraft, modal.presentedViewController == nil, !modal.isBeingDismissed,
               let form = forms.values.first(where: { $0 === modal }),
               let draft = form.topViewController as? WindowController, draft.presentedViewController == nil {
                return draft
            }
            return nil
        }
        return page
    }

    private func dismissForm(_ id: Int) {
        guard let form = forms[id], !form.isBeingDismissed else { return }
        form.dismiss(animated: true) { [weak self] in self?.formDismissed(id) }
    }

    private func formDismissed(_ id: Int) {
        guard forms.removeValue(forKey: id) != nil else { return }
        PluginHost.emit("shiojiUIKit", "formDismissed", id)
    }

    func presentationControllerDidDismiss(_ presentationController: UIPresentationController) {
        if let id = forms.first(where: { $0.value === presentationController.presentedViewController })?.key {
            formDismissed(id)
        }
    }

    private func configureHomeNavigation(_ home: UIViewController) {
        if let screen = home as? WindowController {
            screen.loadViewIfNeeded()
            screen.barAtRoot = false
            screen.titles?.contentInsetAdjustmentBehavior = .never
            screen.window.usesSceneSafeTop = screen.traitCollection.userInterfaceIdiom == .phone
        }
        if let nav = home.navigationController, nav.topViewController === home {
            nav.setNavigationBarHidden(true, animated: false)
        }
    }

    // The Go surface starts inside the safe area. Match the UIKit backing
    // above it so the sidebar color reaches the same top edge in both themes.
    private func sidebarBackground(for home: UIViewController, wide: Bool) {
        let background = wide ? sidebarColor : canvasColor
        home.view.backgroundColor = background
        (home as? WindowController)?.window.backgroundColor = background
        home.navigationController?.view.backgroundColor = background
    }

    private var shouldHideSplitTabs: Bool {
        guard let tabs else { return false }
        if portraitRail?.visible == true { return true }
        if tabs.traitCollection.userInterfaceIdiom == .pad {
            // Regular-width iPad uses the unified split shell + sidebar PadBar
            // instead of the floating top UITabBarController pill.
            if let split, !split.isCollapsed {
                return true
            }
            if let nav = tabs.selectedViewController as? UINavigationController {
                return nav.viewControllers.count > 1 && nav.topViewController?.hidesBottomBarWhenPushed == true
            }
            if let split, tabs.selectedViewController === split {
                let column: UISplitViewController.Column = split.isCollapsed ? .primary : .secondary
                if let nav = split.viewController(for: column) as? UINavigationController {
                    return nav.viewControllers.count > 1 && nav.topViewController?.hidesBottomBarWhenPushed == true
                }
            }
        }
        return false
    }

    private func syncSplitTabs() {
        guard let tabs else { return }
        portraitRail?.select(tabs.selectedIndex)
        let hidden = shouldHideSplitTabs
        if #available(iOS 18.0, *) {
            if tabs.isTabBarHidden != hidden {
                tabs.setTabBarHidden(hidden, animated: false)
            }
        } else {
            tabs.tabBar.isHidden = hidden
        }
        split?.view.setNeedsLayout()
    }

    private func prepareDepartingTabBar(in nav: UINavigationController) -> (() -> Void)? {
        guard !effectiveReduceMotion, let tabs, tabs.selectedViewController === nav,
              tabs.traitCollection.userInterfaceIdiom == .phone,
              let page = nav.topViewController?.viewIfLoaded else { return nil }
        returningTabBar?.finish()
        let bar: UIView = tabs.tabBar
        guard let window = bar.window, page.window === window, !bar.isHidden else { return nil }
        let frame = window.convert(bar.bounds, from: bar).intersection(window.bounds)
        guard !frame.isEmpty else { return nil }
        let format = UIGraphicsImageRendererFormat.default()
        format.preferredRange = .standard
        var captured = false
        let image = UIGraphicsImageRenderer(size: frame.size, format: format).image { _ in
            captured = window.drawHierarchy(in: window.bounds.offsetBy(dx: -frame.minX, dy: -frame.minY),
                                            afterScreenUpdates: true)
        }
        guard captured else { return nil }
        let snapshot = UIImageView(image: image)
        snapshot.frame = page.convert(frame, from: window)
        snapshot.isUserInteractionEnabled = false
        snapshot.accessibilityElementsHidden = true
        // The original tab bar stays in UIKit's hierarchy to keep its safe-area behavior.
        // The snapshot travels with the page and disappears underneath the detail.
        let restingAlpha = bar.alpha
        UIView.performWithoutAnimation {
            page.addSubview(snapshot)
            bar.alpha = 0
        }
        return {
            UIView.performWithoutAnimation {
                snapshot.removeFromSuperview()
                bar.alpha = restingAlpha
            }
        }
    }

    private func returnTabBarWithPage(in nav: UINavigationController, alongside transition: any UIViewControllerTransitionCoordinator) {
        guard let tabs, tabs.selectedViewController === nav,
              tabs.traitCollection.userInterfaceIdiom == .phone,
              let incoming = transition.view(forKey: .to), let outgoing = transition.view(forKey: .from) else { return }
        returningTabBar?.finish()
        let content = transition.containerView.layer
        let bar = ReturningTabBar(tabs.tabBar, incoming: incoming, outgoing: outgoing, destinationX: content.convert(content.bounds, to: nil).minX)
        returningTabBar = bar
        bar.start(moving: !effectiveReduceMotion)
        if !transition.animate(alongsideTransition: { _ in }, completion: { _ in
            bar.finish()
        }) {
            bar.finish()
        }
    }

    func tabBarController(_ tabBarController: UITabBarController, didSelect viewController: UIViewController) {
        syncSplitTabs()
    }

    func tabBarController(_ tabBarController: UITabBarController,
                          animationControllerForTransitionFrom fromVC: UIViewController,
                          to toVC: UIViewController) -> (any UIViewControllerAnimatedTransitioning)? {
        guard UIView.areAnimationsEnabled, portraitRail?.visible != true,
              !effectiveReduceMotion, fromVC !== toVC else { return nil }
        let roots = tabRoots.isEmpty ? tabBarController.viewControllers ?? [] : tabRoots
        guard let previous = roots.firstIndex(of: fromVC),
              let next = roots.firstIndex(of: toVC) else { return nil }
        return TabSlideAnimator(direction: previous < next ? 1 : -1)
    }

    private func alignPhoneTabIcons(_ items: [UITabBarItem], to pencil: UIImage) {
        guard let target = iconBounds(pencil) else { return }
        let format = UIGraphicsImageRendererFormat()
        format.scale = pencil.scale
        let renderer = UIGraphicsImageRenderer(size: pencil.size, format: format)
        for item in items {
            guard let icon = item.image, let bounds = iconBounds(icon) else { continue }
            item.image = renderer.image { context in
                context.cgContext.translateBy(x: target.midX, y: target.midY)
                context.cgContext.scaleBy(x: target.width / bounds.width, y: target.height / bounds.height)
                icon.draw(at: CGPoint(x: -bounds.midX, y: -bounds.midY))
            }.withRenderingMode(.alwaysTemplate)
        }
    }

    // The tab PNGs share a 24 pt canvas, but have different transparent margins.
    private func iconBounds(_ image: UIImage) -> CGRect? {
        guard let source = image.cgImage,
              let mask = CGContext(data: nil, width: source.width, height: source.height,
                                   bitsPerComponent: 8, bytesPerRow: 0, space: CGColorSpaceCreateDeviceGray(),
                                   bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue),
              let pixels = mask.data?.assumingMemoryBound(to: UInt8.self) else { return nil }
        mask.draw(source, in: CGRect(x: 0, y: 0, width: source.width, height: source.height))
        var bounds = CGRect.null
        for y in 0..<source.height {
            for x in 0..<source.width where pixels[y * mask.bytesPerRow + 2 * x + 1] >= 128 {
                bounds = bounds.union(CGRect(x: x, y: y, width: 1, height: 1))
            }
        }
        guard !bounds.isNull else { return nil }
        return bounds.applying(CGAffineTransform(scaleX: 1 / image.scale, y: 1 / image.scale))
    }

    @available(iOS 26.0, *)
    private func installComposeTab(in tabs: UITabBarController, image: UIImage?) {
        guard let roots = tabs.viewControllers, roots.count == 3 else { return }
        tabRoots = roots
        let showTitles = tabs.traitCollection.userInterfaceIdiom == .phone
        let destinations = roots.enumerated().map { index, root in
            let item = root.tabBarItem
            let tab = UITab(title: showTitles ? (item?.title ?? "") : "", image: item?.image, identifier: "shioji.root.\(index)") { _ in root }
            tab.accessibilityLabel = item?.title
            return tab
        }
        let compose = UITab(title: "", image: image ?? UIImage(systemName: "square.and.pencil"),
                            identifier: composeTabID) { _ in UIViewController() }
        compose.accessibilityLabel = "新建会话"
        tabs.tabs = destinations + [compose]
        tabs.selectedTab = destinations[0]
        if #available(iOS 27.0, *) {
            tabs.prominentTabIdentifier = composeTabID
        }
        PluginHost.emit("shiojiUIKit", "prominentCompose", true)
    }

    // A draft belongs to the tab that opened it until the worker accepts a
    // session. Move the existing conversation without replaying either animation.
    private func promoteDraft(_ page: WindowController) {
        guard let tabs, let source = page.navigationController,
              source === tabs.selectedViewController,
              let sessions = (tabRoots.first ?? tabs.viewControllers?.first) as? UINavigationController,
              sessions !== source else { return }
        // An interactive pop may finish or be cancelled while the receipt arrives.
        if let transition = source.transitionCoordinator,
           transition.animate(alongsideTransition: nil, completion: { [weak self, weak page] _ in
               DispatchQueue.main.async {
                   if let page { self?.promoteDraft(page) }
               }
           }) { return }
        UIView.performWithoutAnimation {
            if Navigation.shared.movePushedStack(from: page, to: sessions) {
                selectTab(0)
            }
        }
    }

    private func openComposeTab() {
        if tabs?.traitCollection.userInterfaceIdiom == .phone {
            guard let page = shortcutSource(allowDraft: false) else { return }
            PluginHost.emit("shiojiUIKit", "navigationShortcut", ["action": "compose", "window": page.window.id])
            return
        }
        selectTab(0)
        PluginHost.emit("shiojiUIKit", "compose", true)
    }

    @available(iOS 18.0, *)
    func tabBarController(_ tabBarController: UITabBarController, shouldSelectTab tab: UITab) -> Bool {
        guard tab.identifier == composeTabID else { return true }
        openComposeTab()
        return false
    }

    @available(iOS 18.0, *)
    func tabBarController(_ tabBarController: UITabBarController, didSelectTab selectedTab: UITab, previousTab: UITab?) {
        syncSplitTabs()
    }

    private func installSplit(home: UIViewController, detail: UIViewController, minimumWidth: CGFloat) {
        guard let primary = home.navigationController, let tabs = primary.tabBarController,
              var controllers = tabs.viewControllers, let index = controllers.firstIndex(of: primary) else { return }
        let split = SessionSplitController(style: .doubleColumn)
        split.tabBarItem = primary.tabBarItem
        split.minimumWidth = minimumWidth
        split.primaryPage = home as? WindowController
        split.sidebarDock = padDock
        split.detailPage = detail as? WindowController
        if let page = split.detailPage { observeTextDismissal(page) }
        split.tabHost = tabs
        split.updateSidebar = { [weak self, weak home] wide in
            if !wide { self?.padDock?.isHidden = true }
            if let home { self?.sidebarBackground(for: home, wide: wide) }
            DispatchQueue.main.async { [weak self] in
                guard let self else { return }
                if wide, let split = self.split, let tabs = self.tabs, tabs.selectedViewController !== split {
                    tabs.selectedViewController = split
                }
                self.syncSplitTabs()
            }
        }
        let wasSelected = tabs.selectedViewController === primary
        controllers[index] = split
        tabRoots = controllers
        tabs.setViewControllers(controllers, animated: false)
        tabs.view.tintColor = .label
        tabs.tabBar.tintColor = .label

        split.preferredSplitBehavior = .tile
        split.preferredDisplayMode = .oneBesideSecondary
        split.preferredPrimaryColumnWidthFraction = 0.26
        split.minimumPrimaryColumnWidth = 280
        split.maximumPrimaryColumnWidth = 304
        split.preferredPrimaryColumnWidth = 304
        split.presentsWithGesture = true
        split.displayModeButtonVisibility = .never
        split.delegate = split
        split.view.backgroundColor = canvasColor
        detail.view.backgroundColor = canvasColor
        (detail as? WindowController)?.window.backgroundColor = canvasColor
        let secondary = UINavigationController(rootViewController: detail)
        secondary.view.backgroundColor = canvasColor
        secondary.delegate = primary.delegate
        split.setViewController(primary, for: .primary)
        split.setViewController(secondary, for: .secondary)
        if wasSelected { tabs.selectedViewController = split }
        self.split = split
    }
}

// UIKit keeps the tab bar above the navigation stack. Follow the incoming
// page's presentation position and clip where the outgoing page covers it.
private final class ReturningTabBar: NSObject {
    private let bar: UIView
    private let incoming: UIView
    private let outgoing: UIView
    private let destinationX: CGFloat
    private let restingX: CGFloat
    private let restingTransform: CGAffineTransform
    private let restingMask: CALayer?
    private let reveal = CALayer()
    private var displayLink: CADisplayLink?

    init(_ bar: UIView, incoming: UIView, outgoing: UIView, destinationX: CGFloat) {
        self.bar = bar
        self.incoming = incoming
        self.outgoing = outgoing
        self.destinationX = destinationX
        restingX = bar.layer.convert(bar.bounds, to: nil).minX
        restingTransform = bar.transform
        restingMask = bar.layer.mask
    }

    func start(moving: Bool) {
        reveal.backgroundColor = UIColor.black.cgColor
        bar.layer.mask = reveal
        if moving {
            let link = CADisplayLink(target: self, selector: #selector(sample))
            link.add(to: .main, forMode: .common)
            displayLink = link
        }
    }

    @objc private func sample() {
        guard let arriving = incoming.layer.presentation(), let departing = outgoing.layer.presentation() else { return }
        let offset = arriving.convert(arriving.bounds, to: nil).minX - destinationX
        let edge = departing.convert(departing.bounds, to: nil).minX - restingX - offset
        var visible = bar.bounds
        visible.size.width = min(visible.width, max(0, edge))
        CATransaction.begin()
        CATransaction.setDisableActions(true)
        bar.transform = restingTransform.translatedBy(x: offset, y: 0)
        reveal.frame = visible
        CATransaction.commit()
    }

    func finish() {
        displayLink?.invalidate()
        displayLink = nil
        guard bar.layer.mask === reveal else { return }
        UIView.performWithoutAnimation {
            bar.transform = restingTransform
            bar.layer.mask = restingMask
        }
    }
}

// The guide tracks the keyboard in this scene. The notification's UIKit
// curve also provides a position on keyboard transitions where the guide
// exposes only an endpoint.
private final class KeyboardTiming: NSObject {
    private let guideProbe = UIView()
    private let timingProbe = UIView(frame: CGRect(x: 0, y: 0, width: 1, height: 1))
    private weak var viewport: UIView?
    private var displayLink: CADisplayLink?
    private var started: CFTimeInterval = 0
    private var duration: TimeInterval = 0
    private var bottom: CGFloat = 0
    private var from: CGFloat = 0
    private var target: CGFloat = 0
    private var peak: CGFloat = 0
    private var morphing = false
    private var guideIsMoving = false
    private var last: CGFloat?

    func attach(to view: UIView) {
        guard viewport !== view else { return }
        viewport = view
        guideProbe.isUserInteractionEnabled = false
        guideProbe.accessibilityElementsHidden = true
        guideProbe.translatesAutoresizingMaskIntoConstraints = false
        timingProbe.isUserInteractionEnabled = false
        timingProbe.accessibilityElementsHidden = true
        view.addSubview(timingProbe)
        view.addSubview(guideProbe)
        NSLayoutConstraint.activate([
            guideProbe.topAnchor.constraint(equalTo: view.keyboardLayoutGuide.topAnchor),
            guideProbe.leadingAnchor.constraint(equalTo: view.leadingAnchor),
            guideProbe.widthAnchor.constraint(equalToConstant: 1),
            guideProbe.heightAnchor.constraint(equalToConstant: 1),
        ])
    }

    func animate(from: CGFloat, to: CGFloat, bottom: CGFloat, duration: TimeInterval, curve: Int, reduceMotion: Bool) {
        let interrupted = displayLink != nil && morphing
        let current = displayLink == nil ? from : last ?? from
        displayLink?.invalidate()
        displayLink = nil
        timingProbe.layer.removeAllAnimations()
        timingProbe.center.y = current
        self.bottom = bottom
        self.from = current
        target = to
        peak = max(from, to, current)
        morphing = interrupted || min(from, to) <= bottom + 80
        let effectiveDuration: Double = (duration > 0 || reduceMotion) ? duration : 0.16
        self.duration = effectiveDuration
        started = CACurrentMediaTime()
        guideIsMoving = false
        last = nil
        guard effectiveDuration > 0, abs(to - current) > 0.25 else {
            Host.shared.root.keyboardPresentationTop = nil
            emitMotion(moving: false)
            return
        }
        emitMotion(moving: true)
        report(coverage: current)
        let options = UIView.AnimationOptions(rawValue: UInt(max(0, curve)) << 16)
        UIView.animate(withDuration: effectiveDuration, delay: 0, options: [options, .allowUserInteraction]) {
            self.timingProbe.center.y = to
        }
        let link = CADisplayLink(target: self, selector: #selector(sample))
        // Sample at the same cadence as MyGo's SurfaceWindow on ProMotion.
        link.preferredFrameRateRange = CAFrameRateRange(minimum: 30, maximum: 120, preferred: 120)
        link.add(to: .main, forMode: .common)
        displayLink = link
    }

    @objc private func sample() {
        guard let viewport else { finish(); return }
        let elapsed = CACurrentMediaTime() - started
        let guide = viewport.bounds.maxY - (guideProbe.layer.presentation()?.frame.minY ?? guideProbe.frame.minY)
        let low = min(from, target)
        let high = max(from, target)
        if guide > low + 0.75, guide < high - 0.75 { guideIsMoving = true }
        let position = guideIsMoving ? guide : timingProbe.layer.presentation()?.position.y ?? from
        if elapsed > duration && (abs(position - target) < 0.75 || elapsed > duration + 0.15) {
            finish()
        } else {
            report(coverage: min(high, max(low, position)))
        }
    }

    private func report(coverage: CGFloat) {
        guard let viewport, let window = viewport.window,
              last.map({ abs(coverage - $0) > 0.15 }) ?? true else { return }
        last = coverage
        Host.shared.root.keyboardPresentationTop = viewport.convert(
            CGPoint(x: 0, y: viewport.bounds.maxY - coverage), to: window.screen.coordinateSpace).y
    }

    private func finish() {
        displayLink?.invalidate()
        displayLink = nil
        Host.shared.root.keyboardPresentationTop = nil
        emitMotion(moving: false)
    }

    private func emitMotion(moving: Bool) {
        PluginHost.emit("shiojiUIKit", "keyboardMotion",
                        ["bottom": bottom, "peak": peak, "moving": moving, "morphing": morphing])
    }
}

private final class SessionSearchField: UISearchTextField {
    var onMove: ((Int) -> Void)?

    override var keyCommands: [UIKeyCommand]? {
        guard markedTextRange == nil, !(text ?? "").isEmpty else { return super.keyCommands }
        let arrows = [UIKeyCommand.inputUpArrow, UIKeyCommand.inputDownArrow].map { key in
            let command = UIKeyCommand(input: key, modifierFlags: [], action: #selector(moveResult(_:)))
            command.wantsPriorityOverSystemBehavior = true
            return command
        }
        return arrows + (super.keyCommands ?? [])
    }

    @objc private func moveResult(_ command: UIKeyCommand) {
        onMove?(command.input == UIKeyCommand.inputUpArrow ? -1 : 1)
    }
}

private final class SessionSearchBar: UIView {
    let field = SessionSearchField()
    var onQuery: ((String) -> Void)?
    var onSubmit: (() -> Void)?
    var onClosing: (() -> Void)?
    var onClose: (() -> Void)?

    private let closeButton = UIButton(type: .close)
    private let capsule = UIView()
    private let glyph = UIImageView(image: UIImage(systemName: "magnifyingglass"))
    private let anchorSize: CGSize
    private let trailingOffset: CGFloat
    private let reduceMotion: Bool
    private var expanded = false
    private var closing = false
    var isClosing: Bool { closing }

    func cancelImmediately() {
        animationGeneration += 1
        animating = false
        layer.removeAllAnimations()
        capsule.layer.removeAllAnimations()
        removeFromSuperview()
    }

    init(anchorSize: CGSize, trailingOffset: CGFloat, reduceMotion: Bool) {
        self.reduceMotion = reduceMotion
        self.anchorSize = anchorSize
        self.trailingOffset = trailingOffset
        super.init(frame: .zero)
        capsule.backgroundColor = .secondarySystemBackground
        capsule.clipsToBounds = true
        capsule.layer.cornerRadius = anchorSize.height / 2
        addSubview(capsule)
        glyph.tintColor = .secondaryLabel
        glyph.contentMode = .scaleAspectFit
        capsule.addSubview(glyph)
        field.backgroundColor = .clear
        field.borderStyle = .none
        field.accessibilityIdentifier = "session-search"
        field.accessibilityLabel = "搜索会话"
        field.accessibilityTraits.insert(.searchField)
        field.placeholder = "搜索会话与内容"
        field.autocorrectionType = .no
        field.returnKeyType = .search
        field.clearButtonMode = .whileEditing
        field.adjustsFontForContentSizeCategory = true
        field.alpha = 0
        field.addAction(UIAction { [weak self] _ in
            guard let self, self.field.markedTextRange == nil else { return }
            self.onQuery?(self.field.text ?? "")
        }, for: .editingChanged)
        field.addAction(UIAction { [weak self] _ in
            guard let self, self.field.markedTextRange == nil else { return }
            self.onSubmit?()
        }, for: .editingDidEndOnExit)
        capsule.addSubview(field)
        closeButton.accessibilityLabel = "关闭"
        closeButton.alpha = 0
        closeButton.addAction(UIAction { [weak self] _ in self?.close() }, for: .primaryActionTriggered)
        addSubview(closeButton)
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) has not been implemented") }

    private var expandedFrame: CGRect {
        CGRect(x: 16, y: 0, width: max(44, bounds.width - 84), height: bounds.height)
    }

    private var collapsedFrame: CGRect {
        let width = max(44, anchorSize.width)
        let clampedTrailing = min(trailingOffset, max(0, bounds.width - width))
        return CGRect(x: max(0, bounds.width - clampedTrailing - width), y: 0, width: width, height: bounds.height)
    }

    private var animating = false
    private var animationGeneration = 0

    override func layoutSubviews() {
        super.layoutSubviews()
        capsule.layer.cornerRadius = bounds.height / 2
        glyph.frame = CGRect(x: (collapsedFrame.width - 18) / 2, y: (bounds.height - 18) / 2, width: 18, height: 18)
        let closeSize = min(44, bounds.height)
        closeButton.frame = CGRect(x: bounds.width - 16 - closeSize, y: (bounds.height - closeSize) / 2, width: closeSize, height: closeSize)
        if !animating {
            capsule.frame = expanded ? expandedFrame : collapsedFrame
        }
        field.frame = CGRect(origin: .zero, size: expandedFrame.size)
    }

    func open() {
        layoutIfNeeded()
        expanded = true
        animationGeneration += 1
        let gen = animationGeneration
        let duration: TimeInterval = (reduceMotion || UIAccessibility.isReduceMotionEnabled) ? 0 : 0.23
        animating = duration > 0
        UIView.animate(withDuration: duration, delay: 0,
                       options: [.beginFromCurrentState, .curveEaseOut, .allowUserInteraction]) {
            self.capsule.frame = self.expandedFrame
            self.field.alpha = 1
            self.closeButton.alpha = 1
            self.glyph.alpha = 0
        } completion: { _ in
            guard self.animationGeneration == gen else { return }
            self.animating = false
            self.setNeedsLayout()
        }
        field.becomeFirstResponder()
    }

    func close(animated: Bool = true) {
        guard !closing else { return }
        closing = true
        expanded = false
        animationGeneration += 1
        let gen = animationGeneration
        let duration: TimeInterval = (reduceMotion || UIAccessibility.isReduceMotionEnabled) ? 0 : 0.23
        animating = duration > 0
        isUserInteractionEnabled = false
        accessibilityElementsHidden = true
        onClosing?()
        field.resignFirstResponder()
        guard animated else {
            animating = false
            removeFromSuperview()
            onClose?()
            return
        }
        UIView.animate(withDuration: duration, delay: 0,
                       options: [.beginFromCurrentState, .curveEaseOut, .allowUserInteraction]) {
            self.capsule.frame = self.collapsedFrame
            self.field.alpha = 0
            self.closeButton.alpha = 0
            self.glyph.alpha = 1
        } completion: { _ in
            if self.animationGeneration == gen {
                self.animating = false
            }
            self.removeFromSuperview()
            self.onClose?()
        }
    }
}

private final class TabSlideAnimator: NSObject, UIViewControllerAnimatedTransitioning {
    private let direction: CGFloat
    private let duration: TimeInterval = 0.26

    init(direction: CGFloat) {
        self.direction = direction
        super.init()
    }

    func transitionDuration(using transitionContext: (any UIViewControllerContextTransitioning)?) -> TimeInterval {
        UIAccessibility.isReduceMotionEnabled ? 0 : duration
    }

    func animateTransition(using transitionContext: any UIViewControllerContextTransitioning) {
        guard let fromVC = transitionContext.viewController(forKey: .from),
              let toVC = transitionContext.viewController(forKey: .to),
              let fromView = transitionContext.view(forKey: .from) ?? fromVC.view,
              let toView = transitionContext.view(forKey: .to) ?? toVC.view else {
            transitionContext.completeTransition(false)
            return
        }
        guard fromView !== toView else {
            transitionContext.completeTransition(true)
            return
        }
        let container = transitionContext.containerView
        let targetFrame = transitionContext.finalFrame(for: toVC)
        let finalFrame = targetFrame.isEmpty ? container.bounds : targetFrame
        let distance = direction * finalFrame.width
        container.clipsToBounds = true
        toView.transform = .identity
        toView.frame = finalFrame
        container.addSubview(toView)
        toView.layoutIfNeeded()
        toView.transform = CGAffineTransform(translationX: distance, y: 0)
        fromView.transform = .identity

        let duration = transitionDuration(using: transitionContext)
        let surface = Self.surface(for: toVC)
        var started = false
        let slide = {
            guard !started else { return }
            started = true
            UIView.animate(withDuration: duration, delay: 0, options: [.curveEaseOut]) {
                fromView.transform = CGAffineTransform(translationX: -distance, y: 0)
                toView.transform = .identity
            } completion: { _ in
                let finished = !transitionContext.transitionWasCancelled
                fromView.transform = .identity
                toView.transform = .identity
                if !finished {
                    toView.removeFromSuperview()
                }
                transitionContext.completeTransition(finished)
            }
        }
        if let surface, !surface.hasPresentedFirstFrame {
            let previous = surface.onFirstFrame
            surface.onFirstFrame = {
                previous?()
                DispatchQueue.main.asyncAfter(deadline: .now() + 1.0 / 60, execute: slide)
            }
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.25, execute: slide)
        } else {
            slide()
        }
    }

    private static func surface(for vc: UIViewController) -> SurfaceWindow? {
        if let nav = vc as? UINavigationController {
            return (nav.topViewController as? WindowController)?.window as? SurfaceWindow
        }
        if let split = vc as? SessionSplitController {
            return split.primaryPage?.window as? SurfaceWindow
        }
        return (vc as? WindowController)?.window as? SurfaceWindow
    }
}

private final class ConversationScopeStack: UIStackView {
    override var forFirstBaselineLayout: UIView { arrangedSubviews.last ?? self }
}

private final class ConversationTitleStack: UIStackView {
    weak var page: UIViewController?

    override func didMoveToWindow() {
        super.didMoveToWindow()
        guard window != nil, let page, let nav = page.navigationController,
              nav.traitCollection.userInterfaceIdiom == .phone,
              let transition = nav.transitionCoordinator, transition.isAnimated,
              transition.viewController(forKey: .from) === nav.viewControllers.first,
              transition.viewController(forKey: .to) === page else { return }
        // UIKit can reattach the title more than once during the same push.
        self.page = nil
        // Home has no navigation bar. Bring its replacement in with the
        // conversation so the two sets of controls never occupy the same spot.
        let bar = nav.navigationBar
        let width = transition.containerView.bounds.width
        let distance = bar.effectiveUserInterfaceLayoutDirection == .rightToLeft ? -width : width
        // Keep the bar itself in place so UIKit retains its safe-area margins.
        let resting = bar.layer.sublayerTransform
        UIView.performWithoutAnimation {
            bar.layer.sublayerTransform = CATransform3DTranslate(resting, distance, 0, 0)
        }
        if !transition.animate(alongsideTransition: { _ in
            bar.layer.sublayerTransform = resting
        }, completion: { _ in bar.layer.sublayerTransform = resting }) {
            bar.layer.sublayerTransform = resting
        }
    }

    override var intrinsicContentSize: CGSize {
        let measured = super.intrinsicContentSize
        // Request the navigation bar's full remaining title area. UIKit
        // still clips this area between its back and trailing controls.
        return CGSize(width: UIView.layoutFittingExpandedSize.width, height: measured.height)
    }
}

private final class TerminalTitleView: UIStackView {
    private let titleLabel = UILabel()
    private let dotView = UIView()
    private let subtitleLabel = UILabel()
    private let subRow = UIStackView()
    private let onTap: () -> Void

    init(
        title: String,
        subtitle: String,
        status: String,
        titleFont: UIFont,
        subtitleFont: UIFont,
        secondaryInk: UIColor,
        reduceMotion: Bool = false,
        onTap: @escaping () -> Void
    ) {
        self.onTap = onTap
        super.init(frame: .zero)
        axis = .vertical
        alignment = .center
        spacing = 1
        isUserInteractionEnabled = true
        isAccessibilityElement = true
        accessibilityTraits = [.header, .button]
        directionalLayoutMargins = NSDirectionalEdgeInsets(top: 0, leading: 4, bottom: 0, trailing: 4)
        isLayoutMarginsRelativeArrangement = true

        titleLabel.font = titleFont
        titleLabel.textColor = .label
        titleLabel.adjustsFontForContentSizeCategory = true
        titleLabel.lineBreakMode = .byTruncatingMiddle
        titleLabel.textAlignment = .center
        titleLabel.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)

        dotView.translatesAutoresizingMaskIntoConstraints = false
        dotView.layer.cornerRadius = 3.5
        NSLayoutConstraint.activate([
            dotView.widthAnchor.constraint(equalToConstant: 7),
            dotView.heightAnchor.constraint(equalToConstant: 7),
        ])

        subtitleLabel.font = subtitleFont
        subtitleLabel.textColor = secondaryInk
        subtitleLabel.adjustsFontForContentSizeCategory = true
        subtitleLabel.lineBreakMode = .byTruncatingTail
        subtitleLabel.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)

        subRow.axis = .horizontal
        subRow.alignment = .center
        subRow.spacing = 5
        subRow.addArrangedSubview(dotView)
        subRow.addArrangedSubview(subtitleLabel)

        addArrangedSubview(titleLabel)
        addArrangedSubview(subRow)

        addGestureRecognizer(UITapGestureRecognizer(target: self, action: #selector(handleTap)))
        update(title: title, subtitle: subtitle, status: status, secondaryInk: secondaryInk, reduceMotion: reduceMotion)
    }

    @available(*, unavailable)
    required init(coder: NSCoder) { fatalError() }

    override var intrinsicContentSize: CGSize {
        let measured = super.intrinsicContentSize
        return CGSize(width: UIView.layoutFittingExpandedSize.width, height: measured.height)
    }

    func update(title: String, subtitle: String, status: String, secondaryInk: UIColor, reduceMotion: Bool = false) {
        let changed = titleLabel.text != nil && (titleLabel.text != title || subtitleLabel.text != subtitle)
        let applyText = {
            self.titleLabel.text = title
            self.subtitleLabel.text = subtitle
            self.subtitleLabel.textColor = secondaryInk
            self.subRow.isHidden = subtitle.isEmpty && status == "connected"
        }
        if changed && !reduceMotion && !UIAccessibility.isReduceMotionEnabled {
            UIView.transition(with: self, duration: 0.16, options: [.transitionCrossDissolve, .beginFromCurrentState, .allowUserInteraction], animations: applyText)
        } else {
            applyText()
        }
        dotView.backgroundColor = Self.statusColor(status, secondaryInk: secondaryInk)
        let pulseKey = "shioji.terminal.connectingPulse"
        if status == "connecting" && !reduceMotion && !UIAccessibility.isReduceMotionEnabled {
            if dotView.layer.animation(forKey: pulseKey) == nil {
                let pulse = CABasicAnimation(keyPath: "opacity")
                pulse.fromValue = 1.0
                pulse.toValue = 0.35
                pulse.duration = 0.7
                pulse.autoreverses = true
                pulse.repeatCount = .infinity
                pulse.timingFunction = CAMediaTimingFunction(name: .easeInEaseOut)
                dotView.layer.add(pulse, forKey: pulseKey)
            }
        } else {
            dotView.layer.removeAnimation(forKey: pulseKey)
        }
        accessibilityLabel = subtitle.isEmpty ? title : "\(title)，\(subtitle)"
    }

    private static func statusColor(_ status: String, secondaryInk: UIColor) -> UIColor {
        switch status {
        case "connected":
            return UIColor {
                $0.userInterfaceStyle == .dark
                    ? UIColor(red: 0x79 / 255.0, green: 0xd3 / 255.0, blue: 0x9b / 255.0, alpha: 1)
                    : UIColor(red: 0x15 / 255.0, green: 0x71 / 255.0, blue: 0x41 / 255.0, alpha: 1)
            }
        case "failed":
            return UIColor {
                $0.userInterfaceStyle == .dark
                    ? UIColor(red: 0xff / 255.0, green: 0x80 / 255.0, blue: 0x86 / 255.0, alpha: 1)
                    : UIColor(red: 0xb3 / 255.0, green: 0x2d / 255.0, blue: 0x36 / 255.0, alpha: 1)
            }
        case "exited":
            return secondaryInk
        default:
            return UIColor {
                $0.userInterfaceStyle == .dark
                    ? UIColor(red: 0xff / 255.0, green: 0x9f / 255.0, blue: 0x0a / 255.0, alpha: 1)
                    : UIColor(red: 0x8f / 255.0, green: 0x4c / 255.0, blue: 0x00 / 255.0, alpha: 1)
            }
        }
    }

    @objc private func handleTap() {
        onTap()
    }
}

private final class SessionSplitController: UISplitViewController, UISplitViewControllerDelegate {
    private var reportedWide: Bool?
    private var reportedSceneWidth: CGFloat = 0
    private var reportedLandscape = false
    weak var sidebarDock: GlassTabDock?
    private var reportedSidebarVisible: Bool?
    private var forcedCompact = false
    var wideLayout: Bool { reportedWide == true }
    var minimumWidth: CGFloat = 840
    weak var primaryPage: WindowController?
    weak var detailPage: WindowController?
    weak var tabHost: UITabBarController?
    var updateSidebar: ((Bool) -> Void)?

    override func viewDidLayoutSubviews() {
        super.viewDidLayoutSubviews()
        let narrow = view.bounds.width < minimumWidth || view.bounds.height >= view.bounds.width
        alignSidebarToolbar(wide: !narrow && !isCollapsed)
        if narrow != forcedCompact {
            forcedCompact = narrow
            if narrow {
                traitOverrides.horizontalSizeClass = .compact
            } else {
                traitOverrides.remove(UITraitHorizontalSizeClass.self)
            }
            view.setNeedsLayout()
            return
        }
        // UIKit finishes reparenting the primary navigation stack before Go pushes another page.
        if narrow && !isCollapsed { return }
        let wide = !isCollapsed
        reportMetricsIfNeeded(wide: wide)
        guard reportedWide != wide else { return }
        reportedWide = wide
        updateSidebar?(wide)
        let notify: () -> Void = { [weak self] in
            guard let self, self.reportedWide == wide else { return }
            self.alignSidebarToolbar(wide: wide)
            self.reportMetricsIfNeeded(wide: wide)
            PluginHost.emit("shiojiUIKit", "wideChanged", wide)
        }
        if let transition = transitionCoordinator {
            transition.animate(alongsideTransition: nil) { _ in notify() }
        } else {
            DispatchQueue.main.async(execute: notify)
        }
    }

    private func reportMetricsIfNeeded(wide: Bool) {
        let width = wide ? view.bounds.width.rounded() : 0
        let sidebarVisible = wide && displayMode != .secondaryOnly
        let landscape = wide && traitCollection.userInterfaceIdiom == .pad && width > view.bounds.height && view.bounds.height > 0
        if abs(width - reportedSceneWidth) >= 1 || reportedSidebarVisible != sidebarVisible || reportedLandscape != landscape {
            reportedLandscape = landscape
            sidebarDock?.setLandscape(landscape)
            reportedSceneWidth = width
            reportedSidebarVisible = sidebarVisible
            PluginHost.emit("shiojiUIKit", "splitMetrics", [
                "width": Double(width),
                "landscape": landscape,
                "sidebarVisible": sidebarVisible,
            ])
        }
    }

    func splitViewController(_ svc: UISplitViewController, willHide column: UISplitViewController.Column) {
        if column == .primary {
            DispatchQueue.main.async { [weak self] in
                guard let self else { return }
                self.reportMetricsIfNeeded(wide: !self.isCollapsed)
            }
        }
    }

    func splitViewController(_ svc: UISplitViewController, willShow column: UISplitViewController.Column) {
        if column == .primary {
            DispatchQueue.main.async { [weak self] in
                guard let self else { return }
                self.reportMetricsIfNeeded(wide: !self.isCollapsed)
            }
        }
    }

    override func viewSafeAreaInsetsDidChange() {
        super.viewSafeAreaInsetsDidChange()
        alignSidebarToolbar(wide: !forcedCompact && !isCollapsed)
    }

    override func viewDidAppear(_ animated: Bool) {
        super.viewDidAppear(animated)
        alignSidebarToolbar(wide: !forcedCompact && !isCollapsed)
    }

    private func alignSidebarToolbar(wide: Bool) {
        guard let primary = primaryPage, let detail = detailPage else { return }
        guard wide, let window = view.window else {
            primary.window.contentSafeTop = nil
            detail.window.contentSafeTop = nil
            return
        }
        // UIKit reserves a separate sidebar bar inset. Keep the detail column
        // below any visible floating top tab bar, while placing the leading
        // sidebar right below the status/window chrome whenever the floating
        // tab bar does not overlap it horizontally.
        let left = primary.window
        let right = detail.window
        let landscape = traitCollection.userInterfaceIdiom == .pad && view.bounds.width > view.bounds.height
        let statusEdge = window.convert(CGPoint(x: 0, y: max(window.safeAreaInsets.top, landscape ? 28 : 33)), to: nil)
        let tabBarHidden: Bool
        if #available(iOS 18.0, *) {
            tabBarHidden = tabHost?.isTabBarHidden == true
        } else {
            tabBarHidden = tabHost?.tabBar.isHidden == true
        }
        var detailEdge = view.convert(CGPoint(x: 0, y: view.safeAreaInsets.top), to: nil)
        if tabBarHidden {
            // The hidden system tab still contributes safe area to its host.
            // Use the window's status area as the reference for both toolbars so
            // sidebar, conversation, parallel and inspector headers share one axis.
            detailEdge = statusEdge
        } else {
            if #available(iOS 26.0, *), let guide = tabHost?.contentLayoutGuide,
               let owner = guide.owningView {
                let tabEdge = owner.convert(CGPoint(x: 0, y: guide.layoutFrame.minY), to: nil)
                detailEdge.y = max(detailEdge.y, tabEdge.y)
            }
            if let detailContainer = detail.navigationController?.viewIfLoaded {
                let containerEdge = detailContainer.convert(CGPoint(x: 0, y: detailContainer.safeAreaInsets.top), to: nil)
                detailEdge.y = max(detailEdge.y, containerEdge.y)
            }
        }
        if left.window != nil, !primary.barAtRoot {
            var sidebarEdge = detailEdge
            let hostFrame = tabHost?.viewIfLoaded.map { $0.convert($0.bounds, to: nil) } ?? window.bounds
            if tabBarHidden || !topTabBarOverlaps(left, in: hostFrame, clearanceTop: detailEdge.y) {
                sidebarEdge.y = min(detailEdge.y, statusEdge.y)
            }
            left.contentSafeTop = max(0, left.convert(sidebarEdge, from: nil).y)
        }
        if right.window != nil {
            right.contentSafeTop = max(0, right.convert(detailEdge, from: nil).y)
        }
    }

    private func topTabBarOverlaps(_ sidebar: UIView, in hostFrame: CGRect, clearanceTop: CGFloat) -> Bool {
        guard let tabHost, let hostView = tabHost.viewIfLoaded, sidebar.window != nil else {
            return false
        }
        let sidebarFrame = sidebar.convert(sidebar.bounds, to: nil)
        guard sidebarFrame.width > 0, hostFrame.width > 0 else { return false }
        let pillFrame = floatingTopTabBarFrame(in: hostView, hostFrame: hostFrame, maxBottom: clearanceTop) ?? {
            let width = min(hostFrame.width, 340)
            return CGRect(x: hostFrame.midX - width / 2, y: hostFrame.minY,
                          width: width, height: max(0, clearanceTop - hostFrame.minY))
        }()
        let margin: CGFloat = 8
        return sidebarFrame.minX < pillFrame.maxX + margin && sidebarFrame.maxX + margin > pillFrame.minX
    }

    private func floatingTopTabBarFrame(in hostView: UIView, hostFrame: CGRect, maxBottom: CGFloat) -> CGRect? {
        var queue = hostView.subviews.filter { subview in
            !subview.isHidden && subview.alpha > 0.01 && !view.isDescendant(of: subview)
        }
        var depth = 0
        while !queue.isEmpty && depth < 3 {
            var levelUnion: CGRect?
            var next: [UIView] = []
            for candidate in queue {
                let frame = candidate.convert(candidate.bounds, to: nil)
                guard !frame.isEmpty, frame.minY <= maxBottom else { continue }
                let isTopPill = frame.midY < hostFrame.midY &&
                    frame.width >= 80 && frame.width <= hostFrame.width - 40 &&
                    frame.height >= 28 && frame.height <= 96
                if isTopPill {
                    levelUnion = levelUnion.map { $0.union(frame) } ?? frame
                } else {
                    for child in candidate.subviews where !child.isHidden && child.alpha > 0.01 {
                        next.append(child)
                    }
                }
            }
            if let levelUnion { return levelUnion }
            queue = next
            depth += 1
        }
        return nil
    }

    func splitViewController(_ svc: UISplitViewController,
                             topColumnForCollapsingToProposedTopColumn proposedTopColumn: UISplitViewController.Column)
        -> UISplitViewController.Column { .primary }
}

private final class AttachmentPreview: QLPreviewController, QLPreviewControllerDataSource {
    private let item: AttachmentPreviewItem
    private let temporaryDirectory: URL?
    var onDeinit: (() -> Void)?

    init(url: URL, name: String, temporaryDirectory: URL? = nil) {
        item = AttachmentPreviewItem(url: url, name: name)
        self.temporaryDirectory = temporaryDirectory
        super.init(nibName: nil, bundle: nil)
        dataSource = self
    }

    convenience init(stagedFile: URL, name: String, mime: String) throws {
        let files = FileManager.default
        let directory = files.temporaryDirectory.appendingPathComponent("shioji-preview-" + UUID().uuidString, isDirectory: true)
        let suppliedName = (name as NSString).lastPathComponent
        let basename = ["", ".", "..", "/"].contains(suppliedName) ? "attachment" : suppliedName
        let ext = (basename as NSString).pathExtension.lowercased()
        let declaredType = mime == "application/octet-stream" ? nil : UTType(mimeType: mime)
        let extensionType = UTType(filenameExtension: ext)
        let compatible = declaredType.flatMap { type in
            extensionType.map { $0.conforms(to: type) || type.conforms(to: $0) }
        } ?? (declaredType == nil)
        let previewName = !ext.isEmpty && compatible ? basename : "attachment." + (declaredType?.preferredFilenameExtension ?? "bin")
        let local = directory.appendingPathComponent(previewName, isDirectory: false)
        try files.createDirectory(at: directory, withIntermediateDirectories: false, attributes: [.posixPermissions: 0o700])
        do {
            try files.linkItem(at: stagedFile, to: local)
        } catch {
            try? files.removeItem(at: directory)
            throw error
        }
        self.init(url: local, name: name, temporaryDirectory: directory)
    }

    deinit {
        onDeinit?()
        if let temporaryDirectory { try? FileManager.default.removeItem(at: temporaryDirectory) }
    }

    required init?(coder: NSCoder) { fatalError("init(coder:) has not been implemented") }

    func numberOfPreviewItems(in controller: QLPreviewController) -> Int { 1 }
    func previewController(_ controller: QLPreviewController, previewItemAt index: Int) -> QLPreviewItem { item }

    var canShowItem: Bool { QLPreviewController.canPreview(item) }
}

private final class AttachmentPreviewItem: NSObject, QLPreviewItem {
    let previewItemURL: URL?
    let previewItemTitle: String?

    init(url: URL, name: String) {
        previewItemURL = url
        previewItemTitle = name
    }
}
