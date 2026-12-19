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

    func testContinuousLocationShowsBackgroundMonitoringAcrossRelaunch() {
        let app = XCUIApplication()
        app.launch()
        app.tabBars.buttons["Settings"].tap()

        let picker = app.buttons["location-acquisition"]
        let toggle = app.switches["background-monitoring"]
        reveal(picker, in: app)
        picker.tap()
        app.buttons["Balanced · 5 min"].tap()
        XCTAssertFalse(toggle.exists)

        picker.tap()
        app.buttons["Continuous"].tap()
        reveal(toggle, in: app)

        app.terminate()
        app.launch()
        app.tabBars.buttons["Settings"].tap()
        reveal(toggle, in: app)

        if !picker.isHittable { app.swipeDown() }
        picker.tap()
        app.buttons["Balanced · 5 min"].tap()
        XCTAssertFalse(toggle.exists)
    }

    private func reveal(_ element: XCUIElement, in app: XCUIApplication) {
        for _ in 0..<6 where !element.isHittable {
            app.swipeUp()
        }
        XCTAssertTrue(element.isHittable)
    }
}
