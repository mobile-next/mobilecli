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

    /// How long `device.dump.ui` waits at most for the animations of the app in front to end,
    /// when the client does not say. The same as the Android agent's wait for an idle UI.
    static let defaultAnimationTimeout: TimeInterval = 2.0

    /// The longest wait a client can ask for. The wait cannot be cancelled, and a WebSocket
    /// client's next request waits behind it, so a larger value is cut to this one.
    static let maxAnimationTimeout: TimeInterval = 10.0

    /// The app in front, after waiting for its animations to end (`waitForAnimationsToEnd`).
    ///
    /// Finding the app can take 1 s per active app when the daemon does not answer, so it is
    /// found once, and only found again when another app came to the front during the wait.
    ///
    /// - Returns: nil when no app was found, so there was nothing to wait for.
    @MainActor
    static func foregroundAppAfterAnimations(
        timeout: TimeInterval = defaultAnimationTimeout
    ) async -> XCUIApplication? {
        guard var app = getForegroundApp() else {
            return nil
        }

        // the app that came to the front during a wait is the one the caller reads, so it
        // is waited for too, within what is left of the same time limit
        let deadline = Date().addingTimeInterval(min(timeout, maxAnimationTimeout))
        while true {
            await waitForAnimationsToEnd(of: app, timeout: deadline.timeIntervalSinceNow)
            if app.state == .runningForeground {
                return app
            }
            guard let replacement = getForegroundApp() else {
                return nil
            }
            app = replacement
            if deadline.timeIntervalSinceNow <= 0 {
                return app
            }
        }
    }

    /// Wait until the main run loop of the app in front has been idle and no animations are
    /// running, for at most `timeout` seconds.
    ///
    /// XCTest waits for this before every event, but XCTestPatches turns that wait off:
    /// an app with an endless animation would make every event wait until the idle timeout.
    /// A sheet, an alert or a pushed screen is in the UI tree with its final frame from the
    /// start of its animation, so two dumps taken during it agree, and a client that waits for
    /// a stable tree taps at once. UIKit ignores that touch until the animation is done.
    /// Measured on the iOS 18.3 simulator with Milliways: a tap on a sheet's button up to
    /// 300 ms after the sheet was opened was lost, a tap after 1 s was not.
    /// Waiting here, before the snapshot, is what the Android agent does before its dump.
    /// On a still screen the wait costs nothing measurable.
    ///
    /// The time limit keeps an app with an endless animation from blocking: then every
    /// dump waits `timeout`, and goes on.
    ///
    /// It runs on the main actor, as the handlers do. Off the main actor a wait on a still
    /// screen took about 210 ms; on it, about 5 ms.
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
            guard AnimationIdleObservations.shared.wait(for: app, waiter: once) else {
                once.resume(returning: false)
                return
            }
            // not a blocking wait: XCTest may send the reply on the main queue
            DispatchQueue.global().asyncAfter(deadline: .now() + timeout) {
                once.resume(returning: false)
                AnimationIdleObservations.shared.forget(once)
            }
        }

        let waited = Date().timeIntervalSince(start)
        logger.info("Waited \(waited)s for animations to end (ended: \(ended))")
        return ended
    }
}

/// One XCTest animation-idle observation per app process, shared by every wait on it.
///
/// XCTest keeps an observation until the app reports idle, and offers no way to cancel it.
/// A wait that times out therefore leaves its observation behind. On a screen that never
/// stops animating, one observation per dump would pile up for the life of the runner; here a
/// timed-out wait leaves the observation for the next wait on the same process to join.
private final class AnimationIdleObservations: @unchecked Sendable {
    static let shared = AnimationIdleObservations()

    private let lock = NSLock()
    // waiters per process, for each observation XCTest still holds
    private var waiters: [String: [ResumeOnce]] = [:]

    /// Adds `waiter` to the observation of `app`'s process, starting one if there is none.
    /// - Returns: false when no observation could be started, so there is nothing to wait for.
    func wait(for app: XCUIApplication, waiter: ResumeOnce) -> Bool {
        let key = "\(app.bundleID):\(app.processID)"
        lock.lock()
        if waiters[key] != nil {
            waiters[key]?.append(waiter)
            lock.unlock()
            return true
        }
        waiters[key] = [waiter]
        lock.unlock()

        let started = AXClientProxy.sharedClient().notifyWhenAnimationsAreIdle(in: app) { [weak self] in
            self?.idle(key)
        }
        if !started {
            lock.lock()
            waiters[key] = nil
            lock.unlock()
        }
        return started
    }

    /// Drops a waiter whose time ran out; its process's observation stays for the next wait.
    func forget(_ waiter: ResumeOnce) {
        lock.lock()
        defer { lock.unlock() }
        for (key, list) in waiters {
            waiters[key] = list.filter { $0 !== waiter }
        }
    }

    private func idle(_ key: String) {
        lock.lock()
        let done = waiters.removeValue(forKey: key) ?? []
        lock.unlock()
        done.forEach { $0.resume(returning: true) }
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
