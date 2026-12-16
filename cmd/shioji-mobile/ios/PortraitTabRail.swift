import UIKit

// A sibling of the tab host, so pushes and interactive back gestures stay
// inside the content column. Keep the original navigation stacks mounted.
final class PortraitTabRail: UIView {
    private weak var host: UITabBarController?
    private let column = UIView()
    private var buttons = [UIButton]()
    private var selectedIndex = 0
    private(set) var visible = false
    var onTap: ((Int) -> Void)?
    var onChange: ((Bool) -> Void)?

    init(items: [UITabBarItem], pencil: UIImage?, canvas: UIColor) {
        super.init(frame: .zero)
        column.backgroundColor = canvas
        addSubview(column)
        for index in [3, 0, 1, 2] {
            let compose = index == 3
            let icon = compose ? pencil ?? UIImage(systemName: "square.and.pencil") : items[index].image
            let image = icon?.preparingThumbnail(of: CGSize(width: 22, height: 22))?.withRenderingMode(.alwaysTemplate) ?? icon
            let button = UIButton(configuration: .plain())
            button.tintColor = .label
            button.configurationUpdateHandler = { button in
                let active = compose || button.isSelected
                var config: UIButton.Configuration
                if #available(iOS 26.0, *) {
                    config = active || button.isHighlighted ? .glass() : .plain()
                } else {
                    config = button.isSelected ? .gray() : .plain()
                }
                config.image = image
                config.contentInsets = .zero
                config.baseForegroundColor = active ? .label : .secondaryLabel
                button.configuration = config
            }
            button.tag = index
            button.accessibilityLabel = compose ? "新建会话" : items[index].title
            button.accessibilityIdentifier = "portrait-tab-\(index)"
            button.addTarget(self, action: #selector(tapped), for: .touchUpInside)
            column.addSubview(button)
            buttons.append(button)
        }
    }

    required init?(coder: NSCoder) { fatalError() }

    func install(beside tabs: UITabBarController) {
        host = tabs
        let root = Host.shared.root.view!
        frame = root.bounds
        autoresizingMask = [.flexibleWidth, .flexibleHeight]
        root.addSubview(self)
        setNeedsLayout()
        layoutIfNeeded()
    }

    override func point(inside point: CGPoint, with event: UIEvent?) -> Bool {
        visible && column.frame.contains(point)
    }

    override func layoutSubviews() {
        super.layoutSubviews()
        let show = bounds.width >= 600 && bounds.height >= bounds.width
        let changed = visible != show
        visible = show
        column.isHidden = !show
        let width: CGFloat = show ? 72 : 0
        column.frame = CGRect(x: 0, y: 0, width: width, height: bounds.height)
        if let view = host?.view, view.superview === superview {
            view.frame = CGRect(x: width, y: 0, width: bounds.width - width, height: bounds.height)
        }
        if show {
            for (i, button) in buttons.enumerated() {
                button.frame = CGRect(x: 6, y: max(44, safeAreaInsets.top) + 8 + CGFloat(i) * 68, width: 60, height: 60)
            }
            select(selectedIndex)
        }
        if changed { onChange?(show) }
    }

    func select(_ index: Int) {
        selectedIndex = index
        for button in buttons where button.isSelected != (button.tag == index) {
            button.isSelected = button.tag == index
        }
    }

    @objc private func tapped(_ button: UIButton) {
        UISelectionFeedbackGenerator().selectionChanged()
        onTap?(button.tag)
    }
}
