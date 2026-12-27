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

        NSLog("%@", "Detected running apps: \(runningAppIds)")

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
        // system uptime, not the wall clock: a clock change cannot stretch the limit
        let deadline = ProcessInfo.processInfo.systemUptime + min(timeout, maxAnimationTimeout)
        func remaining() -> TimeInterval { deadline - ProcessInfo.processInfo.systemUptime }
        while true {
            await waitForAnimationsToEnd(of: app, timeout: remaining())
            if app.state == .runningForeground {
                return app
            }
            guard let replacement = getForegroundApp() else {
                return nil
            }
            app = replacement
            if remaining() <= 0 {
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

        // system uptime, not the wall clock: a clock change cannot stretch the limit
        let start = ProcessInfo.processInfo.systemUptime
        let deadline = start + timeout
        var ended = false
        waiting: while true {
            let left = deadline - ProcessInfo.processInfo.systemUptime
            guard left > 0 else {
                break
            }
            switch await AnimationIdleObservations.shared.wait(for: app, since: start, timeout: left) {
            case .idle(let processID) where processID == app.processID:
                ended = true
                break waiting
            case .idle, .stale, .relaunched:
                // the idle moment was from before this wait began, or from a process of the app
                // that is gone: wait again if the app is still in front, or let the caller spend
                // what is left on the app that replaced it
                guard app.state == .runningForeground else {
                    break waiting
                }
            case .timedOut, .unavailable:
                break waiting
            }
        }

        let waited = ProcessInfo.processInfo.systemUptime - start
        logger.info("Waited \(waited)s for animations to end (ended: \(ended))")
        return ended
    }
}

/// XCTest's animation-idle observations of each app, one at a time.
///
/// XCTest keeps an observation until the app reports idle, and offers no way to cancel it.
/// Starting one per dump would pile them up on a screen that never stops animating, so an app
/// has at most one, and every wait on the app is attached to it:
/// - when the app reports idle, the waits that began before the observation started are done.
///   The others may have begun after that idle moment, so they are told it is stale, and they
///   start the next observation together
/// - a wait that times out leaves the observation for the next wait to join
/// - when the app is relaunched, its old observation can no longer answer: its waits are told,
///   and a reply to it is ignored
private final class AnimationIdleObservations: @unchecked Sendable {
    enum Outcome: Sendable {
        /// the process of the app reported idle after the wait began
        case idle(processID: pid_t)
        /// the app reported idle, but maybe before the wait began
        case stale
        /// the app was relaunched while the wait was on its previous process
        case relaunched
        case timedOut
        /// no observation could be started, or XCTest could not tell, so there is nothing to wait for
        case unavailable
    }

    private struct Waiter {
        let reply: ResumeOnce
        let since: TimeInterval
    }

    private struct Observation {
        let processID: pid_t
        let token: UUID
        let startedAt: TimeInterval
        var waiters: [Waiter]
    }

    static let shared = AnimationIdleObservations()

    private let lock = NSLock()
    private var observations: [String: Observation] = [:]

    /// Waits for `app` to report idle, for at most `timeout` seconds.
    /// - Parameter since: when the caller's wait began, in system uptime.
    @MainActor
    func wait(for app: XCUIApplication, since: TimeInterval, timeout: TimeInterval) async -> Outcome {
        await withCheckedContinuation { (continuation: CheckedContinuation<Outcome, Never>) in
            let reply = ResumeOnce(continuation)
            let bundleID = app.bundleID ?? ""
            // in this order: the waiter is attached, so the timer always finds it to detach;
            // the timer is armed, so a slow registration with XCTest counts against the limit;
            // then XCTest is asked. Not a blocking wait: XCTest may reply on the main queue
            let startObservation = attach(Waiter(reply: reply, since: since), to: app, bundleID: bundleID)
            DispatchQueue.global().asyncAfter(deadline: .now() + timeout) { [weak self] in
                reply.resume(returning: .timedOut)
                self?.detach(reply, from: bundleID)
            }
            startObservation?()
        }
    }

    /// Attaches `waiter` to the app's observation.
    /// - Returns: what starts the observation with XCTest when there was none to join, for the
    ///   caller to run once its time limit is armed.
    private func attach(_ waiter: Waiter, to app: XCUIApplication, bundleID: String) -> (() -> Void)? {
        let processID = app.processID
        lock.lock()
        if var observation = observations[bundleID], observation.processID == processID {
            observation.waiters.append(waiter)
            observations[bundleID] = observation
            lock.unlock()
            return nil
        }
        let relaunched = observations.removeValue(forKey: bundleID)?.waiters ?? []
        let token = UUID()
        observations[bundleID] = Observation(
            processID: processID,
            token: token,
            startedAt: ProcessInfo.processInfo.systemUptime,
            waiters: [waiter]
        )
        lock.unlock()
        relaunched.forEach { $0.reply.resume(returning: .relaunched) }

        return { [weak self] in
            let started = AXClientProxy.sharedClient().notifyWhenAnimationsAreIdle(in: app) { idle in
                self?.finish(bundleID, token: token) { observation, waiter in
                    guard idle else {
                        return .unavailable
                    }
                    return waiter.since <= observation.startedAt ? .idle(processID: observation.processID) : .stale
                }
            }
            if !started {
                self?.finish(bundleID, token: token) { _, _ in .unavailable }
            }
        }
    }

    private func detach(_ reply: ResumeOnce, from bundleID: String) {
        lock.lock()
        defer { lock.unlock() }
        observations[bundleID]?.waiters.removeAll { $0.reply === reply }
    }

    /// Ends the observation `token` of `bundleID`, if it is still the app's, and answers its waits.
    private func finish(_ bundleID: String, token: UUID, outcome: (Observation, Waiter) -> Outcome) {
        lock.lock()
        guard let observation = observations[bundleID], observation.token == token else {
            lock.unlock()
            return
        }
        observations[bundleID] = nil
        lock.unlock()
        observation.waiters.forEach { $0.reply.resume(returning: outcome(observation, $0)) }
    }
}

/// Resumes a continuation once: the reply and the time limit race each other.
private final class ResumeOnce: @unchecked Sendable {
    private let lock = NSLock()
    private var continuation: CheckedContinuation<AnimationIdleObservations.Outcome, Never>?

    init(_ continuation: CheckedContinuation<AnimationIdleObservations.Outcome, Never>) {
        self.continuation = continuation
    }

    func resume(returning value: AnimationIdleObservations.Outcome) {
        lock.lock()
        let pending = continuation
        continuation = nil
        lock.unlock()
        pending?.resume(returning: value)
    }
}
