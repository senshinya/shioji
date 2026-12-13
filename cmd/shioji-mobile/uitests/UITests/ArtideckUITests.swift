import XCTest

final class ArtideckUITests: XCTestCase {
    func testOpenArtideckCardsInConversation() {
        continueAfterFailure = false
        let app = XCUIApplication(bundleIdentifier: "ai.shioji.mobile")
        app.launchArguments = ["--preview-board-artideck-chat"]
        app.launch()

        for name in ["打开 画板", "打开 文档"] {
            let card = app.buttons[name].firstMatch
            XCTAssertTrue(card.waitForExistence(timeout: 8), app.debugDescription)
            card.tap()
            let page = app.webViews.firstMatch
            XCTAssertTrue(page.waitForExistence(timeout: 8), app.debugDescription)
            XCTAssertTrue(page.staticTexts["方案 B · 极简横条名片"].firstMatch.waitForExistence(timeout: 8), app.debugDescription)
            let capture = XCTAttachment(screenshot: app.screenshot())
            capture.name = name
            capture.lifetime = .keepAlways
            add(capture)
            app.navigationBars.buttons["BackButton"].firstMatch.tap()
            XCTAssertTrue(page.waitForNonExistence(timeout: 5))
        }
    }
}
