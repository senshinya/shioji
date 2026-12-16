import XCTest
import UIKit

final class TabSelectionUITests: XCTestCase {
    // Sample the glyph, excluding the surrounding glass and its highlights.
    private func iconBounds(in button: XCUIElement, screenshot: CGImage, scale: CGFloat) throws -> CGRect {
        let frame = button.frame
        let sample = CGRect(x: frame.midX - 16, y: frame.midY - 16, width: 32, height: 32)
            .applying(CGAffineTransform(scaleX: scale, y: scale)).integral
        let crop = try XCTUnwrap(screenshot.cropping(to: sample))
        let gray = try XCTUnwrap(CGContext(data: nil, width: crop.width, height: crop.height,
                                           bitsPerComponent: 8, bytesPerRow: 0, space: CGColorSpaceCreateDeviceGray(),
                                           bitmapInfo: CGImageAlphaInfo.none.rawValue))
        gray.draw(crop, in: CGRect(origin: .zero, size: sample.size))
        let pixels = try XCTUnwrap(gray.data?.assumingMemoryBound(to: UInt8.self))
        let dark = pixels[0] < 128
        var ink = CGRect.null
        for y in 0..<crop.height {
            for x in 0..<crop.width where (pixels[y * gray.bytesPerRow + x] >= 128) == dark {
                ink = ink.union(CGRect(x: x, y: y, width: 1, height: 1))
            }
        }
        XCTAssertFalse(ink.isNull, button.label)
        return ink.offsetBy(dx: sample.minX, dy: sample.minY)
            .applying(CGAffineTransform(scaleX: 1 / scale, y: 1 / scale))
    }

    func testTabNamesRemainAccessibleWhenUnselected() throws {
        continueAfterFailure = false
        let app = XCUIApplication(bundleIdentifier: "ai.shioji.mobile")
        app.launchArguments = ["--preview"]
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        app.launch()
        let buttons = app.tabBars.buttons
        let names = ["会话", "设备", "设置"]
        for name in names + ["设备", "会话"] {
            let tab = buttons[name].firstMatch
            XCTAssertTrue(tab.waitForExistence(timeout: 10), name)
            tab.tap()
            XCTAssertTrue(tab.wait(for: \.isSelected, toEqual: true, timeout: 5), name)
            if !phone && name == "设置" {
                XCTAssertTrue(app.textFields["搜索设置"].firstMatch.waitForExistence(timeout: 4))
                XCTAssertFalse(app.sheets.firstMatch.exists)
            }
            for title in names {
                let item = buttons[title].firstMatch
                XCTAssertTrue(item.isHittable, title)
                XCTAssertEqual(item.isSelected, title == name, title)
                XCTAssertGreaterThanOrEqual(item.frame.width, 44, title)
                XCTAssertGreaterThanOrEqual(item.frame.height, 44, title)
            }
            if #available(iOS 26.0, *) {
                let compose = app.buttons["新建会话"].firstMatch
                XCTAssertTrue(compose.isHittable)
                XCTAssertFalse(compose.isSelected)
                XCTAssertEqual(compose.frame.midY, tab.frame.midY, accuracy: 2)
                XCTAssertGreaterThanOrEqual(compose.frame.minX, buttons["设置"].firstMatch.frame.maxX)
            }
            let screenshot = XCUIScreen.main.screenshot()
            if phone, #available(iOS 26.0, *) {
                let image = try XCTUnwrap(screenshot.image.cgImage)
                let scale = CGFloat(image.width) / app.frame.width
                let compose = try iconBounds(in: app.buttons["新建会话"].firstMatch, screenshot: image, scale: scale)
                for title in names {
                    let icon = try iconBounds(in: buttons[title].firstMatch, screenshot: image, scale: scale)
                    XCTAssertEqual(icon.width, compose.width, accuracy: 0.5, title)
                    XCTAssertEqual(icon.height, compose.height, accuracy: 0.5, title)
                    XCTAssertEqual(icon.midY, compose.midY, accuracy: 0.5, title)
                }
            }
            let capture = XCTAttachment(screenshot: screenshot)
            capture.name = "选择" + name
            capture.lifetime = .keepAlways
            add(capture)
        }
        if !phone {
            XCUIDevice.shared.orientation = .portrait
            let compose = app.buttons["portrait-tab-3"].firstMatch
            XCTAssertTrue(compose.waitForExistence(timeout: 6))
            for (index, title) in (names + ["新建会话"]).enumerated() {
                let button = app.buttons["portrait-tab-\(index)"].firstMatch
                XCTAssertEqual(button.label, title)
                XCTAssertTrue(button.isHittable)
                XCTAssertGreaterThanOrEqual(min(button.frame.width, button.frame.height), 44)
            }
            let capture = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
            capture.name = "竖屏导航"
            capture.lifetime = .keepAlways
            add(capture)
            compose.tap()
            XCTAssertTrue(app.navigationBars["新建会话"].firstMatch.waitForExistence(timeout: 6))
        }
    }
}
