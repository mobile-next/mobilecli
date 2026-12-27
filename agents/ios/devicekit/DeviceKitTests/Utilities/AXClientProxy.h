/*
 * Portions of this file are derived from Maestro
 * (https://github.com/mobile-dev-inc/maestro), licensed under the Apache License 2.0,
 * which in turn derives them from WebDriverAgent
 * (https://github.com/facebookarchive/WebDriverAgent).
 *
 * Copyright (c) 2015-present, Facebook, Inc. All rights reserved.
 * WebDriverAgent is licensed under the BSD license found in THIRD_PARTY_NOTICES.md.
 *
 * Modified by Mobile Next HQ, Inc.
 */

/**
 * @file AXClientProxy.h
 * @brief Proxy for accessing XCTest's accessibility client interface.
 *
 * Provides a singleton wrapper around XCUIDevice's accessibility interface,
 * enabling access to active applications and default snapshot parameters.
 */

#import "XCAccessibilityElement.h"
#import <XCTest/XCTest.h>

NS_ASSUME_NONNULL_BEGIN

/**
 * @class AXClientProxy
 * @brief Singleton proxy for XCTest's accessibility client (XCAXClient_iOS).
 *
 * This class wraps the private accessibility interface obtained from
 * XCUIDevice.sharedDevice.accessibilityInterface, providing methods to:
 * - Retrieve the list of currently active (running) applications
 * - Access default parameters used for accessibility snapshots
 *
 * @note Uses XCUIDevice private API via reflection.
 *
 * @code
 * // Get active applications
 * NSArray *apps = [[AXClientProxy sharedClient] activeApplications];
 *
 * // Get default snapshot parameters
 * NSDictionary *params = [[AXClientProxy sharedClient] defaultParameters];
 * @endcode
 */
@interface AXClientProxy : NSObject

/**
 * Returns the shared singleton instance.
 *
 * The instance is created lazily on first access and caches
 * the accessibility interface from XCUIDevice.
 *
 * @return The shared AXClientProxy instance.
 */
+ (instancetype)sharedClient;

/**
 * Returns an array of currently active (running) applications.
 *
 * Each element conforms to XCAccessibilityElement protocol and
 * contains process information for a running application.
 *
 * @return Array of accessibility elements representing active apps.
 */
- (NSArray<id<XCAccessibilityElement>> *)activeApplications;

/**
 * Returns the default parameters used for accessibility snapshots.
 *
 * These parameters control snapshot behavior such as maxDepth,
 * maxChildren, and traversal options.
 *
 * @return Dictionary of default snapshot parameters.
 */
- (NSDictionary *)defaultParameters;

/**
 * Returns the class name of the view controller presenting the current screen
 * of an application, or nil when the accessibility server reports none.
 *
 * This is the iOS counterpart of the focused activity on Android. The value
 * comes from the accessibility snapshot: elements that host a view controller
 * carry its class name as an extra attribute. The deepest one wins, so a
 * pushed or presented controller is reported rather than the root.
 *
 * @param pid Process id of the application to inspect.
 * @return The view controller class name, or nil when there is none to report.
 */
- (nullable NSString *)viewControllerClassNameForProcessIdentifier:(int)pid
    NS_SWIFT_NAME(viewControllerClassName(forProcessIdentifier:));

/**
 * Returns the display name of an application, as the accessibility server
 * reports it, or nil when there is none.
 *
 * XCUIApplication exposes the same string as its `label`, but reading it makes
 * XCTest resolve the element, which on an app with a large hierarchy takes
 * seconds. Asking the accessibility server for that one attribute does not.
 *
 * @param pid Process id of the application to inspect.
 * @return The application's label, or nil when there is none to report.
 */
- (nullable NSString *)labelForProcessIdentifier:(int)pid
    NS_SWIFT_NAME(label(forProcessIdentifier:));

/**
 * Returns the id of the display the active window of an application is on, or
 * nil when it can't be read.
 *
 * SpringBoard keeps windows on both displays of a foldable; the active one is
 * on the display that is on. It is asked for each time, while the windows in a
 * snapshot of SpringBoard can still be the ones from before the last fold.
 *
 * @param pid Process id of the application to inspect.
 * @return The display id, or nil.
 */
- (nullable NSNumber *)activeWindowDisplayIDForProcessIdentifier:(int)pid
    NS_SWIFT_NAME(activeWindowDisplayID(forProcessIdentifier:));

/**
 * Returns a snapshot of the home screen pages on the display that is on, or
 * nil when they can't be read.
 *
 * A foldable has every page twice, once per display, but SpringBoard answers
 * for both with one element per page, whose icons can be the ones of the
 * display that is off. The way up from such an icon leads to the lit pages, or
 * with a folder open, only to the folder's.
 *
 * @param icon Snapshot of an icon on a home screen page, of either display.
 * @return Snapshot with the pages as its children, or nil.
 */
- (nullable id<XCUIElementSnapshot>)litHomeScreenPagesForIcon:(id<XCUIElementSnapshot>)icon
    NS_SWIFT_NAME(litHomeScreenPages(for:));

/**
 * Returns a snapshot of the home screen page an icon is on, on the same
 * display as the icon, or nil when it can't be read.
 *
 * @param icon Snapshot of an icon on a home screen page.
 * @return Snapshot with the icons of the page as its children, or nil.
 */
- (nullable id<XCUIElementSnapshot>)homeScreenPageForIcon:(id<XCUIElementSnapshot>)icon
    NS_SWIFT_NAME(homeScreenPage(for:));

/**
 * Calls reply once the main run loop of the application has been idle and no
 * animations are running, the two waits of XCTest's quiescence wait before an
 * event (XCTestPatches turns that wait off).
 *
 * An alert, a sheet or a fade has its final frame in the UI tree from the
 * start of its animation, but ignores touches until the animation is done.
 * And a tap can start work on the main run loop that moves the screen a few
 * hundred ms later, such as a form that scrolls when the keyboard changes.
 * A client that taps as soon as the element is in the tree taps too early.
 *
 * reply is not called when the process cannot be resolved or XCTest has no
 * such notification: the caller waits with a time limit and goes on.
 *
 * @param application The application to watch, as RunningApp gives it.
 * @param reply Called on an arbitrary queue, with YES when no animations are running
 *              and NO when XCTest reported that it could not tell.
 * @return NO when no notification could be set up, so there is nothing to wait for.
 */
- (BOOL)notifyWhenAnimationsAreIdleInApplication:(XCUIApplication *)application
                                           reply:(void (^)(BOOL idle))reply
    NS_SWIFT_NAME(notifyWhenAnimationsAreIdle(in:reply:));

@end

NS_ASSUME_NONNULL_END
