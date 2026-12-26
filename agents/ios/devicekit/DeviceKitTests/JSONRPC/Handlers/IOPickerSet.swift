import XCTest
import os

private enum Constants {
    /// how long to wait at most for a picker that is still sliding in to stop
    static let settleTimeout: TimeInterval = 2
    static let settleInterval: UInt64 = 50_000_000
    /// how long to wait at most for the app to be idle before the turn, part of
    /// `settleTimeout`. A picker slid in within about 0.35 s on a simulator. The rest of
    /// `settleTimeout` is left for the frame check, for an app whose animations never end
    static let idleTimeout: TimeInterval = 0.5
    /// how long to wait at most for a turned wheel to stop on a row
    static let stopTimeout: TimeInterval = 3
    /// how long the value must stay the same before the wheel counts as stopped
    static let stopTime: TimeInterval = 0.2
    static let stopInterval: UInt64 = 50_000_000
    /// how often the wheel is turned at most, the first turn included
    static let maxTurns = 3
}

struct IOPickerSetRequest: Codable {
    let x: Float
    let y: Float
    let value: String
}

/// Turns the picker wheel at a point to a value.
///
/// Typing does not move a wheel and a swipe cannot aim at one row, so this goes through
/// XCTest's `adjust(toPickerWheelValue:)`, which steps the wheel until it shows the value.
/// That call reports a value the wheel does not have as an XCTest issue, which the runner
/// swallows, so the value is read back afterwards and a mismatch is returned as an error.
///
/// The runner does not wait for the app to be idle, so this handler does the waiting:
/// - before the turn, for the app to be idle, so a picker that is still sliding in has
///   stopped, see `settledWheel`;
/// - after the turn, for the wheel to stop on a row, see `stoppedValue`. Read right away,
///   the value was sometimes a row the wheel was still passing.
/// A wheel that stops on another row is turned again, at most `Constants.maxTurns` times.
@MainActor
struct IOPickerSetMethodHandler: RPCMethodHandler {
    static let methodName = "device.io.picker.set"

    private let logger = Logger(
        subsystem: Bundle.main.bundleIdentifier ?? "devicekit-ios",
        category: String(describing: Self.self)
    )

    func execute(params: JSONValue?) async throws -> JSONValue {
        let request = try decodeParams(IOPickerSetRequest.self, from: params)
        let point = CGPoint(x: CGFloat(request.x), y: CGFloat(request.y))

        guard let app = RunningApp.getForegroundApp() else {
            throw RPCMethodError.internalError("No app is in the foreground")
        }

        let (found, wheelCount) = await Self.settledWheel(at: point, in: app)
        guard let wheel = found else {
            throw RPCMethodError.invalidParams(
                // %.0f, not Int(): Int() traps on a coordinate too large for an Int
                "No picker wheel at (\(String(format: "%.0f,%.0f", request.x, request.y))), \(wheelCount) picker wheel(s) on the screen"
            )
        }

        let start = Date()
        var value = Self.value(of: wheel)
        var turns = 0
        while true {
            if value != request.value {
                guard turns < Constants.maxTurns else { break }
                turns += 1
                logger.info("Turning the picker wheel at \(point.x), \(point.y) to '\(request.value)', turn \(turns)")
                wheel.adjust(toPickerWheelValue: request.value)
            }
            let (stopped, isStill) = await Self.stoppedValue(of: wheel)
            value = stopped
            guard isStill else {
                throw RPCMethodError.internalError(
                    "The picker wheel did not stop on a row within \(Int(Constants.stopTimeout))s, it last showed '\(value)'"
                )
            }
            if value == request.value {
                logger.info("Picker wheel set to '\(value)' in \(Date().timeIntervalSince(start))s, \(turns) turn(s)")
                return .object(["success": .bool(true), "value": .string(value)])
            }
        }

        throw RPCMethodError.invalidParams(
            "The picker wheel has no value '\(request.value)', it shows '\(value)' after \(turns) turn(s)"
        )
    }

    /// Finds the picker wheel at `point` once it stands still.
    ///
    /// A picker slides in when it opens. Until it stops, XCUITest may not list the wheel
    /// yet, and a wheel that is still moving gets the row it should tap in the wrong place.
    /// So this first waits until the app's animations have ended
    /// (`RunningApp.waitForAnimationsToEnd`) and looks the wheel up once. After that wait the
    /// wheel was at the same place in the next look in 60 of 60 turns, and the wait costs
    /// nothing when the picker is open already, as after a `device.dump.ui`, which waits too.
    ///
    /// The wait takes at most `Constants.idleTimeout`. When it cannot tell, the time is up
    /// (an app with an animation that never ends) or no wheel contains the point, the wheel
    /// is looked up again until one contains the point and its frame is the same twice in a
    /// row, within what is left of `Constants.settleTimeout`. A wheel that is still moving
    /// then is used as it is.
    private static func settledWheel(
        at point: CGPoint,
        in app: XCUIApplication
    ) async -> (wheel: XCUIElement?, count: Int) {
        let deadline = Date().addingTimeInterval(Constants.settleTimeout)
        if await RunningApp.waitForAnimationsToEnd(of: app, timeout: Constants.idleTimeout) {
            let wheels = app.pickerWheels.allElementsBoundByIndex
            if let wheel = wheels.first(where: { $0.frame.contains(point) }) {
                return (wheel, wheels.count)
            }
        }
        var lastFrame: CGRect?
        while true {
            let wheels = app.pickerWheels.allElementsBoundByIndex
            let wheel = wheels.first(where: { $0.frame.contains(point) })
            let frame = wheel?.frame
            if wheel != nil && frame == lastFrame || Date() >= deadline {
                return (wheel, wheels.count)
            }
            lastFrame = frame
            try? await Task.sleep(nanoseconds: Constants.settleInterval)
        }
    }

    /// Reads the value of the wheel once it has stopped on a row.
    ///
    /// The value counts as stopped when it stayed the same for `Constants.stopTime`.
    /// A wheel that still changes after `Constants.stopTimeout` returns its last value
    /// with `stopped` false, so that a value it only passed is never taken as the answer.
    private static func stoppedValue(of wheel: XCUIElement) async -> (value: String, stopped: Bool) {
        let deadline = Date().addingTimeInterval(Constants.stopTimeout)
        var value = Self.value(of: wheel)
        var since = Date()
        while true {
            try? await Task.sleep(nanoseconds: Constants.stopInterval)
            let next = Self.value(of: wheel)
            if next != value {
                value = next
                since = Date()
            } else if Date().timeIntervalSince(since) >= Constants.stopTime {
                return (value, true)
            }
            if Date() >= deadline {
                return (value, false)
            }
        }
    }

    private static func value(of wheel: XCUIElement) -> String {
        wheel.value as? String ?? ""
    }
}
