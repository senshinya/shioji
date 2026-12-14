import XCTest

final class TabSelectionUITests: XCTestCase {
    func testTabNamesRemainAccessibleWhenUnselected() throws {
        continueAfterFailure = false
        let app = XCUIApplication(bundleIdentifier: "ai.shioji.mobile")
        app.launchArguments = ["--preview"]
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        if !phone { XCUIDevice.shared.orientation = .landscapeLeft }
        app.launch()
        let names = ["会话", "设备", "设置", "设备", "会话"]
        let buttons = phone ? app.tabBars.buttons : app.buttons
        for name in names {
            let tab = buttons[name].firstMatch
            XCTAssertTrue(tab.waitForExistence(timeout: 10), name)
            tab.tap()
            if phone {
                XCTAssertTrue(tab.isSelected, name)
                if #available(iOS 27.0, *) {
                    for title in ["会话", "设备", "设置"] {
                        let frame = buttons[title].firstMatch.frame
                        XCTAssertGreaterThanOrEqual(frame.height, 44)
                        XCTAssertEqual(frame.width - frame.height, title == name ? 34 : 0, accuracy: 1, title)
                    }
                }
            }
            let capture = XCTAttachment(screenshot: app.screenshot())
            capture.name = "选择" + name
            capture.lifetime = .keepAlways
            add(capture)
            if !phone {
                XCTAssertTrue(tab.isSelected, name)
                for title in ["会话", "设备", "设置"] {
                    let frame = buttons[title].firstMatch.frame
                    XCTAssertGreaterThanOrEqual(frame.height, 44)
                    XCTAssertEqual(frame.width - frame.height, title == name ? 34 : 0, accuracy: 1, title)
                }
                if name == "设置" {
                    XCTAssertTrue(app.textFields["搜索设置"].firstMatch.waitForExistence(timeout: 4))
                    XCTAssertFalse(app.sheets.firstMatch.exists)
                }
            }
        }
    }
}
