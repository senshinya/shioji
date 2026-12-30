import UIKit

final class RowContextMenus: NSObject, UIContextMenuInteractionDelegate {
    private struct Command {
        let id: String
        let title: String
        let symbol: String?
        let attributes: UIMenuElement.Attributes

        init?(_ data: [String: Any]) {
            guard let id = data["id"] as? String, let title = data["title"] as? String else { return nil }
            self.id = id
            self.title = title
            symbol = data["symbol"] as? String
            var attributes: UIMenuElement.Attributes = []
            if data["destructive"] as? Bool == true { attributes.insert(.destructive) }
            if data["disabled"] as? Bool == true { attributes.insert(.disabled) }
            self.attributes = attributes
        }
    }

    private struct Row {
        let key: String
        let node: UInt64?
        let rect: CGRect
        let commands: [Command]
        let preview: Bool
        let message: Message?

        init?(_ data: [String: Any]) {
            guard let key = data["key"] as? String,
                  let rect = data["rect"] as? [Double], rect.count == 4 else { return nil }
            self.key = key
            node = (data["node"] as? String).flatMap { UInt64($0) }
            self.rect = CGRect(x: rect[0], y: rect[1], width: rect[2], height: rect[3])
            commands = (data["commands"] as? [[String: Any]] ?? []).compactMap(Command.init)
            preview = data["preview"] as? Bool ?? false
            message = (data["message"] as? [String: Any]).map {
                Message(text: $0["text"] as? String ?? "", attachments: $0["attachments"] as? [String] ?? [])
            }
        }
    }

    private struct Message {
        let text: String
        let attachments: [String]
    }

    private let window: Int
    var canvasColor: UIColor
    private var sequence = 0
    private var rows: [Row] = []
    private var excluded: [CGRect] = []
    private var active: Row?
    private var picked: (key: String, action: String)?
    private var conversationPreview: ConversationContextPreview?

    init(view: UIView, window: Int, canvasColor: UIColor = .systemBackground) {
        self.window = window
        self.canvasColor = canvasColor
        super.init()
        view.addInteraction(UIContextMenuInteraction(delegate: self))
    }

    func update(sequence: Int, rows: [[String: Any]], excluded: [[Double]] = []) {
        guard sequence > self.sequence else { return }
        self.sequence = sequence
        self.rows = rows.compactMap(Row.init)
        self.excluded = excluded.compactMap { rect in
            guard rect.count == 4 else { return nil }
            return CGRect(x: rect[0], y: rect[1], width: rect[2], height: rect[3])
        }
    }

    func accessibilityActions(node: UInt64) -> [UIAccessibilityCustomAction]? {
        guard let row = rows.first(where: { $0.node == node }) else { return nil }
        return row.commands.filter { !$0.attributes.contains(.disabled) }.map { command in
            UIAccessibilityCustomAction(name: command.title) { [weak self] _ in
                guard let self, let current = self.rows.first(where: { $0.key == row.key && $0.node == node }),
                      current.commands.contains(where: { $0.id == command.id && !$0.attributes.contains(.disabled) })
                else { return false }
                self.emit(key: current.key, action: command.id)
                return true
            }
        }
    }

    func mountPreview(_ child: UIViewController, request: String) {
        guard let preview = conversationPreview, preview.request == request else { return }
        preview.mount(child)
    }

    func fitPreview(height: CGFloat, request: String) {
        guard let preview = conversationPreview, preview.request == request else { return }
        preview.fit(height: height)
    }

    func contextMenuInteraction(_ interaction: UIContextMenuInteraction,
                                configurationForMenuAtLocation location: CGPoint) -> UIContextMenuConfiguration? {
        guard let view = interaction.view, view.safeAreaLayoutGuide.layoutFrame.contains(location),
              !excluded.contains(where: { $0.contains(location) }),
              let row = rows.last(where: { $0.rect.contains(location) }) else { return nil }
        active = row
        picked = nil
        let provider: UIContextMenuContentPreviewProvider?
        if let message = row.message {
            let viewport = view.window?.bounds ?? view.bounds
            let fill = canvasColor
            provider = {
                QueuedMessageContextPreview(text: message.text, attachments: message.attachments, viewport: viewport.size, canvasColor: fill)
            }
        } else if row.preview {
            let viewport = view.window?.bounds ?? view.bounds
            let preview = ConversationContextPreview(size: CGSize(
                width: min(370, viewport.width - 32), height: viewport.height * 2 / 3), canvasColor: canvasColor)
            conversationPreview = preview
            // The Metal surface needs a window to measure its first frame.
            // Size it during the row highlight, before UIKit places the menu.
            preview.view.frame = CGRect(origin: .zero, size: preview.preferredContentSize)
            preview.view.isHidden = true
            view.addSubview(preview.view)
            emit(key: row.key, action: "preview", request: preview.request)
            provider = {
                preview.view.removeFromSuperview()
                preview.view.isHidden = false
                return preview
            }
        } else {
            provider = nil
        }
        let actions: UIContextMenuActionProvider? = row.commands.isEmpty ? nil : { [weak self] _ in
            UIMenu(children: row.commands.map { command in
                UIAction(title: command.title, image: command.symbol.flatMap { UIImage(systemName: $0) },
                         attributes: command.attributes) { [weak self] _ in
                    self?.picked = (row.key, command.id)
                }
            })
        }
        return UIContextMenuConfiguration(identifier: row.key as NSString, previewProvider: provider, actionProvider: actions)
    }

    func contextMenuInteraction(_ interaction: UIContextMenuInteraction,
                                previewForHighlightingMenuWithConfiguration configuration: UIContextMenuConfiguration) -> UITargetedPreview? {
        preview(in: interaction.view)
    }

    func contextMenuInteraction(_ interaction: UIContextMenuInteraction,
                                previewForDismissingMenuWithConfiguration configuration: UIContextMenuConfiguration) -> UITargetedPreview? {
        preview(in: interaction.view)
    }

    private func preview(in view: UIView?) -> UITargetedPreview? {
        guard let view, let rect = active?.rect.intersection(view.bounds), !rect.isEmpty,
              let snapshot = captureSnapshot(of: view, rect: rect) else { return nil }
        let parameters = UIPreviewParameters()
        parameters.backgroundColor = .clear
        if active?.preview == true { parameters.shadowPath = UIBezierPath() }
        parameters.visiblePath = UIBezierPath(roundedRect: snapshot.bounds, cornerRadius: 10)
        let target = UIPreviewTarget(container: view, center: CGPoint(x: rect.midX, y: rect.midY))
        return UITargetedPreview(view: snapshot, parameters: parameters, target: target)
    }

    private func captureSnapshot(of view: UIView, rect: CGRect) -> UIView? {
        // Render into an explicit 8-bit sRGB bitmap context rather than
        // resizableSnapshotView so CAMetalLayer surfaces do not brighten in dark mode.
        let format = UIGraphicsImageRendererFormat.default()
        format.preferredRange = .standard
        format.opaque = true
        format.scale = view.window?.screen.scale ?? UIScreen.main.scale
        let fill = (view.backgroundColor ?? canvasColor).resolvedColor(with: view.traitCollection)
        var captured = false
        let image = UIGraphicsImageRenderer(size: rect.size, format: format).image { ctx in
            fill.setFill()
            ctx.fill(CGRect(origin: .zero, size: rect.size))
            captured = view.drawHierarchy(
                in: CGRect(x: -rect.minX, y: -rect.minY, width: view.bounds.width, height: view.bounds.height),
                afterScreenUpdates: false
            )
        }
        if captured {
            let imageView = UIImageView(image: image)
            imageView.frame = CGRect(origin: .zero, size: rect.size)
            imageView.isOpaque = true
            return imageView
        }
        return view.resizableSnapshotView(from: rect, afterScreenUpdates: false, withCapInsets: .zero)
    }

    func contextMenuInteraction(_ interaction: UIContextMenuInteraction,
                                willPerformPreviewActionForMenuWith configuration: UIContextMenuConfiguration,
                                animator: any UIContextMenuInteractionCommitAnimating) {
        guard let row = active else { return }
        animator.preferredCommitStyle = .dismiss
        if row.preview {
            picked = (row.key, "open")
        }
    }

    func contextMenuInteraction(_ interaction: UIContextMenuInteraction, willEndFor configuration: UIContextMenuConfiguration,
                                animator: (any UIContextMenuInteractionAnimating)?) {
        // A short hold can end during highlight without asking for the provider.
        let preview = conversationPreview
        if preview?.viewIfLoaded?.isHidden == true { preview?.view.removeFromSuperview() }
        conversationPreview = nil
        let complete = { [weak self] in
            guard let self else { return }
            if let preview {
                self.emit(key: "", action: "closePreview", request: preview.request)
            }
            guard self.conversationPreview == nil else { return }
            self.active = nil
            if let picked = self.picked {
                self.picked = nil
                self.emit(key: picked.key, action: picked.action)
            }
        }
        if let animator {
            animator.addCompletion(complete)
        } else {
            DispatchQueue.main.async(execute: complete)
        }
    }

    private func emit(key: String, action: String, request: String = "") {
        PluginHost.emit("shiojiUIKit", "rowContextAction", [
            "window": window, "key": key, "action": action, "request": request,
        ])
    }
}

private final class QueuedMessageContextPreview: UIViewController {
    private let text: String
    private let attachments: [String]
    private let viewport: CGSize
    private let canvasColor: UIColor

    init(text: String, attachments: [String], viewport: CGSize, canvasColor: UIColor) {
        self.text = text
        self.attachments = attachments
        self.viewport = viewport
        self.canvasColor = canvasColor
        super.init(nibName: nil, bundle: nil)
        loadViewIfNeeded()
    }

    required init?(coder: NSCoder) { fatalError() }

    override func loadView() {
        let scroll = UIScrollView()
        scroll.backgroundColor = canvasColor
        scroll.alwaysBounceVertical = false
        scroll.accessibilityIdentifier = "queuedMessagePreview"
        let inset: CGFloat = 16
        let width = min(370, viewport.width - 2 * inset)
        let contentWidth = max(120, width - 2 * inset)
        let stack = UIStackView()
        stack.axis = .vertical
        stack.spacing = 8
        stack.translatesAutoresizingMaskIntoConstraints = false
        if !text.isEmpty {
            let body = UILabel()
            body.font = .preferredFont(forTextStyle: .body)
            body.adjustsFontForContentSizeCategory = true
            body.textColor = .label
            body.numberOfLines = 0
            body.lineBreakMode = .byWordWrapping
            body.preferredMaxLayoutWidth = contentWidth
            body.text = text
            stack.addArrangedSubview(body)
        }
        if !attachments.isEmpty {
            let files = UILabel()
            files.font = .preferredFont(forTextStyle: .footnote)
            files.adjustsFontForContentSizeCategory = true
            files.textColor = .secondaryLabel
            files.numberOfLines = 0
            files.lineBreakMode = .byWordWrapping
            files.preferredMaxLayoutWidth = contentWidth
            files.text = attachments.joined(separator: "\n")
            stack.addArrangedSubview(files)
        }
        let content = stack.systemLayoutSizeFitting(
            CGSize(width: contentWidth, height: UIView.layoutFittingCompressedSize.height),
            withHorizontalFittingPriority: .required,
            verticalFittingPriority: .fittingSizeLevel
        )
        let maxHeight = max(220, viewport.height * 0.55)
        preferredContentSize = CGSize(width: width, height: min(ceil(content.height) + 2 * inset, maxHeight))
        scroll.addSubview(stack)
        NSLayoutConstraint.activate([
            stack.topAnchor.constraint(equalTo: scroll.contentLayoutGuide.topAnchor, constant: inset),
            stack.bottomAnchor.constraint(equalTo: scroll.contentLayoutGuide.bottomAnchor, constant: -inset),
            stack.leadingAnchor.constraint(equalTo: scroll.contentLayoutGuide.leadingAnchor, constant: inset),
            stack.trailingAnchor.constraint(equalTo: scroll.contentLayoutGuide.trailingAnchor, constant: -inset),
            stack.widthAnchor.constraint(equalTo: scroll.frameLayoutGuide.widthAnchor, constant: -2 * inset),
        ])
        view = scroll
    }
}

private final class ConversationContextPreview: UIViewController {
    let request = UUID().uuidString
    private let maximumSize: CGSize
    private let loading = UILabel()
    private let canvasColor: UIColor

    init(size: CGSize, canvasColor: UIColor) {
        maximumSize = size
        self.canvasColor = canvasColor
        super.init(nibName: nil, bundle: nil)
        preferredContentSize = CGSize(width: size.width, height: 88)
    }

    required init?(coder: NSCoder) { fatalError() }

    override func loadView() {
        let container = UIView()
        container.backgroundColor = canvasColor
        container.clipsToBounds = true
        container.accessibilityIdentifier = "archiveConversationPreview"
        loading.backgroundColor = canvasColor
        loading.text = "正在读取会话…"
        loading.font = .preferredFont(forTextStyle: .subheadline)
        loading.textColor = .secondaryLabel
        loading.adjustsFontForContentSizeCategory = true
        loading.textAlignment = .center
        loading.autoresizingMask = [.flexibleWidth, .flexibleHeight]
        loading.frame = container.bounds
        container.addSubview(loading)
        view = container
    }

    func mount(_ child: UIViewController) {
        loadViewIfNeeded()
        addChild(child)
        let content = child.view!
        content.isUserInteractionEnabled = false
        // Keep the loading cover until Go has rendered the latest page at
        // its measured height. A cold first frame can contain just the footer.
        view.insertSubview(content, at: 0)
        layoutContent()
        child.didMove(toParent: self)
    }

    func fit(height: CGFloat) {
        let height = min(ceil(height), maximumSize.height)
        if height > preferredContentSize.height {
            preferredContentSize = CGSize(width: maximumSize.width, height: height)
        }
        loading.removeFromSuperview()
    }

    override func viewDidLayoutSubviews() {
        super.viewDidLayoutSubviews()
        layoutContent()
    }

    private func layoutContent() {
        // Keep the Metal surface at its measurement size. UIKit presents only
        // the bottom-aligned content and owns the entire menu transition.
        let height = maximumSize.height * min(1, view.bounds.width / maximumSize.width)
        children.first?.view.frame = CGRect(x: 0, y: view.bounds.height - height,
                                            width: view.bounds.width, height: height)
    }
}
