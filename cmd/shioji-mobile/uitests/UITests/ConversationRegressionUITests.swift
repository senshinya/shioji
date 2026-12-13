import XCTest

final class ConversationRegressionUITests: XCTestCase {
    func testPullToRefreshTabBarHidingAndComposerTyping() {
        continueAfterFailure = false
        XCUIDevice.shared.orientation = .portrait

        let app = XCUIApplication(bundleIdentifier: "ai.shioji.mobile")
        app.launchArguments = ["--preview-chat"]
        app.launch()

        let sessionRow = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "检查移动端会话体验")).firstMatch
        XCTAssertTrue(sessionRow.waitForExistence(timeout: 12), app.debugDescription)
        capture("01-session-list")

        // 1. Pull-to-refresh on 会话列表 (verify radial 12-spoke spinner).
        let topAnchor = app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.25))
        let pullTarget = app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.62))
        topAnchor.press(forDuration: 0.05, thenDragTo: pullTarget, withVelocity: .slow, thenHoldForDuration: 0.35)
        Thread.sleep(forTimeInterval: 0.3)
        capture("02-session-list-refreshing")
        Thread.sleep(forTimeInterval: 0.8)

        // 2. Switch to 设备 tab and pull-to-refresh there too.
        let devicesTab = app.tabBars.buttons["设备"].firstMatch
        XCTAssertTrue(devicesTab.waitForExistence(timeout: 5), app.debugDescription)
        devicesTab.tap()
        Thread.sleep(forTimeInterval: 0.4)
        capture("03-devices-tab")
        topAnchor.press(forDuration: 0.05, thenDragTo: pullTarget, withVelocity: .slow, thenHoldForDuration: 0.35)
        Thread.sleep(forTimeInterval: 0.3)
        capture("04-devices-refreshing")
        Thread.sleep(forTimeInterval: 0.8)

        // Switch back to 会话 tab and push into conversation detail page.
        let sessionsTab = app.tabBars.buttons["会话"].firstMatch
        XCTAssertTrue(sessionsTab.waitForExistence(timeout: 5), app.debugDescription)
        sessionsTab.tap()
        XCTAssertTrue(sessionRow.waitForExistence(timeout: 5), app.debugDescription)
        sessionRow.tap()

        // 3. Conversation detail page: bottom 3-tab bar must NOT appear, and
        // dock layout (queue + composer) must have no phantom gap.
        let composer = app.textFields["消息"].firstMatch
        XCTAssertTrue(composer.waitForExistence(timeout: 10), app.debugDescription)
        Thread.sleep(forTimeInterval: 0.5)
        capture("05-conversation-detail")

        let tabBarVisible = app.tabBars.buttons["设备"].exists && app.tabBars.buttons["设备"].isHittable
        XCTAssertFalse(tabBarVisible, "Bottom 3-tab bar must stay hidden inside conversation detail page")

        let queueList = app.scrollViews["待发消息列表"].firstMatch
        if queueList.exists {
            let gap = composer.frame.minY - queueList.frame.maxY
            XCTAssertLessThan(gap, 40, "Unexpected phantom gap (\(gap)pt) between queue and composer")
        }

        // 4. Tap composer and type continuously without losing focus or scrambling order.
        composer.tap()
        let keyboard = app.keyboards.firstMatch
        XCTAssertTrue(keyboard.waitForExistence(timeout: 5), "Keyboard did not appear when tapping composer")
        Thread.sleep(forTimeInterval: 0.3)

        app.typeText("Hello Shioji 123456")
        Thread.sleep(forTimeInterval: 0.25)
        XCTAssertEqual(composer.value as? String, "Hello Shioji 123456")
        XCTAssertTrue(keyboard.exists, "Keyboard/focus dropped during typing")

        app.typeText(" smooth typing")
        Thread.sleep(forTimeInterval: 0.3)
        XCTAssertEqual(composer.value as? String, "Hello Shioji 123456 smooth typing")
        capture("06-conversation-composer-typed")

        // 5. Navigate back to session list -> tab bar returns cleanly.
        let backBtn = app.navigationBars.buttons.element(boundBy: 0)
        XCTAssertTrue(backBtn.waitForExistence(timeout: 5), app.debugDescription)
        backBtn.tap()
        XCTAssertTrue(sessionsTab.waitForExistence(timeout: 5), "Tab bar should return on session list")
        Thread.sleep(forTimeInterval: 0.4)
        XCTAssertTrue(sessionRow.waitForExistence(timeout: 5))
        XCTAssertFalse(sessionRow.isSelected, "Returning to the compact list must clear the conversation highlight")
        capture("07-returned-to-session-list")
    }

    func testIPadSplitViewLayoutPullToRefreshAndComposerTyping() {
        continueAfterFailure = false
        XCUIDevice.shared.orientation = .landscapeLeft

        let app = XCUIApplication(bundleIdentifier: "ai.shioji.mobile")
        app.launchArguments = ["--preview-chat"]
        app.launch()

        let sessionRow = app.buttons.matching(NSPredicate(format: "label CONTAINS %@", "检查移动端会话体验")).firstMatch
        XCTAssertTrue(sessionRow.waitForExistence(timeout: 12), app.debugDescription)
        Thread.sleep(forTimeInterval: 0.5)
        capture("ipad-01-split-initial")

        // 1. Pull-to-refresh on sidebar session list.
        let sidebarTop = app.coordinate(withNormalizedOffset: CGVector(dx: 0.14, dy: 0.25))
        let sidebarPull = app.coordinate(withNormalizedOffset: CGVector(dx: 0.14, dy: 0.62))
        sidebarTop.press(forDuration: 0.05, thenDragTo: sidebarPull, withVelocity: .slow, thenHoldForDuration: 0.35)
        Thread.sleep(forTimeInterval: 0.25)
        capture("ipad-02-sidebar-pull-refresh")
        Thread.sleep(forTimeInterval: 0.8)

        // 2. Select session and verify split conversation detail layout + no phantom gap.
        sessionRow.tap()
        let composer = app.textFields["消息"].firstMatch
        XCTAssertTrue(composer.waitForExistence(timeout: 10), app.debugDescription)
        Thread.sleep(forTimeInterval: 0.5)
        XCTAssertTrue(sessionRow.isSelected, "The split sidebar must still identify the visible conversation")
        capture("ipad-03-split-conversation-detail")

        let queueList = app.scrollViews["待发消息列表"].firstMatch
        if queueList.exists {
            let gap = composer.frame.minY - queueList.frame.maxY
            XCTAssertLessThan(gap, 40, "Unexpected phantom gap (\(gap)pt) between queue and composer on iPad")
        }

        // 3. Tap composer and type continuously without losing focus or scrambling order.
        composer.tap()
        Thread.sleep(forTimeInterval: 0.4)
        app.typeText("Hello iPadOS 123456")
        Thread.sleep(forTimeInterval: 0.25)
        XCTAssertEqual(composer.value as? String, "Hello iPadOS 123456")

        app.typeText(" split view")
        Thread.sleep(forTimeInterval: 0.3)
        XCTAssertEqual(composer.value as? String, "Hello iPadOS 123456 split view")
        capture("ipad-04-split-composer-typed")

        // 4. Portrait orientation check too.
        XCUIDevice.shared.orientation = .portrait
        Thread.sleep(forTimeInterval: 0.6)
        capture("ipad-05-portrait-conversation")
    }

    private func capture(_ name: String) {
        let attachment = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
        attachment.name = name
        attachment.lifetime = .keepAlways
        add(attachment)
    }
}
