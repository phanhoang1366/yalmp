# SlopeWatch iOS

This checkpoint verifies that the SwiftUI shell launches. The project targets iPhone and iOS 15.0 with Swift 5 language mode. XcodeGen generates the project from `project.yml`.

## Build from Windows

Commit and push the iOS source and workflow to GitHub. Changes under `iosnode/` trigger **Build SlopeWatch iOS** on pushes and pull requests. To trigger it manually, use **Actions → Build SlopeWatch iOS → Run workflow** once the workflow is on the default branch.

The workflow selects Xcode 16.4 on `macos-15`, runs the launch test on the iOS 18.5 iPhone SE simulator, and checks the iPhone build for arm64 and a minimum OS of 15.0. Download **SlopeWatch-iOS-unsigned** from the successful run and extract `SlopeWatch.ipa`. Failed jobs upload logs and any available simulator test results.

The bundle ID defaults to `org.slopewatch.iosnode`. Set `SLOPEWATCH_BUNDLE_ID` in `project.yml` or override that build setting in Xcode. On the target phone, the launch check passes if the app opens and displays **SlopeWatch** and **App launched**. Simulator results cover the launch screen. The 6s check establishes physical-device compatibility.
