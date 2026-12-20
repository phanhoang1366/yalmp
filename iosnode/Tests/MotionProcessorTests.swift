import Foundation
import XCTest

final class MotionProcessorTests: XCTestCase {
    private let level = Vector3(x: 0, y: 0, z: -1)

    func testImpactWindowsAndVibrationOnsets() throws {
        var processor = MotionProcessor(requestedHz: 20)
        let windows = (0...80).compactMap { index in
            feed(&processor, at: Double(index) / 20, magnitude: 0.1)
        }
        XCTAssertEqual(windows.map { $0.impactEvents }, [1, 2, 3, 4])
        XCTAssertEqual(windows.map { $0.vibrationEvents }, [0, 0, 1, 1])
        let interrupted = processor.interrupt()
        XCTAssertNil(interrupted.measurements)
        XCTAssertEqual(interrupted.impactEvents, 4)
        XCTAssertEqual(interrupted.vibrationEvents, 1)
        processor = MotionProcessor(requestedHz: 20)
        let first = processor.interrupt()
        XCTAssertEqual(first.impactEvents, 0)
        XCTAssertEqual(first.vibrationEvents, 0)
    }

    func testRawSignalIsComparableAcrossSamplingRates() throws {
        var rms: [Double] = []
        for hz in [50, 100, 200] {
            var processor = MotionProcessor(requestedHz: hz)
            let windows = (0...(4 * hz)).compactMap { index -> MotionWindow? in
                let time = Double(index) / Double(hz)
                let sample = Vector3(x: 0.060 * sin(2 * .pi * 5 * time), y: 0, z: -1)
                return processor.ingest(timestamp: time, acceleration: sample)
            }
            XCTAssertEqual(windows.count, 4)
            let last = try XCTUnwrap(windows.last)
            let metrics = try XCTUnwrap(last.measurements)
            XCTAssertEqual(try XCTUnwrap(last.endTimestamp), 4, accuracy: 1e-9)
            XCTAssertEqual(metrics.rms, 0.041, accuracy: 0.003)
            XCTAssertEqual(metrics.crest, sqrt(2), accuracy: 0.08)
            XCTAssertEqual(last.vibrating, true)
            rms.append(metrics.rms)
        }
        XCTAssertLessThan(try XCTUnwrap(rms.max()) - (try XCTUnwrap(rms.min())), 0.002)
    }

    func testIrregularSamplesAreWeightedByElapsedTime() throws {
        var processor = MotionProcessor(requestedHz: 20)
        for index in 0..<20 {
            let time = Double(index / 2) / 10 + (index.isMultiple(of: 2) ? 0 : 0.04)
            let acceleration = index.isMultiple(of: 2) ? 0.05 : 0.11
            XCTAssertNil(feed(&processor, at: time, magnitude: acceleration))
        }
        let window = try XCTUnwrap(feed(&processor, at: 1, magnitude: 0.50))
        let values = try XCTUnwrap(window.measurements)
        let rms = sqrt(0.4 * pow(0.05, 2) + 0.6 * pow(0.11, 2))
        XCTAssertEqual(values.rms, rms, accuracy: 1e-9)
        XCTAssertEqual(values.peak, 0.11, accuracy: 1e-9)
        XCTAssertEqual(values.crest, 0.11 / rms, accuracy: 1e-9)
        XCTAssertTrue(values.impact)
    }

    func testGapAndInvalidCoveragePreserveActiveVibration() throws {
        var processor = MotionProcessor(requestedHz: 100)
        for index in 0...300 {
            if let result = feed(&processor, at: Double(index) / 100, magnitude: 0.04) {
                XCTAssertEqual(result.vibrating, index == 300)
            }
        }

        let gap = try XCTUnwrap(feed(&processor, at: 4, magnitude: 0))
        XCTAssertEqual(gap.issue, .timing)
        XCTAssertNil(gap.measurements)
        XCTAssertEqual(gap.vibrating, true)
        XCTAssertEqual(gap.vibrationEvents, 1)

        for index in 1...500 {
            if let window = feed(&processor, at: 4 + Double(index) / 100, magnitude: 0) {
                XCTAssertEqual(try XCTUnwrap(window.measurements).rms, 0, accuracy: 1e-9)
                XCTAssertEqual(window.vibrating, index < 500)
            }
        }

        for index in 1...500 {
            if let window = feed(&processor, at: 9 + Double(index) / 100, magnitude: 0.04),
               index >= 400 {
                XCTAssertEqual(window.vibrating, true)
            }
        }
        var degraded = processor.interrupt()
        for index in 0...79 {
            if let result = feed(&processor, at: 15 + Double(index) / 79, magnitude: 0) {
                degraded = result
            }
        }
        XCTAssertEqual(degraded.issue, .coverage)
        XCTAssertNil(degraded.measurements)
        XCTAssertEqual(degraded.vibrating, true)
        XCTAssertEqual(degraded.vibrationEvents, 2)
    }

    func testEightyPercentCoverageAndTilt() throws {
        var processor = MotionProcessor(requestedHz: 100)
        let tilted = Vector3(x: -0.5, y: 0, z: -sqrt(0.75))
        var last: MotionWindow?
        for index in 0...80 {
            last = processor.ingest(timestamp: Double(index) / 80, acceleration: tilted)
        }
        let values = try XCTUnwrap(last?.measurements)
        XCTAssertEqual(values.rms, 0, accuracy: 1e-9)
        XCTAssertEqual(try XCTUnwrap(values.roll), 0, accuracy: 1e-9)
        XCTAssertEqual(try XCTUnwrap(values.pitch), -30, accuracy: 1e-9)
    }

    func testTimestampReversalResetsRawGravityEstimate() throws {
        var processor = MotionProcessor(requestedHz: 50)
        XCTAssertNil(processor.ingest(timestamp: 1, acceleration: level))
        let issue = processor.ingest(timestamp: 1, acceleration: level)
        XCTAssertEqual(issue?.issue, .timing)
        XCTAssertNil(issue?.measurements)
        let tilted = Vector3(x: 0, y: -1, z: 0)
        var last: MotionWindow?
        for index in 0...50 {
            last = processor.ingest(timestamp: 2 + Double(index) / 50, acceleration: tilted)
        }
        let values = try XCTUnwrap(last?.measurements)
        XCTAssertEqual(values.rms, 0, accuracy: 1e-9)
        XCTAssertEqual(try XCTUnwrap(values.roll), 90, accuracy: 1e-9)
    }

    private func feed(_ processor: inout MotionProcessor, at timestamp: Double, magnitude: Double) -> MotionWindow? {
        processor.ingest(timestamp: timestamp, gravity: level, userAcceleration: Vector3(x: magnitude, y: 0, z: 0))
    }
}
