#import "bridge.h"
#import <UIKit/UIKit.h>
#import <WebKit/WebKit.h>

// WebKit hands back values NSJSONSerialization refuses to write, and it refuses by
// throwing, which takes down the app this agent is injected into: a non-finite
// NSNumber for 1/0 or NaN, and an NSDate for a JS Date. Answer with what
// JSON.stringify makes of each, which is also what the android agent reports:
// null for a non-finite number, an ISO 8601 string for a date.
static id jsonSafe(id value) {
    if ([value isKindOfClass:[NSNumber class]]) {
        return isfinite([value doubleValue]) ? value : [NSNull null];
    }
    if ([value isKindOfClass:[NSDate class]]) {
        if (!isfinite([value timeIntervalSince1970])) return [NSNull null];
        NSISO8601DateFormatter *formatter = [[NSISO8601DateFormatter alloc] init];
        formatter.formatOptions = NSISO8601DateFormatWithInternetDateTime | NSISO8601DateFormatWithFractionalSeconds;
        return [formatter stringFromDate:value];
    }
    if ([value isKindOfClass:[NSArray class]]) {
        NSMutableArray *safe = [NSMutableArray arrayWithCapacity:[value count]];
        for (id item in value) [safe addObject:jsonSafe(item)];
        return safe;
    }
    if ([value isKindOfClass:[NSDictionary class]]) {
        NSMutableDictionary *safe = [NSMutableDictionary dictionaryWithCapacity:[value count]];
        for (id key in value) safe[[key description]] = jsonSafe(value[key]);
        return safe;
    }
    if ([value isKindOfClass:[NSString class]] || value == [NSNull null]) {
        return value;
    }
    return [value description];
}

@implementation IosBridge

+ (void)runOnMainThread:(dispatch_block_t)block {
    if ([NSThread isMainThread]) {
        block();
        return;
    }
    dispatch_semaphore_t sem = dispatch_semaphore_create(0);
    dispatch_async(dispatch_get_main_queue(), ^{
        block();
        dispatch_semaphore_signal(sem);
    });
    if (dispatch_semaphore_wait(sem, dispatch_time(DISPATCH_TIME_NOW, 5 * NSEC_PER_SEC)) != 0) {
        NSLog(@"[mobilecli] runOnMainThread timed out");
    }
}

+ (NSArray<UIWindow *> *)allWindows {
    NSMutableArray<UIWindow *> *windows = [NSMutableArray array];
    for (UIScene *scene in [UIApplication sharedApplication].connectedScenes) {
        if ([scene isKindOfClass:[UIWindowScene class]]) {
            [windows addObjectsFromArray:((UIWindowScene *)scene).windows];
        }
    }
    return windows;
}

+ (void)dismissKeyboard {
    [self runOnMainThread:^{
        for (UIWindow *window in [self allWindows]) {
            if (window.isKeyWindow) {
                [window endEditing:YES];
            }
        }
    }];
}

+ (nullable UIViewController *)findController:(Class)controllerClass from:(nullable UIViewController *)root {
    NSMutableArray<UIViewController *> *pending = [NSMutableArray array];
    if (root) [pending addObject:root];
    while (pending.count > 0) {
        UIViewController *controller = pending.firstObject;
        [pending removeObjectAtIndex:0];
        if ([controller isKindOfClass:controllerClass]) return controller;
        [pending addObjectsFromArray:controller.childViewControllers];
        if (controller.presentedViewController) [pending addObject:controller.presentedViewController];
    }
    return nil;
}

// Reads the Dart VM service URI from the running engine. `publisher` is a private
// ivar of FlutterEngine, the one version-sensitive point. Nil means this is not a
// Flutter app, which callers treat as a signal to use the accessibility dump.
+ (nullable NSString *)flutterVMServiceURI {
    Class controllerClass = NSClassFromString(@"FlutterViewController");
    if (!controllerClass) return nil;

    __block NSString *uri = nil;
    [self runOnMainThread:^{
        @try {
            for (UIWindow *window in [self allWindows]) {
                UIViewController *controller = [self findController:controllerClass from:window.rootViewController];
                if (!controller) continue;
                NSURL *url = [[[controller valueForKey:@"engine"] valueForKey:@"publisher"] valueForKey:@"url"];
                uri = url.absoluteString;
                return;
            }
        } @catch (NSException *exception) {
            uri = nil;
        }
    }];
    return uri;
}

+ (void)collectWebViews:(UIView *)view into:(NSMutableArray<NSDictionary *> *)result depth:(int)depth {
    if (depth > 50) return;

    Class wkClass = NSClassFromString(@"WKWebView");
    if (wkClass && [view isKindOfClass:wkClass]) {
        NSURL *url      = [view valueForKey:@"URL"];
        NSString *title = [view valueForKey:@"title"];
        CGRect frame    = [view convertRect:view.bounds toView:nil];
        BOOL visible    = !view.isHidden && view.alpha > 0.01 && view.window != nil;

        [result addObject:@{
            @"id":      [NSString stringWithFormat:@"%p", view],
            @"url":     url.absoluteString ?: @"",
            @"title":   title ?: @"",
            @"bounds":  @{
                @"x":      @(frame.origin.x),
                @"y":      @(frame.origin.y),
                @"width":  @(frame.size.width),
                @"height": @(frame.size.height),
            },
            @"visible": @(visible),
        }];
    }

    for (UIView *child in view.subviews) {
        [self collectWebViews:child into:result depth:depth + 1];
    }
}

+ (NSArray<NSDictionary *> *)listWebViews {
    __block NSMutableArray<NSDictionary *> *result = [NSMutableArray array];
    [self runOnMainThread:^{
        for (UIWindow *window in [self allWindows]) {
            [self collectWebViews:window into:result depth:0];
        }
    }];
    return result;
}

+ (UIView *)findView:(UIView *)view withID:(NSString *)wvId wkClass:(Class)wkClass depth:(int)depth {
    if (depth > 50) return nil;
    if ([view isKindOfClass:wkClass] && [[NSString stringWithFormat:@"%p", view] isEqualToString:wvId]) {
        return view;
    }
    for (UIView *child in view.subviews) {
        UIView *found = [self findView:child withID:wvId wkClass:wkClass depth:depth + 1];
        if (found) return found;
    }
    return nil;
}

+ (UIView *)webViewWithID:(NSString *)wvId {
    Class wkClass = NSClassFromString(@"WKWebView");
    if (!wkClass) return nil;
    __block UIView *found = nil;
    [self runOnMainThread:^{
        for (UIWindow *window in [self allWindows]) {
            found = [self findView:window withID:wvId wkClass:wkClass depth:0];
            if (found) break;
        }
    }];
    return found;
}

// returns {"result": <value>} on success, {"__error": <message>} on failure
+ (NSDictionary *)evaluateJS:(NSString *)expression inWebView:(UIView *)webView {
    // Run the expression as the body of an async function via callAsyncJavaScript:
    // it lets us `return` a value AND awaits a returned promise, so callers can
    // evaluate either a plain expression or an async one (e.g. an injected
    // testing engine whose methods return promises). evaluateJavaScript cannot
    // await promises and reports them as an unsupported result type.
    // The caller already provides a function-body form (e.g. "return (expr)").
    // callAsyncJavaScript runs the string as an async function body: a top-level
    // `return` yields the value and a returned promise is awaited (the injected
    // engine's methods are async). Plain values pass through unchanged.
    NSString *body = [NSString stringWithFormat:
        @"try { %@ } catch (e) { return { __mce: (e && e.toString ? e.toString() : String(e)) }; }",
        expression];

    __block id jsResult = nil;
    __block NSError *jsError = nil;
    __block BOOL timedOut = NO;
    dispatch_semaphore_t sem = dispatch_semaphore_create(0);

    dispatch_async(dispatch_get_main_queue(), ^{
        // looked up by name: a link-time import would stop the agent from being
        // mapped into an app that has not loaded WebKit
        [(WKWebView *)webView callAsyncJavaScript:body
                                        arguments:@{}
                                          inFrame:nil
                                   inContentWorld:[NSClassFromString(@"WKContentWorld") pageWorld]
                                completionHandler:^(id result, NSError *error) {
            if (timedOut) return;
            jsResult = result;
            jsError = error;
            dispatch_semaphore_signal(sem);
        }];
    });

    if (dispatch_semaphore_wait(sem, dispatch_time(DISPATCH_TIME_NOW, 10 * NSEC_PER_SEC)) != 0) {
        timedOut = YES;
        return @{@"__error": @"evaluateJavaScript timed out"};
    }

    if (jsError) {
        NSString *msg = jsError.userInfo[@"WKJavaScriptExceptionMessage"] ?: jsError.localizedDescription;
        NSString *bodyPrefix = body.length > 120 ? [body substringToIndex:120] : body;
        NSString *detail = [NSString stringWithFormat:@"%@ || body[0:120]=%@", msg, bodyPrefix];
        return @{@"__error": detail};
    }
    if ([jsResult isKindOfClass:[NSDictionary class]] && jsResult[@"__mce"]) {
        return @{@"__error": jsResult[@"__mce"] ?: @"unknown JS error"};
    }
    return @{@"result": jsResult ? jsonSafe(jsResult) : [NSNull null]};
}

+ (void)gotoURL:(NSString *)urlStr inWebView:(UIView *)webView {
    [self runOnMainThread:^{
        NSURL *url = [NSURL URLWithString:urlStr];
        // a jump to another #fragment and a url that runs a script stay on the same page
        NSString *markOldPage =
            @"const to = new URL(url);"
            @"const isJump = to.href.includes('#') && to.href !== location.href && to.href.split('#')[0] === location.href.split('#')[0];"
            @"if (to.protocol !== 'javascript:' && !isJump) { window.__mobilecliOldPage = true; }"
            // a reload under way goes on after a jump and still replaces the page
            @"else if (!isLoading) { delete window.__mobilecliOldPage; }";
        [(WKWebView *)webView callAsyncJavaScript:markOldPage
                                        arguments:@{@"url": url.absoluteString ?: urlStr, @"isLoading": @([(WKWebView *)webView isLoading])}
                                          inFrame:nil
                                   inContentWorld:[NSClassFromString(@"WKContentWorld") pageWorld]
                                completionHandler:nil];
        [(WKWebView *)webView loadRequest:[NSURLRequest requestWithURL:url]];
    }];
}

+ (BOOL)isWebViewLoading:(UIView *)webView {
    // stays YES when the main thread is too busy to tell
    __block BOOL isLoading = YES;
    [self runOnMainThread:^{ isLoading = [(WKWebView *)webView isLoading]; }];
    return isLoading;
}

// The old page is the one to stay on, so the next wait must not take it for an old one.
// Navigations are started on the main thread too, so none comes in between.
+ (BOOL)stayOnPageIfIdle:(UIView *)webView {
    __block BOOL isIdle = NO;
    [self runOnMainThread:^{
        WKWebView *wv = (WKWebView *)webView;
        if (wv.isLoading) return;
        [wv evaluateJavaScript:@"window.__mobilecliOldPage = false" completionHandler:nil];
        isIdle = YES;
    }];
    return isIdle;
}

+ (void)reloadWebView:(UIView *)webView {
    [self runOnMainThread:^{
        [(WKWebView *)webView evaluateJavaScript:@"window.__mobilecliOldPage = true" completionHandler:nil];
        [(WKWebView *)webView reload];
    }];
}

+ (void)goBackWebView:(UIView *)webView {
    [self runOnMainThread:^{ [(WKWebView *)webView goBack]; }];
}

+ (void)goForwardWebView:(UIView *)webView {
    [self runOnMainThread:^{ [(WKWebView *)webView goForward]; }];
}

@end
