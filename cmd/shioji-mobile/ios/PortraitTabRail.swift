import UIKit

// A sibling of the tab host, so pushes and interactive back gestures stay
// inside the content column. Keep the original navigation stacks mounted.
final class PortraitTabRail: UIView {
    private weak var host: UITabBarController?
    private let column = UIView()
    private let selection = UIView()
    private var buttons = [UIButton]()
    private var selectedIndex = 0
    private(set) var visible = false
    var onTap: ((Int) -> Void)?
    var onChange: ((Bool) -> Void)?

    init(items: [UITabBarItem], pencil: UIImage?, canvas: UIColor) {
        super.init(frame: .zero)
        column.backgroundColor = canvas
        addSubview(column)
        selection.backgroundColor = UIColor.label.withAlphaComponent(0.09)
        selection.layer.cornerRadius = 16
        column.addSubview(selection)
        for index in [3, 0, 1, 2] {
            let compose = index == 3
            let title = compose ? "新建" : items[index].title
            let icon = compose ? pencil : items[index].image
            var config = UIButton.Configuration.plain()
            config.image = icon?.preparingThumbnail(of: CGSize(width: 22, height: 22))?.withRenderingMode(.alwaysTemplate) ?? icon
            config.imagePlacement = .top
            config.imagePadding = 4
            config.contentInsets = .zero
            config.baseForegroundColor = .label
            config.attributedTitle = AttributedString(title ?? "", attributes: AttributeContainer([.font: UIFont.systemFont(ofSize: 12, weight: .medium)]))
            let button = UIButton(configuration: config)
            button.tag = index
            button.accessibilityLabel = compose ? "新建会话" : title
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
            select(selectedIndex, animated: false)
        }
        if changed { onChange?(show) }
    }

    func select(_ index: Int, animated: Bool) {
        let move = visible && animated && selectedIndex != index
        selectedIndex = index
        for button in buttons {
            let selected = button.tag == index
            button.alpha = selected || button.tag == 3 ? 1 : 0.62
            if selected { button.accessibilityTraits.insert(.selected) }
            else { button.accessibilityTraits.remove(.selected) }
            if selected && selection.frame != button.frame {
                let update = { self.selection.frame = button.frame }
                if move {
                    UIView.animate(withDuration: 0.26, delay: 0, options: [.beginFromCurrentState, .curveEaseOut, .allowUserInteraction], animations: update)
                } else { update() }
            }
        }
    }

    @objc private func tapped(_ button: UIButton) {
        UISelectionFeedbackGenerator().selectionChanged()
        onTap?(button.tag)
    }
}
