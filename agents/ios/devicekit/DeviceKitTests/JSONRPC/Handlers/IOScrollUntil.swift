import os

private enum Constants {
    static let defaultMaxScrolls = 10
    static let defaultPercent = 0.95
    // the default of device.io.swipe
    static let defaultDurationMs = 100.0
    static let defaultTimeoutMs = 60_000.0

    // The most a call may ask for. A client's next request waits behind this one,
    // so a longer loop would keep every other call waiting, screenshots included.
    static let maxScrolls = 100
    static let maxTimeoutMs = 300_000.0
    static let maxGestureMs = 30_000.0
}

struct IOScrollUntilRequest: Decodable {
    struct Area: Decodable {
        let x: Double
        let y: Double
        let width: Double
        let height: Double
    }

    let strategy: String
    let value: String
    let index: Int?
    let direction: String?
    let maxScrolls: Int?
    let percent: Double?
    /// ms
    let duration: Double?
    /// ms
    let hold: Double?
    let area: Area?
    let stopAtEnd: Bool?
    /// ms
    let timeout: Double?
}

/// device.io.scrollUntil: swipes until an element is on the screen, in one call.
///
/// It looks for the element, and swipes when the element is not on the screen, at most
/// maxScrolls times. There is no look after the last swipe. The swipe is the one
/// device.io.swipe makes, over a line through the middle of the area, over percent of it.
///
/// The loop runs here, so a caller does not need a dump.ui and a swipe for every step,
/// nor dumps until the screen stands still. A look comes once the animations of the app
/// ended, see `RunningApp.waitForAnimationsToEnd`: a list moves on after the finger lifts
/// (0.5 to 1.8 s), and that wait ends when it stands still. A swipe after which the
/// elements stand where they stood did not move the list: it is at its end.
///
/// When the element is in the tree but not on the screen, the swipe goes toward it,
/// whatever the direction says: the tree of iOS also has the elements that are
/// scrolled away below or to the right of the screen.
///
/// params:
///   strategy    "accessibility id" or "id" (the name of the dump: the identifier, else
///               the label), "class name" (the type, with or without XCUIElementType)
///               or "text" (the label)
///   value       what the strategy matches
///   index       which of the matching elements, 0 by default
///   direction   the way the finger goes: up (default), down, left, right
///   maxScrolls  the most swipes, 10 by default, at most 100
///   percent     the part of the area to swipe over, 0.95 by default
///   duration    of a swipe in ms, 100 by default, as device.io.swipe
///   hold        ms the finger stands still before it lifts, 0 by default. Unlike on
///               Android, a list of iOS still moves on after the lift
///   area        {x, y, width, height} to swipe in; the screen by default
///   stopAtEnd   stop once a swipe did not move the list, false by default
///   timeout     ms the swipes may take together, 60000 by default, at most 300000
///
/// Matching, and which elements count, are those of a dump: only an element that dump ui
/// lists, and it is on the screen when a part of it is.
///
/// result: {found, scrolls, endReached, matches, element?, timedOut?}
@MainActor
struct IOScrollUntilMethodHandler: RPCMethodHandler {
    static let methodName = "device.io.scrollUntil"

    private let logger = Logger(
        subsystem: Bundle.main.bundleIdentifier!,
        category: String(describing: Self.self)
    )

    func execute(params: JSONValue?) async throws -> JSONValue {
        let request = try decodeParams(IOScrollUntilRequest.self, from: params)
        guard let match = ScrollUntilMatch(strategy: request.strategy, value: request.value) else {
            throw RPCMethodError.invalidParams("unknown strategy '\(request.strategy)'")
        }
        let index = max(0, request.index ?? 0)
        let direction = request.direction ?? "up"
        guard ScrollDirection(rawValue: direction) != nil else {
            throw RPCMethodError.invalidParams("unknown direction '\(direction)'")
        }
        let maxScrolls = request.maxScrolls ?? Constants.defaultMaxScrolls
        guard maxScrolls <= Constants.maxScrolls else {
            throw RPCMethodError.invalidParams("maxScrolls is \(maxScrolls), the limit is \(Constants.maxScrolls)")
        }
        var percent = request.percent ?? Constants.defaultPercent
        if percent.isNaN || percent < 0 || percent > 1 {
            percent = Constants.defaultPercent
        }
        var durationMs = request.duration ?? Constants.defaultDurationMs
        if durationMs <= 0 {
            durationMs = Constants.defaultDurationMs
        }
        let holdMs = max(0, request.hold ?? 0)
        guard durationMs + holdMs <= Constants.maxGestureMs else {
            throw RPCMethodError.invalidParams(
                "a swipe is \(durationMs + holdMs)ms with its hold, the limit is \(Constants.maxGestureMs)ms"
            )
        }
        var timeoutMs = request.timeout ?? Constants.defaultTimeoutMs
        if timeoutMs <= 0 {
            timeoutMs = Constants.defaultTimeoutMs
        }
        guard timeoutMs <= Constants.maxTimeoutMs else {
            throw RPCMethodError.invalidParams("timeout is \(timeoutMs)ms, the limit is \(Constants.maxTimeoutMs)ms")
        }

        let requestedArea = request.area.map { CGRect(x: $0.x, y: $0.y, width: $0.width, height: $0.height) }

        let start = ProcessInfo.processInfo.systemUptime
        var endReached = false
        var matches = 0
        var previousLayout: String?
        var scrolls = 0
        func result(found: Bool, element: AXElement? = nil, timedOut: Bool = false) throws -> JSONValue {
            var fields: [String: JSONValue] = [
                "found": .bool(found),
                "scrolls": .int(scrolls),
                "endReached": .bool(endReached),
                "matches": .int(matches),
            ]
            if let element {
                var alone = element
                alone.children = nil
                fields["element"] = try JSONValue.from(SourceTreeElement(axElement: alone))
            }
            if timedOut {
                fields["timedOut"] = .bool(true)
            }
            return .object(fields)
        }

        func takeLook(_ app: XCUIApplication?, screen: CGSize) throws -> ScrollUntilLook {
            do {
                let tree = try DumpUIMethodHandler().hierarchy(of: app, includeStatusBar: false)
                return ScrollUntilLook(tree: tree, match: match, index: index, screen: screen)
            } catch {
                throw RPCMethodError.internalError("Snapshot failure: \(error.localizedDescription)")
            }
        }

        while scrolls < maxScrolls {
            let app = await RunningApp.foregroundAppAfterAnimations()
            // the screen and the geometry are read again for every step: the device
            // may have turned since the last one
            let screen = DeviceInfoMethodHandler().screenSize()
            let look = try takeLook(app, screen: screen)
            matches = look.matches
            if let previousLayout, previousLayout == look.layout {
                endReached = true
            }
            previousLayout = look.layout

            if look.onScreen {
                return try result(found: true, element: look.element)
            }
            if request.stopAtEnd == true && endReached {
                break
            }
            if ms(since: start) > timeoutMs {
                return try result(found: false, timedOut: true)
            }

            let way = look.directionToReveal ?? ScrollDirection(rawValue: direction)!
            let geometry = OrientationGeometry.current()
            let area = requestedArea ?? CGRect(origin: .zero, size: screen)
            let (from, to) = swipeLine(in: area, direction: way, percent: percent)
            let record = EventRecord(orientation: .portrait, displayID: geometry.displayID)
            _ = record.addSwipeEvent(
                start: geometry.touchPoint(for: from),
                end: geometry.touchPoint(for: to),
                duration: durationMs / 1000,
                hold: holdMs / 1000
            )
            do {
                try await RunnerDaemonProxy().synthesize(eventRecord: record)
            } catch {
                throw RPCMethodError.internalError("Error performing swipe: \(error.localizedDescription)")
            }
            scrolls += 1
        }
        return try result(found: false)
    }

    private func ms(since start: TimeInterval) -> Double {
        (ProcessInfo.processInfo.systemUptime - start) * 1000
    }

    /// The swipe line: through the middle of the area, from one side to the other over
    /// percent of it, so it does not start at an edge
    private func swipeLine(in area: CGRect, direction: ScrollDirection, percent: Double) -> (CGPoint, CGPoint) {
        let verticalOffset = area.height - area.height * percent
        let horizontalOffset = area.width - area.width * percent
        let middleX = (area.minX + area.width / 2).rounded()
        let middleY = (area.minY + area.height / 2).rounded()
        let top = (area.minY + verticalOffset / 2).rounded()
        let bottom = (area.minY + area.height - verticalOffset / 2).rounded()
        let left = (area.minX + horizontalOffset / 2).rounded()
        let right = (area.minX + area.width - horizontalOffset / 2).rounded()

        switch direction {
        case .up:
            return (CGPoint(x: middleX, y: bottom), CGPoint(x: middleX, y: top))
        case .down:
            return (CGPoint(x: middleX, y: top), CGPoint(x: middleX, y: bottom))
        case .left:
            return (CGPoint(x: right, y: middleY), CGPoint(x: left, y: middleY))
        case .right:
            return (CGPoint(x: left, y: middleY), CGPoint(x: right, y: middleY))
        }
    }
}

enum ScrollDirection: String {
    case up, down, left, right
}

/// How a strategy matches an element of the dump
struct ScrollUntilMatch {
    let strategy: String
    let value: String

    init?(strategy: String, value: String) {
        guard ["accessibility id", "id", "class name", "text"].contains(strategy) else {
            return nil
        }
        self.strategy = strategy
        self.value = value
    }

    func matches(_ element: AXElement, type: String) -> Bool {
        switch strategy {
        case "class name":
            return type == value || "XCUIElementType\(type)" == value
        case "text":
            return element.label == value
        default:
            // the name of the dump is the identifier, else the label
            let name = element.identifier.isEmpty ? element.label : element.identifier
            return name == value || element.identifier == value
        }
    }
}

/// What one look at the screen found
struct ScrollUntilLook {
    // the element types that a dump lists, see filterSourceElements of the host
    private static let listedTypes: Set<String> = [
        "TextField", "TextView", "Button", "Switch", "Icon", "SearchField", "StaticText", "Image",
        "SecureTextField", "WebView", "Slider", "ProgressIndicator", "ActivityIndicator", "Picker",
        "PickerWheel", "Link", "Tab", "TabBar", "NavigationBar", "Toolbar", "Alert", "Sheet",
        "Cell", "Table", "CollectionView", "ScrollView",
    ]
    // listed even without a label, name or identifier
    private static let alwaysListedTypes: Set<String> = [
        "TextField", "TextView", "SecureTextField", "Button", "Switch", "SearchField", "WebView",
        "Slider", "Picker", "PickerWheel",
    ]

    private(set) var element: AXElement?
    private(set) var onScreen = false
    private(set) var matches = 0
    /// where the element is, when it is in the tree but not on the screen
    private(set) var directionToReveal: ScrollDirection?
    /// the name and place of every listed element, to see whether a swipe moved the list
    private(set) var layout = ""

    /// An element that a dump lists, with the listed elements below it
    private struct Listed {
        let node: AXElement
        let type: String
        let rect: SourceTreeRect
        var children: [Listed]
    }

    init(tree: AXElement, match: ScrollUntilMatch, index: Int, screen: CGSize) {
        var rects: [String] = []
        for listed in Self.listed(tree) {
            visit(listed, match: match, index: index, screen: screen, rects: &rects)
        }
        layout = rects.joined(separator: " ")
    }

    // depth first, the order of a dump, so the index of a match is the same as in a dump
    private mutating func visit(_ listed: Listed, match: ScrollUntilMatch, index: Int, screen: CGSize, rects: inout [String]) {
        let rect = listed.rect
        rects.append("\(listed.node.identifier)|\(listed.node.label)|\(rect.x),\(rect.y),\(rect.width),\(rect.height)")
        if match.matches(listed.node, type: listed.type) {
            if matches == index {
                element = listed.node
                onScreen = Self.isOnScreen(rect, screen: screen)
                if !onScreen {
                    directionToReveal = Self.direction(toward: rect, screen: screen)
                }
            }
            matches += 1
        }
        for child in listed.children {
            visit(child, match: match, index: index, screen: screen, rects: &rects)
        }
    }

    // the elements a dump lists, see filterSourceElements of the host: the listed
    // elements below one that is not listed move up to the nearest listed one
    private static func listed(_ node: AXElement) -> [Listed] {
        let children = (node.children ?? []).flatMap { listed($0) }
        let rect = SourceTreeRect(frame: node.frame)
        let type = typeName(node.elementType)
        guard isListed(node, type: type, rect: rect) else {
            return children
        }
        var element = Listed(node: node, type: type, rect: rect, children: children)
        // a WKWebView is several nested WebViews of the same rect, which a dump
        // lists as one; the children are already merged, so one merge a level does it
        if type == "WebView", children.count == 1, children[0].type == "WebView",
           sameRect(children[0].rect, rect) {
            element.children = children[0].children
        }
        return [element]
    }

    // the rects as the host compares them, in whole points
    private static func sameRect(_ a: SourceTreeRect, _ b: SourceTreeRect) -> Bool {
        Int(a.x) == Int(b.x) && Int(a.y) == Int(b.y) && Int(a.width) == Int(b.width) && Int(a.height) == Int(b.height)
    }

    // the type as the host lists it, without XCUIElementType
    private static func typeName(_ elementType: Int) -> String {
        String(SourceTreeElement.elementTypeName(elementType).dropFirst("XCUIElementType".count))
    }

    // filterSourceElements of the host
    private static func isListed(_ node: AXElement, type: String, rect: SourceTreeRect) -> Bool {
        let accepted = listedTypes.contains(type) || !node.identifier.isEmpty
        let visible = rect.x >= 0 && rect.y >= 0 && rect.width > 0 && rect.height > 0
        guard accepted && visible else {
            return false
        }
        let named = !node.label.isEmpty || !node.identifier.isEmpty || !(node.placeholderValue ?? "").isEmpty
        return named || alwaysListedTypes.contains(type)
    }

    // a part of the element is on the screen
    private static func isOnScreen(_ rect: SourceTreeRect, screen: CGSize) -> Bool {
        rect.x < screen.width && rect.y < screen.height && rect.x + rect.width > 0 && rect.y + rect.height > 0
    }

    // the way the finger goes to bring the element onto the screen
    private static func direction(toward rect: SourceTreeRect, screen: CGSize) -> ScrollDirection? {
        if rect.y + rect.height <= 0 {
            return .down
        }
        if rect.y >= screen.height {
            return .up
        }
        if rect.x >= screen.width {
            return .left
        }
        if rect.x + rect.width <= 0 {
            return .right
        }
        return nil
    }
}
