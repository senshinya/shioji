import XCTest

final class KeyboardResumeUITests: XCTestCase {
    func testReturningToConversationKeepsKeyboardClosedUntilComposerIsTapped() {
        continueAfterFailure = false
        let app = XCUIApplication(bundleIdentifier: "ai.shioji.mobile")
        app.launchArguments = ["--preview-board-motion-send"]
        app.launch()

        let composer = app.textFields["消息"].firstMatch
        XCTAssertTrue(composer.waitForExistence(timeout: 10), app.debugDescription)
        let draft = "发送后的新消息"
        XCTAssertEqual(composer.value as? String, draft)

        let keyboard = app.keyboards.firstMatch
        composer.tap()
        XCTAssertTrue(keyboard.waitForExistence(timeout: 5))
        let editingY = composer.frame.minY
        capture("Before leaving with the keyboard open")

        XCUIDevice.shared.press(.home)
        XCTAssertTrue(app.wait(for: .runningBackground, timeout: 5))
        app.activate()
        assertKeyboardStaysClosed(keyboard)
        capture("After returning with the keyboard closed")
        XCTAssertEqual(composer.value as? String, draft)
        XCTAssertGreaterThan(composer.frame.minY, editingY + 100)

        XCUIDevice.shared.press(.home)
        XCTAssertTrue(app.wait(for: .runningBackground, timeout: 5))
        app.activate()
        assertKeyboardStaysClosed(keyboard)
        XCTAssertEqual(composer.value as? String, draft)

        composer.tap()
        XCTAssertTrue(keyboard.waitForExistence(timeout: 5))
        XCTAssertEqual(composer.value as? String, draft)
        capture("After explicitly reopening the keyboard")
    }

    private func assertKeyboardStaysClosed(_ keyboard: XCUIElement, file: StaticString = #filePath, line: UInt = #line) {
        let appeared = XCTNSPredicateExpectation(predicate: NSPredicate { _, _ in keyboard.exists }, object: nil)
        appeared.isInverted = true
        XCTAssertEqual(XCTWaiter.wait(for: [appeared], timeout: 2), .completed,
                       "Returning to the conversation should leave the keyboard closed", file: file, line: line)
    }

    private func capture(_ name: String) {
        let attachment = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
        attachment.name = name
        attachment.lifetime = .keepAlways
        add(attachment)
    }
}
