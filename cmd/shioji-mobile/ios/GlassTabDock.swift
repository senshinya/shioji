import UIKit

// The split view owns the detail pane, so the sidebar bar selects its content
// without switching the root tab controller away from the split view.
final class GlassTabDock: UIView, UITabBarDelegate {
    private let bar = UITabBar()
    private let buttonSide: CGFloat = 52
    // The standalone iPad tab bar reserves space below its row of controls.
    private let bottomInset: CGFloat = 10
    private let compose: UIButton
    private var safeBottom: NSLayoutConstraint?
    private var landscapeBottom: NSLayoutConstraint?
    var onTap: ((Int) -> Void)?

    init(items: [UITabBarItem], pencil: UIImage?) {
        var config: UIButton.Configuration
        if #available(iOS 26.0, *) {
            config = .glass()
        } else {
            config = .gray()
        }
        config.image = pencil ?? UIImage(systemName: "square.and.pencil")
        config.baseForegroundColor = .label
        config.cornerStyle = .capsule
        compose = UIButton(configuration: config)
        super.init(frame: .zero)
        translatesAutoresizingMaskIntoConstraints = false
        bar.tintColor = .label
        bar.itemPositioning = .fill
        bar.items = items.enumerated().map { index, item in
            let tab = UITabBarItem(title: nil, image: item.image, tag: index)
            tab.accessibilityLabel = item.title
            return tab
        }
        bar.selectedItem = bar.items?.first
        bar.delegate = self
        compose.accessibilityLabel = "新建会话"
        let composeIndex = items.count
        compose.addAction(UIAction { [weak self] _ in self?.onTap?(composeIndex) }, for: .touchUpInside)
        addSubview(bar)
        addSubview(compose)
    }

    required init?(coder: NSCoder) { fatalError() }

    func tabBar(_ tabBar: UITabBar, didSelect item: UITabBarItem) {
        onTap?(item.tag)
    }

    func setLandscape(_ enabled: Bool) {
        guard let safeBottom, let landscapeBottom, landscapeBottom.isActive != enabled else { return }
        (enabled ? safeBottom : landscapeBottom).isActive = false
        (enabled ? landscapeBottom : safeBottom).isActive = true
    }

    func install(in page: UIView) {
        page.addSubview(self)
        let safe = page.safeAreaLayoutGuide
        let bottom = bottomAnchor.constraint(equalTo: safe.bottomAnchor, constant: -10)
        safeBottom = bottom
        landscapeBottom = bottomAnchor.constraint(equalTo: page.bottomAnchor, constant: -16)
        NSLayoutConstraint.activate([
            leadingAnchor.constraint(equalTo: safe.leadingAnchor, constant: 11),
            trailingAnchor.constraint(equalTo: safe.trailingAnchor, constant: -11),
            bottom,
            heightAnchor.constraint(equalToConstant: buttonSide + bottomInset),
        ])
    }

    override func layoutSubviews() {
        super.layoutSubviews()
        // UITabBar provides its own horizontal glass insets.
        let (button, tabs) = bounds.divided(atDistance: buttonSide, from: .maxXEdge)
        bar.frame = tabs
        compose.frame = CGRect(origin: button.origin, size: CGSize(width: buttonSide, height: buttonSide))
    }

    func select(_ target: Int, disabled: Bool) {
        compose.isEnabled = !disabled
        guard let items = bar.items, items.indices.contains(target), bar.selectedItem !== items[target] else { return }
        bar.selectedItem = items[target]
    }
}
