import XCTest

final class TabSelectionUITests: XCTestCase {
    func testTabNamesRemainAccessibleWhenUnselected() throws {
        continueAfterFailure = false
        let app = XCUIApplication(bundleIdentifier: "ai.shioji.mobile")
        app.launchArguments = ["--preview"]
        app.launch()
        let phone = UIDevice.current.userInterfaceIdiom == .phone
        let names = ["会话", "设备", "设置", "设备", "会话"]
        let buttons = phone ? app.tabBars.buttons : app.buttons
        for name in names {
            let tab = buttons[name].firstMatch
            XCTAssertTrue(tab.waitForExistence(timeout: 10), name)
            tab.tap()
            if phone {
                XCTAssertTrue(tab.isSelected, name)
            }
            let capture = XCTAttachment(screenshot: app.screenshot())
            capture.name = "选择" + name
            capture.lifetime = .keepAlways
            add(capture)
            if !phone && name == "设置" {
                let close = app.buttons["完成"].firstMatch
                XCTAssertTrue(close.waitForExistence(timeout: 4))
                close.tap()
            }
        }
    }
}
