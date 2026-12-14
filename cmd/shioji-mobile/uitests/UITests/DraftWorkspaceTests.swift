import XCTest
import UIKit

final class DraftWorkspaceTests: XCTestCase {
    private let app = XCUIApplication(bundleIdentifier: "ai.shioji.mobile")
    private func start(_ board: String = "create") {
        continueAfterFailure = false
        XCUIDevice.shared.orientation = UIDevice.current.userInterfaceIdiom == .pad ? .landscapeLeft : .portrait
        app.launchArguments = ["--preview-board-" + board]
        app.launch()
    }

    private func tap(_ label: String) {
        let item = app.descendants(matching: .any)[label].firstMatch
        XCTAssertTrue(item.waitForExistence(timeout: 7), app.debugDescription)
        item.tap()
    }

    private func capture(_ name: String) {
        RunLoop.current.run(until: Date(timeIntervalSinceNow: 0.7))
        let image = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
        image.name = name
        image.lifetime = .keepAlways
        add(image)
    }

    func testCreateAndSelect() {
        start()
        let editor = app.textFields["消息"].firstMatch
        XCTAssertTrue(editor.waitForExistence(timeout: 8))
        editor.tap()
        app.typeText("Check the login flow")
        tap("选择工作区，Shioji")
        capture("workspace-menu")
        tap("新建工作区")
        tap("添加主目录")
        tap("Design tools")
        tap("选择此目录")
        capture("create-workspace")
        tap("创建工作区")
        XCTAssertTrue(app.buttons["选择工作区，Design tools"].firstMatch.waitForExistence(timeout: 6), app.debugDescription)
        XCTAssertTrue((editor.value as? String)?.contains("Check the login flow") == true)
        capture("created-workspace")
    }

    func testChooseDeviceForNewWorkspace() {
        start("connected-device-catalogs")
        tap("新建会话")
        tap("选择工作区，Shioji iOS")
        capture("multiple-workspaces")
        tap("新建工作区")
        capture("choose-device")
        tap("家里 Mac mini")
        tap("添加主目录")
        tap("Design tools")
        tap("选择此目录")
        tap("创建工作区")
        XCTAssertTrue(app.buttons["选择工作区，Design tools"].firstMatch.waitForExistence(timeout: 6), app.debugDescription)
        capture("selected-remote")
    }

    func testVerifyIdentityAndSelectWorkspace() {
        start()
        tap("选择工作区，Shioji")
        tap("添加设备")
        for (field, value) in [("主机", "debian.local"), ("用户名", "dev")] {
            let input = app.textFields[field].firstMatch
            XCTAssertTrue(input.waitForExistence(timeout: 5), app.debugDescription)
            input.tap()
            app.typeText(value)
        }
        tap("检查连接")
        XCTAssertTrue(app.alerts.firstMatch.waitForExistence(timeout: 5), app.debugDescription)
        capture("confirm-host")
        tap("信任并继续")
        tap("验证 SSH 登录")
        tap("Shioji Mac")
        XCTAssertTrue(app.buttons["选择工作区，Shioji Mac"].firstMatch.waitForExistence(timeout: 6), app.debugDescription)
    }

    func testCancelPair() {
        start()
        tap("选择工作区，Shioji")
        tap("添加设备")
        XCTAssertTrue(app.buttons["检查连接"].firstMatch.waitForExistence(timeout: 5), app.debugDescription)
        capture("pair-device")
        tap("取消")
        XCTAssertTrue(app.buttons["选择工作区，Shioji"].firstMatch.waitForExistence(timeout: 5))
    }
}
