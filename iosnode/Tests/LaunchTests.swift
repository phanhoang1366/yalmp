import XCTest

final class LaunchTests: XCTestCase {
    func testMonitoringDashboardIsVisibleAtLaunch() {
        let app = XCUIApplication()
        app.launch()

        XCTAssertTrue(app.navigationBars["SlopeWatch"].waitForExistence(timeout: 5))
        XCTAssertEqual(app.buttons["acquisition-control"].label, "Start acquisition")
        XCTAssertTrue(app.tabBars.buttons["Monitor"].exists)
        app.tabBars.buttons["Diagnostics"].tap()
        XCTAssertTrue(app.navigationBars["Diagnostics"].exists)
        app.tabBars.buttons["Settings"].tap()
        XCTAssertTrue(app.navigationBars["Settings"].exists)
    }
}
