import XCTest
import os

struct IOPickerRequest: Codable {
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
@MainActor
struct IOPickerMethodHandler: RPCMethodHandler {
    static let methodName = "device.io.picker"

    private let logger = Logger(
        subsystem: Bundle.main.bundleIdentifier ?? "devicekit-ios",
        category: String(describing: Self.self)
    )

    func execute(params: JSONValue?) async throws -> JSONValue {
        let request = try decodeParams(IOPickerRequest.self, from: params)
        let point = CGPoint(x: CGFloat(request.x), y: CGFloat(request.y))

        guard let app = RunningApp.getForegroundApp() else {
            throw RPCMethodError.internalError("No app is in the foreground")
        }

        let wheels = app.pickerWheels.allElementsBoundByIndex
        guard let wheel = wheels.first(where: { $0.frame.contains(point) }) else {
            throw RPCMethodError.invalidParams(
                // %.0f, not Int(): Int() traps on a coordinate too large for an Int
                "No picker wheel at (\(String(format: "%.0f,%.0f", request.x, request.y))), \(wheels.count) picker wheel(s) on the screen"
            )
        }

        let start = Date()
        if Self.value(of: wheel) != request.value {
            logger.info("Turning the picker wheel at \(point.x), \(point.y) to '\(request.value)'")
            wheel.adjust(toPickerWheelValue: request.value)
        }

        let value = Self.value(of: wheel)
        guard value == request.value else {
            throw RPCMethodError.invalidParams(
                "The picker wheel has no value '\(request.value)', it shows '\(value)'"
            )
        }

        logger.info("Picker wheel set to '\(value)' in \(Date().timeIntervalSince(start))s")
        return .object(["success": .bool(true), "value": .string(value)])
    }

    private static func value(of wheel: XCUIElement) -> String {
        wheel.value as? String ?? ""
    }
}
