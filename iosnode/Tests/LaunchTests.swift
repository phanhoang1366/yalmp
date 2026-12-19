import XCTest

final class LaunchTests: XCTestCase {
    func testLaunchScreenIsVisible() {
        let app = XCUIApplication()
        app.launch()

        XCTAssertTrue(app.staticTexts["launch-title"].waitForExistence(timeout: 5))
        XCTAssertEqual(app.staticTexts["launch-status"].label, "App launched")
    }
}
