// Portions of this file are derived from Maestro
// (https://github.com/mobile-dev-inc/maestro), licensed under the Apache License 2.0,
// and have been modified by Mobile Next HQ, Inc. See THIRD_PARTY_NOTICES.md.

import Foundation
import UIKit

@objc
final class EventRecord: NSObject {
    let eventRecord: NSObject

    static let defaultTapDuration = 0.1

    enum Style: String {
        case singleFinger = "Single-Finger Touch Action"
        case multiFinger = "Multi-Finger Touch Action"
    }

    init(orientation: UIInterfaceOrientation, style: Style = .singleFinger, displayID: UInt64? = nil) {
        let recordClass: AnyClass = objc_lookUpClass("XCSynthesizedEventRecord")!
        let displaySelector = NSSelectorFromString("initWithName:displayID:interfaceOrientation:")
        if let displayID, recordClass.instancesRespond(to: displaySelector) {
            let instance = recordClass.alloc() as! NSObject
            typealias Method = @convention(c) (NSObject, Selector, NSString, UInt64, Int) -> NSObject
            let method = unsafeBitCast(instance.method(for: displaySelector), to: Method.self)
            eventRecord = method(instance, displaySelector, style.rawValue as NSString, displayID, orientation.rawValue)
            return
        }

        // orientation is an NSInteger: perform(_:with:with:) would box it into an object, so call through a typed pointer
        let selector = NSSelectorFromString("initWithName:interfaceOrientation:")
        let instance = recordClass.alloc() as! NSObject
        typealias Method = @convention(c) (NSObject, Selector, NSString, Int) -> NSObject
        let method = unsafeBitCast(instance.method(for: selector), to: Method.self)
        eventRecord = method(instance, selector, style.rawValue as NSString, orientation.rawValue)
    }

    func addPointerTouchEvent(at point: CGPoint, touchUpAfter: TimeInterval?)
        -> Self
    {
        var path = PointerEventPath.pathForTouch(at: point)
        path.offset += touchUpAfter ?? Self.defaultTapDuration
        path.liftUp()
        return add(path)
    }

    func addSwipeEvent(start: CGPoint, end: CGPoint, duration: TimeInterval) -> Self {
        var path = PointerEventPath.pathForTouch(at: start)
        path.offset += Self.defaultTapDuration + duration
        // XCTest fills in the touches along the way. Given one per frame, it skips to the end and lifts early.
        path.moveTo(point: end)
        path.liftUp()
        return add(path)
    }

    func add(_ path: PointerEventPath) -> Self {
        let selector = NSSelectorFromString("addPointerEventPath:")
        let imp = eventRecord.method(for: selector)
        typealias Method = @convention(c) (NSObject, Selector, NSObject) -> Void
        let method = unsafeBitCast(imp, to: Method.self)
        method(eventRecord, selector, path.path)
        return self
    }
}
