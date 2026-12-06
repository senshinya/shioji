import XCTest
import UIKit

final class SubmissionStatusUITests: XCTestCase {
    private func launch(_ board: String) -> XCUIApplication {
        continueAfterFailure = false
        let app = XCUIApplication(bundleIdentifier: "ai.shioji.mobile")
        app.launchArguments = ["--preview-board-" + board]
        app.launch()
        return app
    }

    private func captureSubmissionState(_ name: String) {
        let attachment = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
        attachment.name = name
        attachment.lifetime = .keepAlways
        add(attachment)
    }

    func testSteerUpdatesTheExistingProgressLine() {
        let app = launch("motion-steer-delayed")
        let running = app.staticTexts["进行中"]
        XCTAssertTrue(running.waitForExistence(timeout: 12))
        let progress = running.frame
        app.buttons["发送选项"].firstMatch.tap()
        app.descendants(matching: .any).matching(identifier: "立即介入").firstMatch.tap()

        let sending = app.staticTexts["正在发送"]
        XCTAssertTrue(sending.waitForExistence(timeout: 3))
        XCTAssertFalse(running.exists, "The existing progress line should display the sending caption")
        XCTAssertEqual(sending.frame.minX, progress.minX, accuracy: 1)
        let input = app.staticTexts["插入当前执行轮的消息"]
        XCTAssertTrue(input.exists)
        XCTAssertLessThan(input.frame.maxY, sending.frame.minY)
        let sendingPosition = sending.frame

        XCTAssertTrue(running.waitForExistence(timeout: 10))
        XCTAssertFalse(sending.exists)
        XCTAssertLessThan(running.frame.maxY, app.textFields["消息"].firstMatch.frame.minY)
        XCTAssertEqual(running.frame.minX, progress.minX, accuracy: 1)
        XCTAssertEqual(running.frame.midY, sendingPosition.midY, accuracy: 2)
    }

    func testFirstSubmissionKeepsOneLineThroughPreparationAndRunning() {
        let tablet = UIDevice.current.userInterfaceIdiom == .pad
        if tablet {
            XCUIDevice.shared.orientation = .landscapeLeft
        }
        let app = launch("motion-home-handoff")
        let send = app.buttons["发送"].firstMatch
        XCTAssertTrue(send.waitForExistence(timeout: 12))
        send.tap()

        let sending = app.staticTexts["正在发送"]
        let preparing = app.staticTexts["正在准备会话"]
        let running = app.staticTexts["进行中"]
        let message = app.staticTexts["核对新会话的准备状态"].firstMatch
        XCTAssertTrue(sending.waitForExistence(timeout: 3))
        XCTAssertTrue(message.exists)
        XCTAssertLessThan(message.frame.maxY, sending.frame.minY)
        captureSubmissionState("Submitting first message")
        let readingColumn = sending.frame.minX - message.frame.minX
        let readingGap = sending.frame.minY - message.frame.maxY
        XCTAssertTrue(preparing.waitForExistence(timeout: 9))
        XCTAssertFalse(sending.exists)
        XCTAssertEqual(app.staticTexts.matching(identifier: "正在准备会话").count, 1)
        XCTAssertLessThan(message.frame.maxY, preparing.frame.minY)
        let composer = app.textFields["消息"].firstMatch
        XCTAssertTrue(composer.exists, "Worker acceptance opens the conversation before the harness confirms delivery")
        if tablet {
            // The draft sheet and split pane use different reading columns.
            XCTAssertLessThan(abs(preparing.frame.minX - composer.frame.minX), 48)
        } else {
            XCTAssertEqual(preparing.frame.minX - message.frame.minX, readingColumn, accuracy: 2)
            XCTAssertEqual(preparing.frame.minY - message.frame.maxY, readingGap, accuracy: 8)
        }
        captureSubmissionState("Preparing accepted session")
        XCTAssertTrue(running.waitForExistence(timeout: 10))
        XCTAssertFalse(preparing.exists)
        captureSubmissionState("First turn running")
        XCTAssertEqual(app.staticTexts.matching(identifier: "进行中").count, 1)
        if !tablet {
            XCTAssertEqual(running.frame.minX - message.frame.minX, readingColumn, accuracy: 2)
            XCTAssertEqual(running.frame.minY - message.frame.maxY, readingGap, accuracy: 8)
        } else {
            XCTAssertLessThan(abs(running.frame.minX - composer.frame.minX), 48)
        }
        XCTAssertLessThan(message.frame.maxY, running.frame.minY)
    }

    func testSteeringWithKeyboardShowsMessageBeforeTheReceipt() {
        let app = launch("motion-steer-held")
        let composer = app.textFields["消息"].firstMatch
        XCTAssertTrue(composer.waitForExistence(timeout: 8))
        composer.tap()
        XCTAssertTrue(app.keyboards.firstMatch.waitForExistence(timeout: 5))
        app.buttons["发送选项"].firstMatch.tap()
        app.descendants(matching: .any)["立即介入"].firstMatch.tap()

        let input = app.staticTexts.matching(identifier: "插入当前执行轮的消息")
        XCTAssertTrue(app.staticTexts["正在发送"].firstMatch.waitForExistence(timeout: 2))
        XCTAssertTrue(input.firstMatch.waitForExistence(timeout: 5), "The bubble should take over as the composer clears, before the worker receipt")
        XCTAssertNotEqual(composer.value as? String, "插入当前执行轮的消息")
        XCTAssertEqual(input.count, 1)
        XCTAssertTrue(app.staticTexts["正在发送"].firstMatch.exists)
        let release = app.buttons["确认测试回执"].firstMatch
        XCTAssertTrue(release.exists)
        release.tap()
        XCTAssertTrue(app.staticTexts["进行中"].firstMatch.waitForExistence(timeout: 8))
        XCTAssertEqual(input.count, 1, "The journal item should take over the local bubble")
    }

    func testSteeringWithKeyboardKeepsRunningToolDetailsOpen() {
        let app = launch("motion-steer-tool")
        let composer = app.textFields["消息"].firstMatch
        let heading = app.buttons["核对介入前的命令"].firstMatch
        XCTAssertTrue(composer.waitForExistence(timeout: 8))
        XCTAssertTrue(heading.waitForExistence(timeout: 5))
        heading.tap()
        let output = app.otherElements["命令输出：核对介入前的命令"].firstMatch
        XCTAssertTrue(output.waitForExistence(timeout: 5))
        composer.tap()
        XCTAssertTrue(app.keyboards.firstMatch.waitForExistence(timeout: 5))
        app.buttons["发送选项"].firstMatch.tap()
        app.descendants(matching: .any)["立即介入"].firstMatch.tap()

        let input = app.staticTexts["插入当前执行轮的消息"].firstMatch
        XCTAssertTrue(input.waitForExistence(timeout: 8))
        XCTAssertTrue(heading.exists, "Inserting input must preserve the outgoing tool disclosure")
        XCTAssertTrue((heading.value as? String ?? "").contains("已展开"))
        let copyOutput = app.buttons["复制工具输出"].firstMatch
        XCTAssertTrue(copyOutput.waitForExistence(timeout: 5), "The preceding tool-only reply should have its own footer")
        XCTAssertTrue(copyOutput.isEnabled)
        XCTAssertTrue(app.staticTexts["已介入"].firstMatch.exists)
        XCTAssertLessThan(heading.frame.midY, copyOutput.frame.midY)
        XCTAssertLessThan(copyOutput.frame.midY, input.frame.minY)
        XCTAssertLessThan(input.frame.maxY, composer.frame.minY)
    }

}
