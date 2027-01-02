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
 * @file AXClientProxy.m
 * @brief Implementation of AXClientProxy singleton.
 */

#import "AXClientProxy.h"
#import "XCAXClient_iOS.h"

#import <dlfcn.h>
#import "XCAccessibilityElement.h"
#import "XCUIDevice.h"

/// Cached reference to the accessibility client interface (XCAXClient_iOS).
static id AXClient = nil;

@implementation AXClientProxy

#pragma mark - Singleton

+ (instancetype)sharedClient {
    static AXClientProxy *instance = nil;
    static dispatch_once_t onceToken;
    dispatch_once(&onceToken, ^{
      instance = [[self alloc] init];
      // Access private accessibilityInterface property from XCUIDevice
      AXClient = [XCUIDevice.sharedDevice accessibilityInterface];
    });
    return instance;
}

#pragma mark - Public Methods

- (NSArray<id<XCAccessibilityElement>> *)activeApplications {
    return [AXClient activeApplications];
}

- (NSDictionary *)defaultParameters {
    return [AXClient defaultParameters];
}

#pragma mark - View Controller

/**
 * Accessibility attribute carrying the view controller class name of an
 * element. The snapshot reports extra attributes by numeric code rather than by
 * name; 5042 is the code XCTest knows as
 * XC_kAXXCAttributeViewControllerClassName.
 */
static const NSInteger AXViewControllerClassNameAttribute = 5042;

/** The name the request is made with; the reply is keyed by the code above. */
static NSString *const AXViewControllerClassNameAttributeName =
    @"XC_kAXXCAttributeViewControllerClassName";

/** How far down the element tree to look for a view controller. */
static const NSInteger AXViewControllerSearchDepth = 60;

/** Signature of swift_demangle, exported by libswiftCore. */
typedef char *(*SwiftDemangleFunction)(const char *mangledName, size_t mangledNameLength,
                                       char *outputBuffer, size_t *outputBufferSize,
                                       uint32_t flags);

/**
 * Turns a mangled Swift class name into a readable one, so that
 * _TtGC7SwiftUI32NavigationStackHostingControllerVS_7AnyView_ reads as
 * SwiftUI.NavigationStackHostingController<SwiftUI.AnyView>.
 *
 * Objective-C class names carry no mangling and are returned unchanged, as is
 * anything the demangler cannot parse.
 */
static NSString *DemangledClassName(NSString *name) {
    if (![name hasPrefix:@"_Tt"] && ![name hasPrefix:@"$s"]) {
        return name;
    }

    static SwiftDemangleFunction demangle = NULL;
    static dispatch_once_t onceToken;
    dispatch_once(&onceToken, ^{
      demangle = (SwiftDemangleFunction)dlsym(RTLD_DEFAULT, "swift_demangle");
    });

    if (NULL == demangle) {
        return name;
    }

    const char *mangled = name.UTF8String;
    char *demangled = demangle(mangled, strlen(mangled), NULL, NULL, 0);
    if (NULL == demangled) {
        return name;
    }

    NSString *readable = @(demangled);
    free(demangled);
    return readable.length > 0 ? readable : name;
}

/**
 * Walks a snapshot subtree and returns the view controller class name found
 * deepest in it, which is the controller closest to what is on screen.
 */
static NSString *_Nullable DeepestViewControllerClassName(id snapshot, NSInteger depth,
                                                          NSInteger *foundDepth) {
    // these keys are private API and could disappear between XCTest versions;
    // valueForKey: would raise and take the test host down with it
    if (![snapshot respondsToSelector:@selector(additionalAttributes)] ||
        ![snapshot respondsToSelector:@selector(children)]) {
        NSLog(@"Snapshot of class %@ does not expose the expected keys",
              NSStringFromClass([snapshot class]));
        return nil;
    }

    NSString *result = nil;
    NSDictionary *attributes = [snapshot valueForKey:@"additionalAttributes"];
    id className = attributes[@(AXViewControllerClassNameAttribute)];
    if ([className isKindOfClass:NSString.class] && [className length] > 0) {
        result = className;
        *foundDepth = depth;
    }

    for (id child in [snapshot valueForKey:@"children"]) {
        NSInteger childDepth = -1;
        NSString *fromChild = DeepestViewControllerClassName(child, depth + 1, &childDepth);
        if (nil != fromChild && childDepth > *foundDepth) {
            result = fromChild;
            *foundDepth = childDepth;
        }
    }

    return result;
}

- (nullable NSString *)viewControllerClassNameForProcessIdentifier:(int)pid {
    // the elements stay in Objective-C: the reverse-engineered
    // XCAccessibilityElement protocol does not bridge to Swift as an array
    id element = [self accessibilityElementForProcessIdentifier:pid];

    if (nil == element) {
        return nil;
    }

    NSMutableDictionary *parameters =
        [NSMutableDictionary dictionaryWithDictionary:[AXClient defaultParameters]];
    parameters[@"maxDepth"] = @(AXViewControllerSearchDepth);

    NSError *error = nil;
    id result = [AXClient requestSnapshotForElement:element
                                         attributes:@[ AXViewControllerClassNameAttributeName ]
                                         parameters:parameters
                                              error:&error];
    // the return value decides success; error is only diagnostic
    if (nil == result) {
        NSLog(@"View controller snapshot failed: %@", error);
        return nil;
    }

    id snapshot = [result valueForKey:@"rootElementSnapshot"];
    if (nil == snapshot) {
        return nil;
    }

    NSInteger foundDepth = -1;
    NSString *className = DeepestViewControllerClassName(snapshot, 0, &foundDepth);
    return nil == className ? nil : DemangledClassName(className);
}

#pragma mark - Label

/** The name the label request is made with. */
static NSString *const AXLabelAttributeName = @"XC_kAXXCAttributeLabel";

- (nullable NSString *)labelForProcessIdentifier:(int)pid {
    id element = [self accessibilityElementForProcessIdentifier:pid];
    if (nil == element) {
        return nil;
    }

    // only the application element itself carries the label, so nothing below
    // it needs to be snapshotted; XCUIApplication.label pulls in the hierarchy
    NSMutableDictionary *parameters =
        [NSMutableDictionary dictionaryWithDictionary:[AXClient defaultParameters]];
    parameters[@"maxDepth"] = @(0);

    NSError *error = nil;
    id result = [AXClient requestSnapshotForElement:element
                                         attributes:@[ AXLabelAttributeName ]
                                         parameters:parameters
                                              error:&error];
    if (nil == result) {
        NSLog(@"Label snapshot failed: %@", error);
        return nil;
    }

    id snapshot = [result valueForKey:@"rootElementSnapshot"];
    if (![snapshot respondsToSelector:@selector(label)]) {
        return nil;
    }

    NSString *label = [snapshot valueForKey:@"label"];
    return label.length > 0 ? label : nil;
}

#pragma mark - Display

static NSString *const AXParentAttributeName = @"XC_kAXXCAttributeParent";
static NSString *const AXChildrenAttributeName = @"XC_kAXXCAttributeChildren";
static NSString *const AXWindowContextIdAttributeName = @"XC_kAXXCAttributeWindowContextId";
static NSString *const AXWindowDisplayIdAttributeName = @"XC_kAXXCAttributeWindowDisplayId";

- (nullable NSNumber *)activeWindowDisplayIDForProcessIdentifier:(int)pid {
    id application = [self accessibilityElementForProcessIdentifier:pid];
    NSNumber *activeWindow = [self attribute:AXWindowContextIdAttributeName ofElement:application];
    if (0 == activeWindow.unsignedIntValue) {
        return nil;
    }
    // the application element itself has no display, its windows do
    for (id window in [self attribute:AXChildrenAttributeName ofElement:application]) {
        if ([[self attribute:AXWindowContextIdAttributeName ofElement:window] isEqual:activeWindow]) {
            return [self attribute:AXWindowDisplayIdAttributeName ofElement:window];
        }
    }
    return nil;
}

#pragma mark - Home Screen

- (nullable id<XCUIElementSnapshot>)litHomeScreenPagesForIcon:(id<XCUIElementSnapshot>)icon {
    id scrollView = [self attribute:AXParentAttributeName ofElement:[self pageOfIcon:icon]];
    // the scroll view of either display has the lit pages as its children, with a folder open only the folder's
    NSArray *litPages = [self attribute:AXChildrenAttributeName ofElement:scrollView];
    return [self snapshotOfElement:[self attribute:AXParentAttributeName ofElement:litPages.firstObject]];
}

- (nullable id<XCUIElementSnapshot>)homeScreenPageForIcon:(id<XCUIElementSnapshot>)icon {
    return [self snapshotOfElement:[self pageOfIcon:icon]];
}

- (nullable id)pageOfIcon:(id<XCUIElementSnapshot>)icon {
    if (![(id)icon respondsToSelector:NSSelectorFromString(@"accessibilityElement")]) {
        return nil;
    }
    return [self attribute:AXParentAttributeName ofElement:[(id)icon valueForKey:@"accessibilityElement"]];
}

- (nullable id<XCUIElementSnapshot>)snapshotOfElement:(nullable id)element {
    if (nil == element) {
        return nil;
    }
    NSError *error = nil;
    id result = [AXClient requestSnapshotForElement:element
                                         attributes:nil
                                         parameters:[AXClient defaultParameters]
                                              error:&error];
    if (nil == result) {
        NSLog(@"Home screen snapshot failed: %@", error);
        return nil;
    }
    return [result valueForKey:@"rootElementSnapshot"];
}

- (nullable id)attribute:(NSString *)name ofElement:(nullable id)element {
    if (nil == element) {
        return nil;
    }
    NSError *error = nil;
    return [AXClient attributesForElement:element attributes:@[ name ] error:&error][name];
}

#pragma mark - Animations

- (BOOL)notifyWhenAnimationsAreIdleInApplication:(XCUIApplication *)application
                                           reply:(void (^)(BOOL idle))reply {
    // private API: check every step, valueForKey: on a missing key would raise
    // and take the test host down with it
    if (![application respondsToSelector:NSSelectorFromString(@"applicationImpl")]) {
        NSLog(@"[DeviceKit] XCUIApplication has no applicationImpl, not waiting for animations");
        return NO;
    }
    id impl = [application valueForKey:@"applicationImpl"];
    if (![impl respondsToSelector:NSSelectorFromString(@"currentProcess")]) {
        NSLog(@"[DeviceKit] Application impl has no currentProcess, not waiting for animations");
        return NO;
    }
    id process = [impl valueForKey:@"currentProcess"];
    SEL animationsIdle = NSSelectorFromString(@"_notifyWhenAnimationsAreIdle:");
    SEL runLoopIdle = NSSelectorFromString(@"_notifyWhenMainRunLoopIsIdle:");
    if (nil == process || ![process respondsToSelector:animationsIdle]) {
        NSLog(@"[DeviceKit] Application process has no animation notification, not waiting for animations");
        return NO;
    }

    // the same order as XCTest's quiescence wait: the main run loop first, then the animations.
    // XCTest calls both with an error, nil when the app is idle. Only that argument is read:
    // it is the first one whichever way the private headers declare the block
    typedef void (*NotifyMethod)(id, SEL, void (^)(NSError *));
    void (^waitForAnimations)(void) = ^{
      NotifyMethod method = (NotifyMethod)[process methodForSelector:animationsIdle];
      method(process, animationsIdle, ^(NSError *error) {
        if (nil != error) {
            NSLog(@"[DeviceKit] Animation idle check failed: %@", error);
            reply(NO);
            return;
        }
        reply(YES);
      });
    };
    if ([process respondsToSelector:runLoopIdle]) {
        NotifyMethod method = (NotifyMethod)[process methodForSelector:runLoopIdle];
        method(process, runLoopIdle, ^(NSError *error) {
          if (nil != error) {
              NSLog(@"[DeviceKit] Run loop idle check failed: %@", error);
              reply(NO);
              return;
          }
          waitForAnimations();
        });
    } else {
        waitForAnimations();
    }
    return YES;
}

/** Finds the accessibility element of a running application by its process id. */
- (nullable id)accessibilityElementForProcessIdentifier:(int)pid {
    for (id<XCAccessibilityElement> candidate in [AXClient activeApplications]) {
        if (candidate.processIdentifier == pid) {
            return candidate;
        }
    }
    return nil;
}

@end
