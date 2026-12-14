// Portions of this file are derived from Maestro
// (https://github.com/mobile-dev-inc/maestro), licensed under the Apache License 2.0,
// and have been modified by Mobile Next HQ, Inc. See THIRD_PARTY_NOTICES.md.

import Foundation
import XCTest
import os

struct RunningApp {
    static let springboardBundleId = "com.apple.springboard"

    private static let logger = Logger(
        subsystem: Bundle.main.bundleIdentifier!,
        category: String(describing: Self.self)
    )

    private init() {}

    // placeholder XCUIApplication+Helper.m reports when the daemon cannot resolve a pid
    private static let unresolvedBundleId = "unknowBundleId"

    static func getForegroundApp() -> XCUIApplication? {
        let runningAppIds = XCUIApplication.activeAppsInfo()
            .compactMap { $0["bundleId"] as? String }
            .filter { $0 != unresolvedBundleId }

        NSLog("Detected running apps: \(runningAppIds)")

        // the only listed app is not always in front (Safari in the background
        // while an app under Rosetta is in front), so check its state too
        return runningAppIds
            .map { XCUIApplication(bundleIdentifier: $0) }
            .first { $0.state == .runningForeground }
    }

    /// How long a touch waits at most for the animations of the app in front to end.
    static let defaultAnimationTimeout: TimeInterval = 1.0

    /// The app in front, after waiting for its animations to end (`waitForAnimationsToEnd`).
    ///
    /// A touch needs that app twice: to wait on, and for OrientationGeometry to place the touch.
    /// Finding it can take 1 s per active app when the daemon does not answer, so it is found
    /// once and passed on. Only when another app came to the front during the wait, it is
    /// found again.
    ///
    /// - Returns: nil when no app was found, so there was nothing to wait for.
    @MainActor
    static func foregroundAppAfterAnimations(
        timeout: TimeInterval = defaultAnimationTimeout
    ) async -> XCUIApplication? {
        guard let app = getForegroundApp() else {
            return nil
        }

        await waitForAnimationsToEnd(of: app, timeout: timeout)
        return app.state == .runningForeground ? app : getForegroundApp()
    }

    /// Wait until the main run loop of the app in front has been idle and no animations are
    /// running, for at most `timeout` seconds.
    ///
    /// XCTest waits for this before every event, but XCTestPatches turns that wait off:
    /// an app with an endless animation would make every event wait until the idle timeout.
    /// Without any wait, a touch can land on a screen that is about to change. Measured on the
    /// iOS 27.2 simulator with the WebdriverIO demo app:
    /// - a tap on the button of an alert up to 300 ms after the alert was in the UI tree was
    ///   lost: the alert is in the tree with its final frame, but UIKit ignores the touch
    ///   until its animation is done
    /// - after a tap on the sign up form, the form scrolls 45 pt about 0.5 s later, when the
    ///   app handles the keyboard. A tap in between lands where the button was.
    /// On a still screen the wait costs nothing measurable.
    ///
    /// The time limit keeps an app with an endless animation from blocking: then every
    /// touch waits `timeout`, and goes on.
    ///
    /// It runs on the main actor, as the handlers and OrientationGeometry do. Off the main
    /// actor it made a tap on a still screen about 210 ms slower; on it, about 5 ms.
    ///
    /// - Returns: true when the animations ended, false when there was nothing to wait for
    ///   or the time was up.
    @MainActor
    @discardableResult
    static func waitForAnimationsToEnd(of app: XCUIApplication, timeout: TimeInterval) async -> Bool {
        guard timeout > 0 else {
            return false
        }

        let start = Date()
        let ended = await withCheckedContinuation { (continuation: CheckedContinuation<Bool, Never>) in
            let once = ResumeOnce(continuation)
            let started = AXClientProxy.sharedClient().notifyWhenAnimationsAreIdle(in: app) {
                once.resume(returning: true)
            }
            guard started else {
                once.resume(returning: false)
                return
            }
            // not a blocking wait: XCTest may send the reply on the main queue
            DispatchQueue.global().asyncAfter(deadline: .now() + timeout) {
                once.resume(returning: false)
            }
        }

        let waited = Date().timeIntervalSince(start)
        logger.info("Waited \(waited)s for animations to end (ended: \(ended))")
        return ended
    }
}

/// Resumes a continuation once: the reply and the time limit race each other.
private final class ResumeOnce: @unchecked Sendable {
    private let lock = NSLock()
    private var continuation: CheckedContinuation<Bool, Never>?

    init(_ continuation: CheckedContinuation<Bool, Never>) {
        self.continuation = continuation
    }

    func resume(returning value: Bool) {
        lock.lock()
        let pending = continuation
        continuation = nil
        lock.unlock()
        pending?.resume(returning: value)
    }
}
