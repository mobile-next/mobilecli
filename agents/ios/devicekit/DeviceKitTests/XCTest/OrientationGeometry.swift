import XCTest

// maps screen points, as seen in screenshots, onto the touch space of the
// display the foreground app is on
struct OrientationGeometry {
    let portraitWidth: CGFloat
    let portraitHeight: CGFloat
    let orientation: UIDeviceOrientation
    // nil when the app is on the cover or only display
    let displayID: UInt64?

    private static let springboardBundleId = "com.apple.springboard"

    // the single display's size, from springboard on first use, nil until it answers
    private static var cachedPanelSize: CGSize?
    private static func panelSize() -> CGSize? {
        if let cachedPanelSize {
            return cachedPanelSize
        }
        let size = XCUIApplication(bundleIdentifier: springboardBundleId).frame.size
        guard size.width > 0, size.height > 0 else {
            return nil
        }
        cachedPanelSize = size
        return size
    }

    static func current() -> OrientationGeometry {
        let start = Date()
        let app = RunningApp.getForegroundApp()
            ?? XCUIApplication(bundleIdentifier: springboardBundleId)
        let orientation = touchOrientation(of: app)

        // one display: touches go to the panel, whatever size the app's window is.
        // app.frame resolves the app element inside the app, which an app whose main
        // thread never settles (a playing video) never answers, and the touch waits
        // with it. springboard always answers, and the panel never changes size, so
        // its frame is read once. Not UIScreen.main: this runner has no launch screen,
        // so iOS gives it a compatibility screen (320x480), not the panel
        if !isMultiDisplay(), let size = panelSize() {
            let geometry = OrientationGeometry(
                portraitWidth: min(size.width, size.height),
                portraitHeight: max(size.width, size.height),
                orientation: orientation,
                displayID: nil
            )
            NSLog("Touch geometry from the panel: \(geometry.portraitWidth)x\(geometry.portraitHeight), orientation \(orientation.rawValue), took \(Date().timeIntervalSince(start))")
            return geometry
        }

        if let secondaryDisplay = secondaryDisplay(of: app) {
            return secondaryDisplay
        }

        var size = app.frame.size
        if size.width <= 0 || size.height <= 0 {
            NSLog("Foreground app has no frame, falling back to SpringBoard.")
            size = XCUIApplication(bundleIdentifier: springboardBundleId).frame.size
        }

        return OrientationGeometry(
            portraitWidth: min(size.width, size.height),
            portraitHeight: max(size.width, size.height),
            orientation: orientation,
            displayID: nil
        )
    }

    func touchPoint(for point: CGPoint) -> CGPoint {
        switch orientation {
        case .landscapeLeft:
            return CGPoint(x: portraitWidth - point.y, y: point.x)

        case .landscapeRight:
            return CGPoint(x: point.y, y: portraitHeight - point.x)

        case .portraitUpsideDown:
            return CGPoint(x: portraitWidth - point.x, y: portraitHeight - point.y)

        default:
            return point
        }
    }

    // interface orientation of the foreground app, which taps and the ui tree
    // follow, expressed as the UIDeviceOrientation touchPoint is written for
    static func interfaceOrientation() -> UIDeviceOrientation {
        let app = RunningApp.getForegroundApp()
            ?? XCUIApplication(bundleIdentifier: springboardBundleId)
        return touchOrientation(of: app)
    }

    // springboard lays its elements out, status bar included, on the panel's
    // portrait axes however the interface is turned, even when its own frame
    // is landscape. nil when the interface is upright and there is nothing to undo.
    // springboardSize spares asking springboard for its frame when the caller
    // already has it
    static func springboardToInterface(springboardSize: CGSize? = nil) -> OrientationGeometry? {
        let orientation = interfaceOrientation()
        let rotations: [UIDeviceOrientation] = [.landscapeLeft, .landscapeRight, .portraitUpsideDown]
        guard rotations.contains(orientation) else {
            return nil
        }

        let size = springboardSize ?? XCUIApplication(bundleIdentifier: springboardBundleId).frame.size
        guard size.width > 0, size.height > 0 else {
            return nil
        }
        return OrientationGeometry(
            portraitWidth: min(size.width, size.height),
            portraitHeight: max(size.width, size.height),
            orientation: orientation,
            displayID: nil
        )
    }

    // inverse of touchPoint, for a whole frame
    func interfaceFrame(for panelFrame: AXFrame) -> AXFrame {
        let x = panelFrame["X"] ?? 0
        let y = panelFrame["Y"] ?? 0
        let width = panelFrame["Width"] ?? 0
        let height = panelFrame["Height"] ?? 0
        let panelWidth = Double(portraitWidth)
        let panelHeight = Double(portraitHeight)

        switch orientation {
        case .landscapeLeft:
            return ["X": y, "Y": panelWidth - x - width, "Width": height, "Height": width]

        case .landscapeRight:
            return ["X": panelHeight - y - height, "Y": x, "Width": height, "Height": width]

        case .portraitUpsideDown:
            return ["X": panelWidth - x - width, "Y": panelHeight - y - height, "Width": width, "Height": height]

        default:
            return panelFrame
        }
    }

    // touches follow the app's interface orientation, not the device's: the
    // unfolded iPhone Duo draws its app in landscape while the device reports
    // portrait. UIInterfaceOrientation.landscapeRight shares its raw value with
    // UIDeviceOrientation.landscapeLeft (and vice versa), so the raw value maps
    // straight onto the device orientation touchPoint is written for
    private static func touchOrientation(of app: XCUIApplication) -> UIDeviceOrientation {
        let selector = NSSelectorFromString("interfaceOrientation")
        if app.responds(to: selector),
           let rawValue = app.value(forKey: "interfaceOrientation") as? Int,
           let orientation = UIDeviceOrientation(rawValue: rawValue),
           orientation != .unknown {
            return orientation
        }

        let orientation = XCUIDevice.shared.orientation
        if orientation == .unknown {
            return .portrait
        }
        return orientation
    }

    // foldables show the unfolded app on a secondary display; events without
    // a display id go to the cover and never reach the app. single-display
    // devices skip the snapshot this needs
    static func secondaryDisplay(of app: XCUIApplication) -> OrientationGeometry? {
        guard isMultiDisplay() else {
            return nil
        }

        guard let displayID = secondaryDisplayID(of: app) else {
            return nil
        }

        // an app can be smaller than the display
        let size = displaySize(displayID) ?? app.frame.size
        return OrientationGeometry(
            portraitWidth: min(size.width, size.height),
            portraitHeight: max(size.width, size.height),
            orientation: touchOrientation(of: app),
            displayID: displayID
        )
    }

    private static func secondaryDisplayID(of app: XCUIApplication) -> UInt64? {
        // XCUIScreen.main is no help: it can stay on the inner display after folding
        let coverDisplayID = XCUIScreen.screens.compactMap(displayID(of:)).min()

        // springboard keeps windows on both displays, and its snapshot can be from before the last fold
        if app.bundleID == springboardBundleId,
           let activeDisplayID = AXClientProxy.sharedClient()
               .activeWindowDisplayID(forProcessIdentifier: app.processID)?.uint64Value,
           activeDisplayID != 0 {
            return activeDisplayID == coverDisplayID ? nil : activeDisplayID
        }

        let windowDisplayIDs = windowDisplayIDs(of: app)
        let innerDisplayIDs = windowDisplayIDs.filter { $0 != 0 && $0 != coverDisplayID }
        guard innerDisplayIDs.count > windowDisplayIDs.count - innerDisplayIDs.count else {
            return nil
        }
        return innerDisplayIDs.first
    }

    // size of the unfolded inner display as the app is turned, nil when the app is
    // on the cover. single-display devices skip the foreground app lookup
    static func secondaryDisplaySize() -> CGSize? {
        guard isMultiDisplay() else {
            return nil
        }

        let geometry = current()
        guard geometry.displayID != nil else {
            return nil
        }
        if geometry.orientation.isLandscape {
            return CGSize(width: geometry.portraitHeight, height: geometry.portraitWidth)
        }
        return CGSize(width: geometry.portraitWidth, height: geometry.portraitHeight)
    }

    private static func isMultiDisplay() -> Bool {
        XCUIScreen.screens.count > 1
    }

    private static func displayID(of screen: XCUIScreen) -> UInt64? {
        guard screen.responds(to: NSSelectorFromString("displayID")) else {
            return nil
        }
        return (screen.value(forKey: "displayID") as? NSNumber)?.uint64Value
    }

    // in points; the screen reports its pixels, whichever way it is turned
    private static func displaySize(_ displayID: UInt64) -> CGSize? {
        guard let screen = XCUIScreen.screens.first(where: { self.displayID(of: $0) == displayID }),
              screen.responds(to: NSSelectorFromString("bounds")),
              screen.responds(to: NSSelectorFromString("scale")),
              let pixels = (screen.value(forKey: "bounds") as? CGRect)?.size,
              let scale = screen.value(forKey: "scale") as? CGFloat,
              pixels.width > 0, pixels.height > 0, scale > 0 else {
            return nil
        }
        return CGSize(width: pixels.width / scale, height: pixels.height / scale)
    }

    // the application element reports display 0; its windows carry the real
    // display id, 0 on the only display, so a snapshot two levels deep is enough
    private static func windowDisplayIDs(of app: XCUIApplication) -> [UInt64] {
        let previousMaxDepth = AXClientSwizzler.overwriteDefaultParameters["maxDepth"]
        AXClientSwizzler.overwriteDefaultParameters["maxDepth"] = 2
        defer {
            AXClientSwizzler.overwriteDefaultParameters["maxDepth"] = previousMaxDepth
        }

        guard let root = try? app.snapshot().dictionaryRepresentation else {
            return []
        }

        let displayKey = XCUIElement.AttributeName(rawValue: "displayID")
        let childrenKey = XCUIElement.AttributeName(rawValue: "children")
        let windows = root[childrenKey] as? [[XCUIElement.AttributeName: Any]] ?? []
        return windows.compactMap { ($0[displayKey] as? Int).map(UInt64.init) }
    }
}
