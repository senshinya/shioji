import UIKit

// A single, constant-width selection travels underneath the icons. Keep
// the labels laid out even when hidden so their width never drives the lens.
final class GlassTabDock: UIView {
    private let track = UIVisualEffectView()
    private let selection = UIView()
    private let compose = UIVisualEffectView()
    private var buttons = [UIButton]()
    private var icons = [UIImageView]()
    private var labels = [UILabel]()
    private let sidebar: Bool
    private var index = 0
    private var lastSize = CGSize.zero
    private var hiddenObservation: NSKeyValueObservation?
    var onTap: ((Int) -> Void)?

    init(items: [UITabBarItem], pencil: UIImage?, sidebar: Bool) {
        self.sidebar = sidebar
        super.init(frame: .zero)
        translatesAutoresizingMaskIntoConstraints = false
        for surface in [track, compose] {
            if #available(iOS 26, *) {
                surface.effect = UIGlassEffect(style: .regular)
                surface.cornerConfiguration = .capsule()
            } else {
                surface.effect = UIBlurEffect(style: .systemMaterial)
                surface.clipsToBounds = true
            }
            addSubview(surface)
        }
        selection.backgroundColor = UIColor.label.withAlphaComponent(0.08)
        selection.isUserInteractionEnabled = false
        track.contentView.addSubview(selection)
        for item in items {
            let button = makeButton(item.title ?? "", in: track)
            let icon = UIImageView(image: item.image)
            icon.tintColor = .label
            icon.contentMode = .scaleAspectFit
            button.addSubview(icon)
            icons.append(icon)
            let label = UILabel()
            label.font = .systemFont(ofSize: 14, weight: .semibold)
            label.text = item.title
            label.sizeToFit()
            button.addSubview(label)
            labels.append(label)
        }
        let create = makeButton("新建会话", in: compose)
        create.tintColor = .label
        create.setImage(pencil, for: .normal)
    }

    required init?(coder: NSCoder) { fatalError() }

    private func makeButton(_ name: String, in surface: UIVisualEffectView) -> UIButton {
        let button = UIButton(type: .custom)
        button.accessibilityLabel = name
        button.tag = buttons.count
        button.addTarget(self, action: #selector(tapped), for: .touchUpInside)
        surface.contentView.addSubview(button)
        buttons.append(button)
        return button
    }

    @objc private func tapped(_ button: UIButton) {
        UISelectionFeedbackGenerator().selectionChanged()
        onTap?(button.tag)
    }

    func install(in page: UIView) {
        page.addSubview(self)
        let safe = page.safeAreaLayoutGuide
        NSLayoutConstraint.activate([
            leadingAnchor.constraint(equalTo: safe.leadingAnchor, constant: 11),
            trailingAnchor.constraint(equalTo: safe.trailingAnchor, constant: -11),
            bottomAnchor.constraint(equalTo: safe.bottomAnchor, constant: -10),
            heightAnchor.constraint(equalToConstant: 56),
        ])
    }

    // UIKit still owns hit testing, VoiceOver, the prominent action, safe
    // area and navigation transitions. Only replace its stretching artwork.
    func mirror(_ bar: UITabBar) {
        guard let parent = bar.superview else { return }
        isUserInteractionEnabled = false
        accessibilityElementsHidden = true
        parent.insertSubview(self, aboveSubview: bar)
        NSLayoutConstraint.activate([
            leadingAnchor.constraint(equalTo: bar.leadingAnchor, constant: 20),
            trailingAnchor.constraint(equalTo: bar.trailingAnchor, constant: -20),
            topAnchor.constraint(equalTo: bar.topAnchor),
            heightAnchor.constraint(equalToConstant: 62),
        ])
        bar.mask = UIView()
        hiddenObservation = bar.observe(\.isHidden, options: [.initial, .new]) { [weak self] bar, _ in
            self?.isHidden = bar.isHidden
        }
    }

    override func layoutSubviews() {
        super.layoutSubviews()
        guard bounds.size != lastSize, bounds.width > 0 else { return }
        lastSize = bounds.size
        let h = bounds.height
        track.frame = CGRect(x: 0, y: 0, width: bounds.width - h - 8, height: h)
        compose.frame = CGRect(x: bounds.width - h, y: 0, width: h, height: h)
        buttons.last?.frame = compose.bounds
        if #unavailable(iOS 26) {
            track.layer.cornerRadius = h/2
            compose.layer.cornerRadius = h/2
        }
        layoutSelection()
    }

    func select(_ target: Int, disabled: Bool = false, animated: Bool) {
        buttons.last?.isEnabled = !disabled
        guard labels.indices.contains(target), index != target else { return }
        index = target
        if animated && window != nil && !isHidden && !UIAccessibility.isReduceMotionEnabled {
            UIView.animate(withDuration: 0.26, delay: 0,
                           options: [.beginFromCurrentState, .allowUserInteraction, .curveEaseOut]) {
                self.layoutSelection()
            }
        } else {
            UIView.performWithoutAnimation { layoutSelection() }
        }
    }

    private func layoutSelection() {
        let inner = track.bounds.insetBy(dx: 4, dy: 4)
        let extra: CGFloat = sidebar ? 24 : 0
        let step = (inner.width - extra) / CGFloat(labels.count)
        let width = step + extra
        selection.bounds.size = CGSize(width: width, height: inner.height)
        selection.layer.cornerRadius = inner.height / 2
        selection.center = CGPoint(x: inner.minX + width/2 + step * CGFloat(index), y: inner.midY)
        let side: CGFloat = sidebar ? 20 : 24
        for i in labels.indices {
            let active = index == i
            let button = buttons[i]
            button.frame = CGRect(x: inner.minX + step * CGFloat(i) + (i > index ? extra : 0),
                                  y: inner.minY, width: active ? width : step, height: inner.height)
            button.isSelected = active
            let label = labels[i]
            let gap: CGFloat = 6
            let x = button.bounds.midX
            let y = button.bounds.midY
            icons[i].bounds.size = CGSize(width: side, height: side)
            icons[i].center = CGPoint(x: x - (active ? (label.bounds.width + gap)/2 : 0), y: y)
            label.center = CGPoint(x: icons[i].center.x + (side + label.bounds.width)/2 + gap, y: y)
            label.alpha = active ? 1 : 0
        }
    }
}
