import Foundation
import os

/// device.settings.get reads settings the host cannot see on its own.
/// Today that is Password AutoFill, the switch under Settings > General >
/// AutoFill & Passwords, so a caller can skip opening Settings when it is off.
@MainActor
struct DeviceSettingsGetMethodHandler: RPCMethodHandler {
    static let methodName = "device.settings.get"

    private let logger = Logger(
        subsystem: Bundle.main.bundleIdentifier ?? "devicekit-ios",
        category: String(describing: Self.self)
    )

    func execute(params: JSONValue?) async throws -> JSONValue {
        let enabled = try PasswordAutoFill.isEnabled()
        logger.info("Password AutoFill enabled: \(enabled)")
        return .object(["passwordAutoFill": .string(enabled ? "on" : "off")])
    }
}

/// Reads Password AutoFill through ManagedConfiguration, the private framework
/// the Settings switch writes to. There is no public API for it. Reading needs
/// no entitlement; writing does, so turning it off is left to the Settings app.
enum PasswordAutoFill {
    private static let frameworkPath =
        "/System/Library/PrivateFrameworks/ManagedConfiguration.framework/ManagedConfiguration"
    private static let setting = "allowPasswordAutoFill"

    // MCRestrictedBool: 0 = not set, 1 = explicit yes, 2 = explicit no.
    // Only an explicit no means off; iOS treats "not set" as on.
    private static let explicitNo: Int32 = 2

    private typealias BoolSettingGetter = @convention(c) (AnyObject, Selector, NSString) -> Int32

    static func isEnabled() throws -> Bool {
        let connection = try profileConnection()
        let selector = NSSelectorFromString("effectiveBoolValueForSetting:")
        guard connection.responds(to: selector) else {
            throw unavailable("MCProfileConnection has no effectiveBoolValueForSetting:")
        }

        let getter = unsafeBitCast(connection.method(for: selector), to: BoolSettingGetter.self)
        return getter(connection, selector, setting as NSString) != explicitNo
    }

    private static func profileConnection() throws -> NSObject {
        guard dlopen(frameworkPath, RTLD_NOW) != nil else {
            throw unavailable("cannot load ManagedConfiguration")
        }

        guard let connectionClass = NSClassFromString("MCProfileConnection") as? NSObject.Type else {
            throw unavailable("MCProfileConnection not found")
        }

        let sharedConnection = NSSelectorFromString("sharedConnection")
        guard connectionClass.responds(to: sharedConnection),
              let connection = connectionClass.perform(sharedConnection)?.takeUnretainedValue() as? NSObject else {
            throw unavailable("MCProfileConnection.sharedConnection not available")
        }

        return connection
    }

    private static func unavailable(_ reason: String) -> RPCMethodError {
        .internalError("Cannot read Password AutoFill on this iOS version: \(reason)")
    }
}
