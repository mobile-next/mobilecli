// Portions of this file are derived from Maestro
// (https://github.com/mobile-dev-inc/maestro), licensed under the Apache License 2.0,
// and have been modified by Mobile Next HQ, Inc. See THIRD_PARTY_NOTICES.md.

import XCTest
import os

private enum Constants {
    static let typingFrequency = 30
    static let slowInputCharactersCount = 1
    // characters per second when the keyboard is up before typing starts,
    // the default maxTypingFrequency of WebDriverAgent. Faster can lose
    // characters, depending on the app, see typeFirstCharacterAlone
    static let readyTypingFrequency = 60
}

struct IOTextRequest: Codable {
    let text: String
    // characters per second; without it 60 when the keyboard is up, and 30
    // after the slow first character when it is not
    let typingFrequency: Int?
}

@MainActor
struct IOTextMethodHandler: RPCMethodHandler {
    static let methodName = "device.io.text"

    private let logger = Logger(
        subsystem: Bundle.main.bundleIdentifier!,
        category: String(describing: Self.self)
    )

    func execute(params: JSONValue?) async throws -> JSONValue {
        let request = try decodeParams(IOTextRequest.self, from: params)
        if let typingFrequency = request.typingFrequency, typingFrequency < 1 {
            throw RPCMethodError.invalidParams("typingFrequency must be at least 1 character per second")
        }

        do {
            let start = Date()

            if keyboardIsPresented() {
                // the field has the focus and the keyboard is up, as after a
                // tap on the field: no waiting for the keyboard
                try await typeFirstCharacterAlone(
                    request.text,
                    typingSpeed: request.typingFrequency ?? Constants.readyTypingFrequency
                )
            } else {
                await waitUntilKeyboardIsPresented()
                try await inputText(request.text, typingFrequency: request.typingFrequency ?? Constants.typingFrequency)
            }

            let duration = Date().timeIntervalSince(start)
            logger.info("Text input duration took \(duration)")
            return .object(["success": .bool(true)])
        } catch {
            logger.error("Error inputting text: \(error)")
            throw RPCMethodError.internalError("Error inputting text: \(error.localizedDescription)")
        }
    }

    private func keyboardIsPresented() -> Bool {
        let app = RunningApp.getForegroundApp() ?? XCUIApplication(bundleIdentifier: RunningApp.springboardBundleId)

        return app.keyboards.firstMatch.exists
    }

    // The keyboard is up, so the field has the focus, but some apps lose
    // the keys that come right after the first one. A React Native field
    // whose value is set from JavaScript does, right after the app started:
    // with the whole text in one event at 240 characters a second, "Hello"
    // became "Hlo" in 5 of 30 fills on the iOS 27.2 simulator; the search
    // field of Settings lost none. XCTest sees such an app as idle, the
    // JavaScript is not on its main run loop, so a wait for the app to be
    // idle does not help. Typing the first character in an event of its
    // own does: XCTest takes about 220 ms per event, so the rest comes that
    // much later, and by then the app has handled the first character.
    // One event with a pause in it does not work: XCTest types only one
    // text per event.
    private func typeFirstCharacterAlone(_ text: String, typingSpeed: Int) async throws {
        let firstCharacter = String(text.prefix(Constants.slowInputCharactersCount))
        try await typeText(firstCharacter, typingSpeed: typingSpeed)

        guard text.count > Constants.slowInputCharactersCount else {
            return
        }

        let remainingText = String(text.dropFirst(Constants.slowInputCharactersCount))
        try await typeText(remainingText, typingSpeed: typingSpeed)
    }

    private func waitUntilKeyboardIsPresented() async {
        try? await repeatUntil(timeout: 1, delta: 0.2) {
            keyboardIsPresented()
        }
    }

    // The keyboard was not up when typing was asked for, so the field may
    // still be getting the focus: type the first character slowly and give
    // the field time before the rest, so that no character is lost.
    private func inputText(_ text: String, typingFrequency: Int) async throws {
        let firstCharacter = String(text.prefix(Constants.slowInputCharactersCount))
        logger.info("first character: \(firstCharacter)")
        try await typeText(firstCharacter, typingSpeed: 1)

        try await Task.sleep(nanoseconds: UInt64(1_000_000_000 * 0.5))

        if text.count > Constants.slowInputCharactersCount {
            let remainingText = String(text.suffix(text.count - Constants.slowInputCharactersCount))
            logger.info("remaining text: \(remainingText)")
            try await typeText(remainingText, typingSpeed: typingFrequency)
        }
    }

    private func typeText(_ text: String, typingSpeed: Int) async throws {
        var eventPath = PointerEventPath.pathForTextInput()
        eventPath.type(text: text, typingSpeed: typingSpeed)
        let eventRecord = EventRecord(orientation: .portrait)
        _ = eventRecord.add(eventPath)
        try await RunnerDaemonProxy().synthesize(eventRecord: eventRecord)
    }

    private func repeatUntil(timeout: TimeInterval, delta: TimeInterval, block: () -> Bool) async throws {
        guard delta >= 0 else {
            throw NSError(domain: "Invalid value", code: 1, userInfo: [NSLocalizedDescriptionKey: "Delta cannot be negative"])
        }

        let deadline = Date().addingTimeInterval(timeout)

        while Date() < deadline {
            do {
                try await Task.sleep(nanoseconds: UInt64(1_000_000_000 * delta))
            } catch {
                throw NSError(domain: "Failed to sleep task", code: 2, userInfo: [NSLocalizedDescriptionKey: "Task could not be put to sleep"])
            }

            if block() {
                break
            }
        }
    }
}
